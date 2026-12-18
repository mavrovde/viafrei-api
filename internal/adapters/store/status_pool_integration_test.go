//go:build integration

package store_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/app/admission"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/runtime/wire"
	"github.com/mavrovde/viafrei-api/internal/testkit/pgtest"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// statusStore opens a store on a private copy, of four request connections
// and one permit, with status connections of the status reads' own
// (db.status_pool_max), under admission and the settings env adds: the
// copy's statistics are its own statements' alone.
func statusStore(t *testing.T, status string, env ...string) (*store.Store, *admission.Controller, *pgtest.DB) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), pgtest.SetupBound)
	defer cancel()
	seed, err := seedRows()
	if err != nil {
		t.Fatal(err)
	}
	cp, err := pgtest.Seeded(ctx, seed)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cp.Stop)
	cfg, err := config.Load(config.Options{Environ: append([]string{"VFAPI_DB_URL=" + cp.ReaderURL, "VFAPI_DB_POOL_MAX=4",
		"VFAPI_DB_STATUS_POOL_MAX=" + status, "VFAPI_TIERS_CRITICAL_RESERVED=0", "VFAPI_TIERS_PER_KEY_INFLIGHT=1"}, env...), RequireSecrets: true})
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	c := admission.New(wire.AdmissionSettings(cfg), nil)
	return st.WithAdmission(c), c, cp
}

// freshnessPlans reads the plans and calls the copy's reader made of the
// freshness versions statement.
func freshnessPlans(t *testing.T, ctx context.Context, cp *pgtest.DB) (plans, calls int64) {
	t.Helper()
	return statementPlans(t, ctx, cp, "api_freshness_versions")
}

// statementPlans reads the plans and calls the copy's reader made of the
// named statement, known by its query identifier, which the server states
// for its text (EXPLAIN VERBOSE of its generic plan): several statements
// share a head (the register's family CTE, the probes' digest).
func statementPlans(t *testing.T, ctx context.Context, cp *pgtest.DB, name string) (plans, calls int64) {
	t.Helper()
	var sql string
	for _, r := range store.NamedReads() {
		if r.Name == name {
			sql = r.SQL
		}
	}
	if sql == "" {
		t.Fatalf("no statement %s", name)
	}
	conn, err := cp.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	// The simple protocol: the text's parameters stay unbound, as a
	// generic plan asks.
	res, err := conn.PgConn().Exec(ctx, "explain (verbose, generic_plan, costs off) "+sql).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	var id int64
	for _, l := range res[0].Rows {
		if v, ok := strings.CutPrefix(strings.TrimSpace(string(l[0])), "Query Identifier: "); ok {
			if id, err = strconv.ParseInt(v, 10, 64); err != nil {
				t.Fatal(err)
			}
		}
	}
	if id == 0 {
		t.Fatalf("%s: no query identifier in its plan", name)
	}
	if err := conn.QueryRow(ctx, `select coalesce(sum(s.plans), 0)::int8, coalesce(sum(s.calls), 0)::int8 from public.pg_stat_statements(true) s
 where s.userid = 'api_reader'::regrole and s.toplevel and s.queryid = $1
   and s.dbid = (select d.oid from pg_catalog.pg_database d where d.datname = current_database())`, id).Scan(&plans, &calls); err != nil {
		t.Fatal(err)
	}
	return plans, calls
}

// holdPermits holds every request permit of st (the pool's four) with as
// many requests, each on its own request connection, until the returned
// func, also run at cleanup before the store closes, lets them go and
// waits for them.
func holdPermits(t *testing.T, ctx context.Context, st *store.Store, c *admission.Controller) func() {
	t.Helper()
	n := c.Snapshot().Free
	release := make(chan struct{})
	held := make(chan struct{}, n)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			_, err := store.ReadValue(admission.WithTally(ctx), st, func(ctx context.Context, tx pgx.Tx) (struct{}, error) {
				_, err := backend(ctx, tx)
				held <- struct{}{}
				<-release
				return struct{}{}, err
			})
			if err != nil {
				t.Errorf("a held request: %v", err)
			}
		})
	}
	for range n {
		<-held
	}
	if free := c.Snapshot().Free; free != 0 {
		t.Fatalf("%d permits free while the requests hold them, want 0", free)
	}
	var once sync.Once
	free := func() {
		once.Do(func() {
			close(release)
			wg.Wait()
		})
	}
	t.Cleanup(free)
	return free
}

