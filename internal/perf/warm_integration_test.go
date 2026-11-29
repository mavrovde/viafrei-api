//go:build integration

package perf_test

import (
	"context"
	"net/http"
	"testing"
	"time"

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
// reads after the repair: once cold, once after Warm. The figures are
// logged; -perf.assert holds the warm arm's p95 to no more than the cold
// arm's. Locally (macOS, the ci profile, 16 reads): cold p95 731-877 ms,
// warm 326-339 ms; p50 164-270 against 104-110 ms; the warm-up of four
// connections, of the statements the cold arm ran, 266 ms.
// The first plans are still made on a warm pool, which the near class's
// budget, a steady state's, does not cover.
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
	arm := func(warm bool) perf.Result {
		t.Helper()
		cfg := *r.cfg
		cfg.DB.PoolMin, cfg.DB.PoolMax = concurrency, concurrency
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
		return perf.Measure(name, timed(t, fresh.handler(t, false), targets, len(targets), http.StatusOK, noValidator))
	}
	cold, warm := arm(false), arm(true)
	t.Logf("%s", cold)
	t.Logf("%s", warm)
	if *assert && warm.P95 > cold.P95 {
		t.Errorf("first reads on a warm pool: p95 %s, want within the cold pool's %s", warm.P95, cold.P95)
	}
}
