//go:build integration

package perf_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/perf"
)

// TestTheFirstReadsAfterARepairFindAWarmPool is the cold-pool scenario of
// mcp #217: after storage is repaired the pool is rebuilt, and the first
// reads on fresh connections paid connect and prepare (CI: near p95
// 725-768 ms against 38 ms on a warm pool). The breaker now closes only
// once the pool is warm (Store.Warm), so the reads it lets through find
// db.pool_max connections open with every named statement prepared. Each
// arm is a fresh pool of four connections, as after a repair, read by one
// request of each near-class operation at the rig's concurrency, the first
// reads after the repair: once cold, once after Warm.
//
// What is held is that claim itself, exactly: the warm arm's reads open no
// connection and prepare no named statement on any connection. The cold
// arm's reads must prepare some, or the check could not see one.
//
// The latencies are logged, not compared. Neither arm pays a connect: the
// pool opens its four connections (pool_min) as it is made, and WarmRoads
// reads on them before either arm. What the warm-up saves is the first
// prepares, a few milliseconds, and n=16 makes p95 the slowest single read.
// So warm p95 within cold p95 was a coin toss, not a measure: at the same
// commit, with -count=20 -perf.assert, it failed 5 of 20 at a load of 4-6
// and 6 of 20 under 16 CPU burners (CI: 89 against 107 ms one run, 103
// against 89 ms the next, p50 28-33 ms in all four arms).
func TestTheFirstReadsAfterARepairFindAWarmPool(t *testing.T) {
	r := open(t)
	budgets := loadBudgets(t, r.cfg.Deadline.Request)
	var targets []string
	for _, op := range httpapi.OperationIDs() {
		if c, _ := budgets.Of(op); c.Name == "near" {
			if ts := r.targetsOf(op); len(ts) > 0 {
				targets = append(targets, ts[0])
			}
		}
	}
	if len(targets) == 0 {
		t.Fatal("no near-class request to measure")
	}
	arm := func(warm bool) (perf.Result, int) {
		t.Helper()
		cfg := *r.cfg
		// The requests' pool of concurrency connections, all kept open:
		// db.pool_max less the rare reads' (db.rare_pool_max).
		cfg.DB.PoolMin, cfg.DB.PoolMax = concurrency, concurrency+cfg.DB.RarePoolMax
		pc, err := store.PoolConfig(&cfg)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		pool, err := pgxpool.NewWithConfig(ctx, pc)
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()
		fresh := *r
		fresh.cfg = &cfg
		fresh.st = store.New(pool, &cfg)
		if err := fresh.st.WarmRoads(ctx); err != nil {
			t.Fatal(err)
		}
		name := "cold pool"
		if warm {
			name = "warm pool"
			start := time.Now()
			if _, err := fresh.st.Warm(ctx); err != nil {
				t.Fatal(err)
			}
			t.Logf("warming %d connections took %s", concurrency, time.Since(start).Round(time.Millisecond))
		}
		before, opened := prepared(t, ctx, pool), pool.Stat().NewConnsCount()
		res := perf.Measure(name, timed(t, fresh.handler(t, false), targets, len(targets), http.StatusOK, noValidator))
		if n := pool.Stat().NewConnsCount() - opened; warm && n != 0 {
			t.Errorf("the first reads on a warm pool opened %d connection(s)", n)
		}
		return res, added(before, prepared(t, ctx, pool))
	}
	cold, coldPrepared := arm(false)
	warm, warmPrepared := arm(true)
	t.Logf("%s; the reads prepared %d named statement(s)", cold, coldPrepared)
	t.Logf("%s; the reads prepared %d named statement(s)", warm, warmPrepared)
	if coldPrepared == 0 {
		t.Error("the first reads on a cold pool prepared nothing: the check cannot see a prepare")
	}
	if warmPrepared != 0 {
		t.Errorf("the first reads on a warm pool prepared %d named statement(s), want none", warmPrepared)
	}
}

// prepared is, by backend, the named statements prepared on each
// connection of pool; pgx's own statement cache (stmtcache_) is left out,
// as Warm prepares only the named ones. It first waits until every
// connection is idle: with AfterRelease set (store.PoolConfig), a released
// connection goes back to the pool from a goroutine of its own, so one just
// released by Warm or a read may not be idle yet.
func prepared(t *testing.T, ctx context.Context, pool *pgxpool.Pool) map[uint32]map[string]bool {
	t.Helper()
	for end := time.Now().Add(testBound); ; time.Sleep(time.Millisecond) {
		if st := pool.Stat(); st.AcquiredConns() == 0 && st.IdleConns() == st.TotalConns() && st.TotalConns() > 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("the pool's connections were not all idle within %s: %+v", testBound, pool.Stat())
		}
	}
	out := map[uint32]map[string]bool{}
	for _, c := range pool.AcquireAllIdle(ctx) {
		names, pid := map[string]bool{}, c.Conn().PgConn().PID()
		rows, _ := c.Query(ctx, `select name from pg_prepared_statements where name not like 'stmtcache\_%'`)
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		c.Release()
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range got {
			names[n] = true
		}
		out[pid] = names
	}
	return out
}

// added counts the statements of after that before did not hold on the
// same backend: a backend new in after counts all of its own.
func added(before, after map[uint32]map[string]bool) int {
	n := 0
	for pid, names := range after {
		for name := range names {
			if !before[pid][name] {
				n++
			}
		}
	}
	return n
}