// #339 AC3: the freshness versions read runs on the status reads' one
// connection, with no request permit (requests hold every one, and the
// reads are answered), so its statement is planned once there and every
// later read, from however many callers at once, runs the plan that
// connection holds: 24 reads, 1 plan. On the request pool each of its
// connections planned it at its first run, and again after each analyse
// of a status table.
func TestTheFreshnessVersionsReadIsPlannedOnceOnTheStatusConnection(t *testing.T) {
	req.Covers(t, "NFR-PERF-001", "CFG-004")
	st, c, cp := statusStore(t, "1")
	ctx := bounded(t)
	free := holdPermits(t, ctx, st, c)
	const n = 24
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for range n {
		wg.Go(func() {
			if _, err := st.FreshnessVersions(ctx); err != nil {
				errs <- err
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("a status read while requests hold every permit: %v", err)
	}
	free()
	plans, calls := freshnessPlans(t, ctx, cp)
	if calls != n || plans != 1 {
		t.Fatalf("%d reads of the freshness versions: %d calls, %d plans, want %d calls and 1 plan", n, calls, plans, n)
	}
	if got := st.StatusConnections(); got != 1 {
		t.Fatalf("status connections %d, want 1", got)
	}
}

// With db.status_pool_max 0 the status reads run as before: on the request
// pool, under a request permit: while requests hold every one, a status
// read queues for one or is refused by admission, never answered.
func TestWithoutStatusConnectionsAStatusReadTakesARequestPermit(t *testing.T) {
	req.Covers(t, "NFR-PERF-001", "CFG-004")
	st, c, _ := statusStore(t, "0")
	ctx := bounded(t)
	if got := st.StatusConnections(); got != 0 {
		t.Fatalf("status connections %d, want 0", got)
	}
	free := holdPermits(t, ctx, st, c)
	read := make(chan error, 1)
	go func() {
		_, err := st.FreshnessVersions(ctx)
		read <- err
	}()
	refused := false
	for waiting := 0; waiting == 0 && !refused; {
		select {
		case err := <-read:
			if !errors.Is(err, admission.ErrOverloaded) && !errors.Is(err, store.ErrDeadlineExhausted) {
				t.Fatalf("the status read while requests hold every permit: %v, want it to wait for one", err)
			}
			refused = true
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
		for _, w := range c.Snapshot().Waiting {
			waiting += w
		}
	}
	free()
	if !refused {
		if err := <-read; err != nil {
			t.Fatal(err)
		}
	}
}

// #339 AC3: the register's read and the attribution half of the provenance
// run on the status reads' one connection too, with no request permit
// (requests hold every one, and the reads are answered). A statement read
// every few minutes (the register's and the attribution's own reads, once
// their rows moved or db.reference_versions_ttl is over) was planned at its
// every run on the request pool, its connections' plans never settling;
// here each statement is planned on the one connection and settles: the
// register's probe and its read, which take no parameter, once for every
// run, and the attribution's read, which takes the language, at its first
// five runs and never after (PostgreSQL's custom plans, then the generic).
// A renewal of the attribution probes once for every language asked: two
// languages, one probe a renewal.
func TestTheRegisterAndTheAttributionKeepTheirPlansOnTheStatusConnection(t *testing.T) {
	req.Covers(t, "NFR-PERF-001", "CFG-004", "ENV-003")
	st, c, cp := statusStore(t, "1", "VFAPI_DB_REGISTER_SNAPSHOT_TTL=0s", splitRead)
	ctx := bounded(t)
	reg, err := st.Register(ctx)
	if err != nil || len(reg) < 3 {
		t.Fatalf("register %d rows, %v", len(reg), err)
	}
	fams := []string{reg[0].Family, reg[1].Family, reg[2].Family}
	free := holdPermits(t, ctx, st, c)
	const n = 8
	for range n {
		if _, err := st.Register(ctx); err != nil {
			t.Fatalf("a register read while requests hold every permit: %v", err)
		}
	}
	for _, lang := range []string{"de", "en"} {
		if _, err := st.Provenance(ctx, fams, lang); err != nil {
			t.Fatalf("a provenance read in %s while requests hold every permit: %v", lang, err)
		}
	}
	_, probesBefore := statementPlans(t, ctx, cp, "api_provenance_static_probe")
	for range n {
		if err := store.RenewProvenance(ctx, st); err != nil {
			t.Fatalf("a renewal while requests hold every permit: %v", err)
		}
	}
	if plans, calls := statementPlans(t, ctx, cp, "api_register_probe"); calls != n+1 || plans != 1 {
		t.Errorf("%d register reads: the probe ran %d times with %d plans, want %d and 1", n+1, calls, plans, n+1)
	}
	if plans, calls := statementPlans(t, ctx, cp, "api_register"); calls != 1 || plans != 1 {
		t.Errorf("the register's read ran %d times with %d plans, want once with 1", calls, plans)
	}
	plans, calls := statementPlans(t, ctx, cp, "api_provenance_static_probe")
	if calls-probesBefore != n || plans != 1 {
		t.Errorf("%d renewals of two languages: %d probes, %d plans in all, want %d probes and 1 plan", n, calls-probesBefore, plans, n)
	}
	// Every renewal reads the attribution of both languages again.
	st.WithReferenceVersions(time.Nanosecond)
	read := func(renewals int) (plans, calls int64) {
		t.Helper()
		for range renewals {
			if err := store.RenewProvenance(ctx, st); err != nil {
				t.Fatal(err)
			}
		}
		return statementPlans(t, ctx, cp, "api_provenance_static")
	}
	settled, first := read(3)
	plans, calls = read(3)
	if calls != first+6 || plans != settled || settled > 6 {
		t.Errorf("the attribution's read: %d plans in its first %d runs, %d in %d, want at most 6 and none after", settled, first, plans, calls)
	}
	free()
}
