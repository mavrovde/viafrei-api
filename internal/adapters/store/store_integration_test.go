//go:build integration

package store_test

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/app/admission"
	"github.com/mavrovde/viafrei-api/internal/app/health"
	"github.com/mavrovde/viafrei-api/internal/dbcontract"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
	"github.com/mavrovde/viafrei-api/internal/testkit/pace"
	"github.com/mavrovde/viafrei-api/internal/testkit/pgtest"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// testBound ends a test body that hangs (TST-017); how long one may take is
// judged on its own time (TST-012).
const testBound = pace.Guard

var db *pgtest.DB

func TestMain(m *testing.M) {
	answerseed.Use()
	flag.Parse()
	if err := setShard("."); err != nil {
		fmt.Fprintln(os.Stderr, "sharding the run:", err)
		os.Exit(2)
	}
	if store.ParityOn() {
		store.EnableParity()
	}
	// Starting the container is setup, outside every test body's bound.
	ctx, cancel := context.WithTimeout(context.Background(), pgtest.SetupBound)
	rows, err := seedRows()
	if err == nil {
		db, err = pgtest.Seeded(ctx, rows)
	}
	if err == nil {
		err = englishWarnings(ctx)
	}
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, "loading the fixtures:", err)
		os.Exit(1)
	}
	code := m.Run()
	if code == 0 && store.ParityOn() && !parityHeld() {
		code = 1
	}
	db.Stop()
	os.Exit(code)
}

// englishWarnings registers the source of the DWD's English messages, whose
// rows the seed writes: they are answered under the name its values state.
func englishWarnings(ctx context.Context) error {
	conn, err := db.Owner(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()
	_, err = conn.Exec(ctx, answerseed.SourcesSQL("dwd-cap-en"))
	return err
}

// lapped is a context for a keeper's lap in a test: it carries t and no
// deadline of its own, so the test waits for the lap itself to end, when
// its last read has answered or failed. Each read of the lap is bounded by
// the keeper's own timeout, as on the server; one clock over the whole lap
// names the Länder it never reached cold whenever the machine is busy, and
// says nothing about the reads.
func lapped(t *testing.T) context.Context {
	t.Helper()
	return store.WithTest(t.Context(), t)
}

func bounded(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testBound)
	t.Cleanup(cancel)
	return store.WithTest(ctx, t)
}

func readerConfig(t *testing.T, extra ...string) *config.Config {
	t.Helper()
	cfg, err := config.Load(config.Options{Environ: append([]string{"VFAPI_DB_URL=" + db.ReaderURL, gatherNone}, extra...), RequireSecrets: true})
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func openStore(t *testing.T, ctx context.Context, extra ...string) *store.Store {
	t.Helper()
	st, err := store.Open(ctx, readerConfig(t, extra...))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	return st
}

func sqlState(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

func TestReaderRoleCannotWrite(t *testing.T) {
	req.Covers(t, "NFR-SEC-004")
	ctx := bounded(t)
	conn, err := pgx.Connect(ctx, db.ReaderURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()

	if _, err := conn.Exec(ctx, "insert into public.gazetteer_places (name) values ('x')"); sqlState(err) != "25006" {
		t.Errorf("a default session must be read-only (25006), got %v", err)
	}
	// Even a session that switches itself to read-write holds no write grant.
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadWrite})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "insert into public.gazetteer_places (name) values ('x')"); sqlState(err) != "42501" {
		t.Errorf("an insert must be refused by privilege (42501), got %v", err)
	}
	_ = tx.Rollback(ctx)
	tx, err = conn.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadWrite})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "create table public.planted (x int)"); sqlState(err) != "42501" {
		t.Errorf("creating a table must be refused (42501), got %v", err)
	}
	_ = tx.Rollback(ctx)
}

