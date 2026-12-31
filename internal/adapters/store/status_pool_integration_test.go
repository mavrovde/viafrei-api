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

// statusStore opens a store on a private copy, of three request connections
// (db.pool_max 4 less the rare reads' 1) and one permit per key, with status connections of the status reads' own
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
	cfg, err := config.Load(config.Options{Environ: append([]string{"VFAPI_DB_URL=" + cp.ReaderURL, gatherNone, "VFAPI_DB_POOL_MAX=4",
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
	waitsForAPermit(t, ctx, c, holdPermits(t, ctx, st, c), "the status read", func() error {
		_, err := st.FreshnessVersions(ctx)
		return err
	})
}

// stat is a statement's plans and calls on the copy's reader.
type stat struct{ plans, calls int64 }

// statementCounter reads the plans and calls of named statements on one
// owner connection, each statement's query identifier read once.
type statementCounter struct {
	t    *testing.T
	ctx  context.Context
	conn *pgx.Conn
	ids  map[string]int64
}

func newStatementCounter(t *testing.T, ctx context.Context, cp *pgtest.DB, names ...string) *statementCounter {
	t.Helper()
	conn, err := cp.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	c := &statementCounter{t: t, ctx: ctx, conn: conn, ids: map[string]int64{}}
	sqls := map[string]string{}
	for _, r := range store.NamedReads() {
		sqls[r.Name] = r.SQL
	}
	for _, name := range names {
		if sqls[name] == "" {
			t.Fatalf("no statement %s", name)
		}
		// The simple protocol: the text's parameters stay unbound, as a
		// generic plan asks.
		res, err := conn.PgConn().Exec(ctx, "explain (verbose, generic_plan, costs off) "+sqls[name]).ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range res[0].Rows {
			if v, ok := strings.CutPrefix(strings.TrimSpace(string(l[0])), "Query Identifier: "); ok {
				if c.ids[name], err = strconv.ParseInt(v, 10, 64); err != nil {
					t.Fatal(err)
				}
			}
		}
		if c.ids[name] == 0 {
			t.Fatalf("%s: no query identifier in its plan", name)
		}
	}
	return c
}

// read answers each statement's plans and calls so far.
func (c *statementCounter) read() map[string]stat {
	c.t.Helper()
	out := map[string]stat{}
	for name, id := range c.ids {
		var st stat
		if err := c.conn.QueryRow(c.ctx, `select coalesce(sum(s.plans), 0)::int8, coalesce(sum(s.calls), 0)::int8 from public.pg_stat_statements(true) s
 where s.userid = 'api_reader'::regrole and s.toplevel and s.queryid = $1
   and s.dbid = (select d.oid from pg_catalog.pg_database d where d.datname = current_database())`, id).Scan(&st.plans, &st.calls); err != nil {
			c.t.Fatal(err)
		}
		out[name] = st
	}
	return out
}

// since is each statement's plans and calls from before to after.
func since(before, after map[string]stat) map[string]stat {
	out := map[string]stat{}
	for name, a := range after {
		out[name] = stat{a.plans - before[name].plans, a.calls - before[name].calls}
	}
	return out
}

// #339 AC3: the register keeper's reads run on the status reads' one
// connection, with no request permit (requests hold every one, and the
// reads are answered). The register's read, run every few minutes, was
// planned at its every run on the request pool; here its probe and its
// read, which take no parameter, are each planned once on the one
// connection for every run.
func TestTheRegisterKeepsItsPlansOnTheStatusConnection(t *testing.T) {
	req.Covers(t, "NFR-PERF-001", "CFG-004", "ENV-003")
	st, c, cp := statusStore(t, "1", splitRead)
	ctx := bounded(t)
	// The first read, a request's, is planned on the same connection.
	if reg, err := st.Register(ctx); err != nil || len(reg) == 0 {
		t.Fatalf("register %d rows, %v", len(reg), err)
	}
	// The requests held and the counter last for every part of the test, each
	// with its own time.
	count := newStatementCounter(t, lapped(t), cp, "api_register_probe", "api_register", "api_register_differences")
	free := holdPermits(t, lapped(t), st, c)
	refresh := func(t *testing.T, rounds int) map[string]stat {
		t.Helper()
		before := count.read()
		for range rounds {
			if err := store.RefreshRegister(bounded(t), st); err != nil {
				t.Fatalf("a register refresh while requests hold every permit: %v", err)
			}
		}
		return since(before, count.read())
	}
	const n = 3
	t.Run("rows unchanged", func(t *testing.T) {
		if d := refresh(t, n); d["api_register_probe"] != (stat{0, n}) || d["api_register"].calls != 0 {
			t.Errorf("%d refreshes, rows unchanged: %+v, want the probe run %d times with no plan and no read", n, d, n)
		}
	})
	t.Run("read again", func(t *testing.T) {
		// Every refresh reads the register again.
		st.WithReferenceVersions(time.Nanosecond)
		if d := refresh(t, n); d["api_register"] != (stat{0, n}) {
			t.Errorf("%d refreshes reading the register: %+v, want %d reads with no plan", n, d["api_register"], n)
		}
	})
	t.Run("rows that keep changing", func(t *testing.T) {
		// Each change is followed by a read of the register; what only the log
		// is told waits for db.reference_versions_ttl.
		st.WithReferenceVersions(time.Hour)
		conn, err := cp.Owner(bounded(t))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
		before := count.read()
		for range n {
			if _, err := conn.Exec(bounded(t), `update public.source_register set attribution_text = coalesce(attribution_text, '') || '.' where source_id = 'tankerkoenig'`); err != nil {
				t.Fatal(err)
			}
			if err := store.RefreshRegister(bounded(t), st); err != nil {
				t.Fatal(err)
			}
		}
		if d := since(before, count.read()); d["api_register"].calls != n || d["api_register_differences"].calls != 0 {
			t.Errorf("%d changes: %+v, want %d reads of the register and none of the differences", n, d, n)
		}
	})
	free()
}

// #339 AC3: the attribution keeper's reads (renewProvenance) run on the
// status reads' one connection, with no request permit. Its read, run every
// few minutes and taking the language, is planned at its first five runs
// there and never after (PostgreSQL's custom plans, then the generic); on
// the request pool its connections' plans never settled. A renewal probes
// once for every language asked: two languages, one probe a renewal.
func TestTheAttributionKeepsItsPlansOnTheStatusConnection(t *testing.T) {
	req.Covers(t, "NFR-PERF-001", "CFG-004", "ENV-003")
	st, c, cp := statusStore(t, "1", splitRead)
	ctx := bounded(t)
	reg, err := st.Register(ctx)
	if err != nil || len(reg) < 3 {
		t.Fatalf("register %d rows, %v", len(reg), err)
	}
	fams := []string{reg[0].Family, reg[1].Family, reg[2].Family}
	// The first reads, a request's, are planned on the same connection.
	for _, lang := range []string{"de", "en"} {
		if _, err := st.Provenance(ctx, fams, lang); err != nil {
			t.Fatalf("a provenance read in %s: %v", lang, err)
		}
	}
	// The requests held and the counter last for every part of the test, each
	// with its own time.
	count := newStatementCounter(t, lapped(t), cp, "api_provenance_static_probe", "api_provenance_static")
	free := holdPermits(t, lapped(t), st, c)
	renew := func(t *testing.T, rounds int) map[string]stat {
		t.Helper()
		before := count.read()
		for range rounds {
			// Each its own deadline, as in the service: a statement is given
			// what is left of it, and the 15 renewals of this test together
			// outlast one where a renewal takes twice as long.
			if err := store.RenewProvenance(bounded(t), st); err != nil {
				t.Fatalf("a renewal while requests hold every permit: %v", err)
			}
		}
		return since(before, count.read())
	}
	const n = 3
	t.Run("rows unchanged", func(t *testing.T) {
		if d := renew(t, n); d["api_provenance_static_probe"] != (stat{0, n}) || d["api_provenance_static"].calls != 0 {
			t.Errorf("%d renewals of two languages, rows unchanged: %+v, want %d probes with no plan and no read", n, d, n)
		}
	})
	t.Run("read again", func(t *testing.T) {
		// Every renewal reads the attribution of both languages again: six
		// runs past PostgreSQL's five custom plans, then six with none.
		st.WithReferenceVersions(time.Nanosecond)
		warm := renew(t, n)["api_provenance_static"]
		settled := renew(t, n)["api_provenance_static"]
		if warm.calls != 2*n || warm.plans > 6 || settled != (stat{0, 2 * n}) {
			t.Errorf("the attribution's read: %+v in its first runs, then %+v, want at most 6 plans in %d runs and none in the next %d", warm, settled, 2*n, 2*n)
		}
	})
	free()
}

// waitsForAPermit runs read while requests hold every permit of c, and
// fails unless read waits for a request permit (or is refused by
// admission): a read that does not take one, on the status connection, is
// answered instead. Once the permits are free, a waiting read is answered.
func waitsForAPermit(t *testing.T, ctx context.Context, c *admission.Controller, free func(), what string, read func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- read() }()
	refused := false
	for waiting := 0; waiting == 0 && !refused; {
		select {
		case err := <-done:
			if !errors.Is(err, admission.ErrOverloaded) && !errors.Is(err, store.ErrDeadlineExhausted) {
				t.Fatalf("%s while requests hold every permit: %v, want it to wait for one", what, err)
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
		if err := <-done; err != nil {
			t.Fatalf("%s once the permits are free: %v", what, err)
		}
	}
}

// #339 review: a request's own read of the register (no snapshot:
// db.register_snapshot_ttl 0s) stays on the request pool under a request
// permit: with a status connection of its own and every permit held, it waits
// for a permit. The first read of a language's attribution is no request's
// own but the one all wait for: it is answered while every permit is held, as
// one refused with the request that began it would fail them all.
func TestTheReadAllWaitForTakesNoRequestsPermit(t *testing.T) {
	req.Covers(t, "NFR-PERF-001", "CFG-004", "ENV-003")
	st, c, _ := statusStore(t, "1", "VFAPI_DB_REGISTER_SNAPSHOT_TTL=0s", splitRead)
	ctx := bounded(t)
	reg, err := st.Register(ctx)
	if err != nil || len(reg) < 3 {
		t.Fatalf("register %d rows, %v", len(reg), err)
	}
	waitsForAPermit(t, ctx, c, holdPermits(t, ctx, st, c), "a request's register read", func() error {
		_, err := st.Register(ctx)
		return err
	})
	free := holdPermits(t, ctx, st, c)
	defer free()
	if fams, err := st.Provenance(ctx, []string{reg[0].Family}, "de"); err != nil || len(fams) == 0 {
		t.Errorf("a language's first attribution while requests hold every permit: %d families, %v", len(fams), err)
	}
}