func TestWriteThroughStoreRefused(t *testing.T) {
	req.Covers(t, "NFR-SEC-004")
	ctx := bounded(t)
	st := openStore(t, ctx)
	err := st.Read(ctx, func(ctx context.Context, tx pgx.Tx) error {
		// The contract views refuse a write themselves (they are read-only
		// views), so the write is one the role could otherwise make.
		_, err := tx.Exec(ctx, "create temp table planted (x int)")
		return err
	})
	if !errors.Is(err, store.ErrUnavailable) || sqlState(err) != "25006" {
		t.Fatalf("a write inside the store's read must be refused as read-only, got %v", err)
	}
	var v string
	if err := st.Read(ctx, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, "select contract_version from contract.contract_info").Scan(&v)
	}); err != nil || v != dbcontract.ContractVersion {
		t.Fatalf("the row must still be there: %q %v", v, err)
	}
}

func TestReaderRoleLimits(t *testing.T) {
	req.Covers(t, "NFR-SEC-004")
	ctx := bounded(t)
	owner, err := db.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = owner.Close(context.WithoutCancel(ctx)) }()
	var super, inherit bool
	var limit int
	if err := owner.QueryRow(ctx, "select rolsuper, rolinherit, rolconnlimit from pg_roles where rolname = $1", dbcontract.ReaderRole).Scan(&super, &inherit, &limit); err != nil {
		t.Fatal(err)
	}
	// The role's limit is db.reader_connection_limit's default, the
	// database release's own (internal/dbcontract TestRoleLimitCoversPoolMax).
	cfg, err := config.Load(config.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if super || inherit || limit != cfg.DB.ReaderConnectionLimit {
		t.Fatalf("role attributes: super=%v inherit=%v connlimit=%d", super, inherit, limit)
	}
	conn, err := pgx.Connect(ctx, db.ReaderURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	for setting, want := range map[string]string{
		"statement_timeout":                   "2s",
		"default_transaction_read_only":       "on",
		"idle_in_transaction_session_timeout": "5s",
	} {
		var got string
		if err := conn.QueryRow(ctx, "select current_setting($1)", setting).Scan(&got); err != nil || got != want {
			t.Errorf("%s = %q (%v), want %q", setting, got, err, want)
		}
	}
}

func TestStatementTimeoutIsTheRemainingBudget(t *testing.T) {
	req.Covers(t, "NFR-PERF-004", "CFG-006")
	ctx, cancel := context.WithTimeout(bounded(t), 800*time.Millisecond)
	defer cancel()
	st := openStore(t, ctx)
	var raw string
	if err := st.Read(ctx, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, "select current_setting('statement_timeout')").Scan(&raw)
	}); err != nil {
		t.Fatal(err)
	}
	ms, err := strconv.Atoi(raw[:len(raw)-2])
	if err != nil || raw[len(raw)-2:] != "ms" {
		t.Fatalf("statement_timeout %q is not the per-read budget in ms", raw)
	}
	// 800ms deadline minus the 50ms reserve, less the time already spent.
	if ms > 750 || ms < 100 {
		t.Fatalf("statement_timeout %dms is not the remaining budget", ms)
	}
}

// TestReadsDoNotCompile: a read never spends its deadline on JIT
// compilation, whatever the server's default.
func TestReadsDoNotCompile(t *testing.T) {
	req.Covers(t, "NFR-PERF-001")
	ctx := bounded(t)
	st := openStore(t, ctx)
	// reset_val is the connection's own value, the one it has outside a
	// read: on (the server's default), or the test would hold nothing.
	var jit, outside string
	if err := st.Read(ctx, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, "select current_setting('jit'), reset_val from pg_settings where name = 'jit'").Scan(&jit, &outside)
	}); err != nil {
		t.Fatal(err)
	}
	if outside != "on" {
		t.Fatalf("jit is %q outside a read, so off inside proves nothing", outside)
	}
	if jit != "off" {
		t.Fatalf("jit is %q inside a read, want off", jit)
	}
}

// TestReadsStartNoParallelWorkers: a read never plans parallel workers,
// whatever the role's and the server's defaults, so the storage backends
// the API holds are its pools' connections and no more than db.pool_max +
// db.keeper_pool_max + db.status_pool_max
// (NFR-CAP-002): the load runner counts every backend of the API's
// application name, a parallel worker included.
func TestReadsStartNoParallelWorkers(t *testing.T) {
	req.Covers(t, "NFR-CAP-002")
	ctx := bounded(t)
	st := openStore(t, ctx)
	// reset_val is the connection's own value outside a read: above 0 (the
	// server's default is 2), or the test would hold nothing.
	var inside, outside int
	if err := st.Read(ctx, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, "select current_setting('max_parallel_workers_per_gather')::int, reset_val::int from pg_settings where name = 'max_parallel_workers_per_gather'").Scan(&inside, &outside)
	}); err != nil {
		t.Fatal(err)
	}
	if outside == 0 {
		t.Fatal("max_parallel_workers_per_gather is 0 outside a read, so 0 inside proves nothing")
	}
	if inside != 0 {
		t.Fatalf("max_parallel_workers_per_gather is %d inside a read, want 0", inside)
	}
}

func TestServerStopsTheStatementOnItsOwn(t *testing.T) {
	req.Covers(t, "NFR-PERF-004")
	ctx := bounded(t)
	// Read answers at its deadline whatever the statement is doing, so the
	// statement timeout must end before it: a 400ms reserve leaves room for
	// the round trips ahead of the timed statement, which its own timeout
	// does not count, and a pooled connection keeps the connect out of them.
	st := openStore(t, ctx, "VFAPI_DEADLINE_RESERVE=400ms")
	if err := st.Read(ctx, func(context.Context, pgx.Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, 900*time.Millisecond)
	defer cancel()
	// The timings come back through ReadValue: fn writes nothing the test holds.
	type timing struct{ limit, took time.Duration }
	got, err := store.ReadValue(short, st, func(ctx context.Context, tx pgx.Tx) (timing, error) {
		var (
			raw string
			tm  timing
		)
		if err := tx.QueryRow(ctx, "select current_setting('statement_timeout')").Scan(&raw); err != nil {
			return tm, err
		}
		if len(raw) < 3 || raw[len(raw)-2:] != "ms" {
			return tm, fmt.Errorf("statement_timeout %q is not the per-read budget in ms", raw)
		}
		ms, err := strconv.Atoi(raw[:len(raw)-2])
		if err != nil {
			return tm, fmt.Errorf("statement_timeout %q is not the per-read budget in ms", raw)
		}
		tm.limit = time.Duration(ms) * time.Millisecond
		// Detach the client-side cancel: only the statement timeout can stop it. Only the
		// statement is timed: the begin, this read and the rollback are outside its timeout,
		// and timing them too made the bound fail on a loaded machine.
		start := time.Now()
		_, err = tx.Exec(context.WithoutCancel(ctx), "select pg_sleep(5)")
		tm.took = time.Since(start)
		return tm, err
	})
	limit, took := got.limit, got.took
	if !errors.Is(err, store.ErrDeadlineExhausted) || sqlState(err) != "57014" {
		t.Fatalf("want the server-side statement timeout (57014), got %v", err)
	}
	// The server stops it at its own timeout: not before, and not long after.
	if took < limit || took > limit+250*time.Millisecond {
		t.Fatalf("the statement ran %s against a %s statement timeout", took, limit)
	}
}

func TestDeadlineCancelsTheStatementOnTheServer(t *testing.T) {
	req.Covers(t, "NFR-PERF-004", "CFG-006")
	ctx := bounded(t)
	const app = "deadline-cancel-probe"
	st := openStore(t, ctx, "VFAPI_DB_APPLICATION_NAME="+app, "VFAPI_DB_CANCEL_GRACE=100ms")
	short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := st.Read(short, func(ctx context.Context, tx pgx.Tx) error {
		// Lift the statement timeout so only the client-side cancel can stop it.
		if _, err := tx.Exec(ctx, "set local statement_timeout = 0"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "select pg_sleep(5)")
		return err
	})
	took := time.Since(start)
	if !errors.Is(err, store.ErrDeadlineExhausted) {
		t.Fatalf("want deadline exhausted, got %v", err)
	}
	if took > 300*time.Millisecond+100*time.Millisecond+200*time.Millisecond {
		t.Fatalf("the read returned %s after start; the deadline is 300ms and the grace 100ms", took)
	}
	owner, err := db.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = owner.Close(context.WithoutCancel(ctx)) }()
	// The cancel request must have stopped the backend, not merely abandoned it.
	for {
		var active int
		if err := owner.QueryRow(ctx, "select count(*) from pg_stat_activity where application_name = $1 and state = 'active' and query like '%pg_sleep%'", app).Scan(&active); err != nil {
			t.Fatal(err)
		}
		if active == 0 {
			return
		}
		if time.Since(start) > time.Second {
			t.Fatalf("%d backend(s) still running the statement after the deadline", active)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestApplicationNameReachesTheServer(t *testing.T) {
	req.Covers(t, "CFG-006")
	ctx := bounded(t)
	st := openStore(t, ctx, "VFAPI_DB_APPLICATION_NAME=configured-name")
	var got string
	if err := st.Read(ctx, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, "select current_setting('application_name')").Scan(&got)
	}); err != nil || got != "configured-name" {
		t.Fatalf("application_name = %q (%v)", got, err)
	}
}

func TestReadinessAgainstARealDatabase(t *testing.T) {
	req.Covers(t, "FR-SVC-004")
	ctx := bounded(t)
	st := openStore(t, ctx)
	expected, err := health.ExpectedVersion("", dbcontract.ContractVersion)
	if err != nil {
		t.Fatal(err)
	}
	if r := health.NewChecker(st, expected, 500*time.Millisecond).Check(ctx); !r.Ready {
		t.Fatalf("not ready against the stub: %v", r.Checks)
	}
	newer, _ := health.ExpectedVersion("0.9", "")
	r := health.NewChecker(st, newer, 500*time.Millisecond).Check(ctx)
	if r.Ready || r.Checks[health.CheckStorage] != health.Pass || r.Checks[health.CheckContract] != health.Fail {
		t.Fatalf("a newer required contract must fail the contract check only: %v", r.Checks)
	}
}

func TestUnreachableStorageIsNotReady(t *testing.T) {
	req.Covers(t, "FR-SVC-004")
	ctx := bounded(t)
	cfg, err := config.Load(config.Options{Environ: []string{
		"VFAPI_DB_URL=postgres://nobody:x@localhost:1/none?sslmode=disable",
		"VFAPI_DB_POOL_MIN=0",
	}, RequireSecrets: true})
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	expected, _ := health.ExpectedVersion("", dbcontract.ContractVersion)
	r := health.NewChecker(st, expected, 300*time.Millisecond).Check(ctx)
	if r.Ready || r.Checks[health.CheckStorage] != health.Fail {
		t.Fatalf("unreachable storage reported %v", r.Checks)
	}
}

// TestADeadlineNotesTheStatementItCut: a read the request's deadline cuts
// notes the named statement it had started on the request's tally, which
// the request's log line reports; a read that ends in time notes none.
func TestADeadlineNotesTheStatementItCut(t *testing.T) {
	st := seeded(t)
	whole := admission.WithTally(bounded(t))
	if _, err := st.ContractVersion(whole); err != nil {
		t.Fatal(err)
	}
	if got := admission.CutStatement(whole); got != "" {
		t.Fatalf("a read that ended in time noted %q", got)
	}
	ctx, cancel := context.WithTimeout(whole, 300*time.Millisecond)
	defer cancel()
	if err := store.CutRegisterProbe(ctx, st); !errors.Is(err, store.ErrDeadlineExhausted) {
		t.Fatalf("err %v, want deadline exhausted", err)
	}
	if got := admission.CutStatement(ctx); got != "api_register_probe" {
		t.Fatalf("cut %q, want api_register_probe", got)
	}
}

// TestAStatementTimeoutNotesTheStatementItCut: the statement timeout the read
// sets from the deadline fires before the context ends, and the cut names
// the statement all the same.
func TestAStatementTimeoutNotesTheStatementItCut(t *testing.T) {
	// A reserve of 400 ms leaves the context 400 ms past the statement timeout.
	st := openStore(t, bounded(t), "VFAPI_DEADLINE_RESERVE=400ms")
	ctx, cancel := context.WithTimeout(admission.WithTally(bounded(t)), 900*time.Millisecond)
	defer cancel()
	err := store.SleepPastTheBudget(ctx, st, 1500*time.Millisecond)
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); !ok || pgErr.Code != "57014" || ctx.Err() != nil {
		t.Fatalf("err %v (context %v), want the statement timeout before the deadline", err, ctx.Err())
	}
	if got := admission.CutStatement(ctx); got != "api_register_probe" {
		t.Fatalf("cut %q, want api_register_probe", got)
	}
}

// TestACanceledReadIsNoCut: a client that goes away stops waiting for the read
// in its statement, and the request's line names no cut.
func TestACanceledReadIsNoCut(t *testing.T) {
	st := seeded(t)
	ctx, cancel := context.WithCancel(admission.WithTally(bounded(t)))
	defer cancel()
	time.AfterFunc(200*time.Millisecond, cancel)
	if err := store.LeftRegisterProbe(ctx, st, 400*time.Millisecond); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v, want canceled", err)
	}
	if got := admission.CutStatement(ctx); got != "" {
		t.Fatalf("a canceled read noted the cut %q", got)
	}
}

// A point lies in the Land of the nearest open address within 3 km, else
// in that of the nearest open Gemeinde within 20 km, else in none; an
// address of no known Land names none.
func TestLandsAtTakesTheAddressBeforeTheGemeinde(t *testing.T) {
	st, _ := private(t,
		`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom, closed_at)
		 values ('city', 'Randtal', 'randtal', 'bkg_gvisys', 'p-05999001', '05999001', st_setsrid(st_makepoint(-5, 40), 4326)::geography, null),
		        ('city', 'Alttal', 'alttal', 'bkg_gvisys', 'p-06999001', '06999001', st_setsrid(st_makepoint(-5, 40.1), 4326)::geography, now())`,
		`insert into public.osm_addresses (osm_type, osm_id, street, house_number, postcode, place, street_norm, house_number_norm, place_norm, geom, source_id, extract_date, first_seen_at, last_seen_at, land)
		 values ('node', 999998001, 'Grenzweg', '1', '99999', 'Randtal', 'grenzweg', '1', 'randtal', st_setsrid(st_makepoint(-5, 40.001), 4326)::geography, 'osm', current_date, now(), now(), 'baden-wuerttemberg'),
		        ('node', 999998002, 'Grenzweg', '2', '99999', 'Randtal', 'grenzweg', '2', 'randtal', st_setsrid(st_makepoint(-6, 40.001), 4326)::geography, 'osm', current_date, now(), now(), 'atlantis')`)
	got, err := st.LandsAt(bounded(t), []geo.Point{
		{Lat: 40, Lon: -5},     // the address decides
		{Lat: 40.1, Lon: -5},   // only the open Gemeinde, 11 km off
		{Lat: 41, Lon: -5},     // nothing near
		{Lat: 40.001, Lon: -6}, // an address of no known Land
	})
	if err != nil || !slices.Equal(got, []string{"08", "05", "", ""}) {
		t.Errorf("lands %q (%v)", got, err)
	}
	if got, err := st.LandsAt(bounded(t), nil); err != nil || len(got) != 0 {
		t.Errorf("no point: %q (%v)", got, err)
	}
}
