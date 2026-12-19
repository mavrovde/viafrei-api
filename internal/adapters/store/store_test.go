package store_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func TestStatementBudget(t *testing.T) {
	req.Covers(t, "NFR-PERF-004")
	now := time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC)
	cases := []struct {
		left    time.Duration
		want    time.Duration
		allowed bool
	}{
		{2 * time.Second, 1950 * time.Millisecond, true},
		{100 * time.Millisecond, 50 * time.Millisecond, true},
		{99 * time.Millisecond, 49 * time.Millisecond, false},
		{-time.Second, -1050 * time.Millisecond, false},
	}
	for _, c := range cases {
		got, ok := store.StatementBudget(now, now.Add(c.left), 50*time.Millisecond, 50*time.Millisecond, time.Millisecond)
		if got != c.want || ok != c.allowed {
			t.Errorf("left %s: got %s %v, want %s %v", c.left, got, ok, c.want, c.allowed)
		}
	}
}

// TestStatementBudgetStep: the timeout is a literal of the opening statement, so its
// values are few — multiples of db.statement_timeout_step, never below the
// floor — and the refusal is still judged on the exact budget.
func TestStatementBudgetStep(t *testing.T) {
	req.Covers(t, "NFR-PERF-004")
	now := time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC)
	const reserve, floor, step = 50 * time.Millisecond, 50 * time.Millisecond, 100 * time.Millisecond
	cases := []struct {
		left    time.Duration
		want    time.Duration
		allowed bool
	}{
		{2*time.Second + 37*time.Millisecond, 1900 * time.Millisecond, true},
		{1999 * time.Millisecond, 1900 * time.Millisecond, true},
		{2050 * time.Millisecond, 2 * time.Second, true},
		{149 * time.Millisecond, 50 * time.Millisecond, true}, // 99 ms left: rounds to 0, held at the floor
		{100 * time.Millisecond, 50 * time.Millisecond, true}, // exactly the floor: allowed, as without the step
		{99 * time.Millisecond, 49 * time.Millisecond, false}, // below the floor: refused on the exact budget
	}
	for _, c := range cases {
		got, ok := store.StatementBudget(now, now.Add(c.left), reserve, floor, step)
		if got != c.want || ok != c.allowed {
			t.Errorf("left %s: got %s %v, want %s %v", c.left, got, ok, c.want, c.allowed)
		}
	}
	seen := map[time.Duration]bool{}
	for ms := 100; ms <= 2050; ms++ {
		if b, ok := store.StatementBudget(now, now.Add(time.Duration(ms)*time.Millisecond), reserve, floor, step); ok {
			seen[b] = true
		}
	}
	// 1951 distinct budgets without the step; with it the floor and 1..20 × 100 ms
	if len(seen) != 21 {
		t.Errorf("distinct budgets over 100 ms..2050 ms left: %d, want 21", len(seen))
	}
}

func TestReadBelowTheFloorNeverTouchesStorage(t *testing.T) {
	req.Covers(t, "NFR-PERF-004")
	// A nil pool would panic if Read reached it.
	st := store.New(nil, config.Defaults())
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	called := false
	err := st.Read(ctx, func(context.Context, pgx.Tx) error { called = true; return nil })
	if !errors.Is(err, store.ErrDeadlineExhausted) || called {
		t.Fatalf("got %v, called %v", err, called)
	}
}

func TestPoolConfigCarriesEveryDBKey(t *testing.T) {
	req.Covers(t, "CFG-006")
	cfg, err := config.Load(config.Options{Environ: []string{
		"VFAPI_DB_URL=postgres://reader:pw@db.invalid:6000/x",
		"VFAPI_DB_POOL_MAX=7",
		"VFAPI_DB_RARE_POOL_MAX=3",
		"VFAPI_DB_READER_CONNECTION_LIMIT=20",
		"VFAPI_DB_POOL_MIN=3",
		"VFAPI_DB_CONNECT_TIMEOUT=1500ms",
		"VFAPI_DB_MAX_CONN_LIFETIME=7m",
		"VFAPI_DB_MAX_CONN_IDLE=9m",
		"VFAPI_DB_CANCEL_GRACE=250ms",
		"VFAPI_DB_APPLICATION_NAME=probe-name",
		"VFAPI_DB_QUERY_EXEC_MODE=describe_exec",
		"VFAPI_DB_STATEMENT_CACHE_CAPACITY=33",
	}})
	if err != nil {
		t.Fatal(err)
	}
	pc, err := store.PoolConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if pc.ConnConfig.Host != "db.invalid" || pc.ConnConfig.Port != 6000 {
		t.Errorf("db.url not used: %s:%d", pc.ConnConfig.Host, pc.ConnConfig.Port)
	}
	// The requests' pool: db.pool_max less db.rare_pool_max.
	if pc.MaxConns != 4 || pc.MinConns != 3 {
		t.Errorf("pool bounds %d/%d", pc.MinConns, pc.MaxConns)
	}
	if pc.ConnConfig.ConnectTimeout != 1500*time.Millisecond || pc.MaxConnLifetime != 7*time.Minute || pc.MaxConnIdleTime != 9*time.Minute {
		t.Errorf("timeouts %s %s %s", pc.ConnConfig.ConnectTimeout, pc.MaxConnLifetime, pc.MaxConnIdleTime)
	}
	if pc.ConnConfig.DefaultQueryExecMode != pgx.QueryExecModeDescribeExec || pc.ConnConfig.StatementCacheCapacity != 33 || pc.ConnConfig.DescriptionCacheCapacity != 33 {
		t.Errorf("statement mode %v, caches %d/%d", pc.ConnConfig.DefaultQueryExecMode, pc.ConnConfig.StatementCacheCapacity, pc.ConnConfig.DescriptionCacheCapacity)
	}
	if pc.ConnConfig.RuntimeParams["application_name"] != "probe-name" {
		t.Errorf("application_name %q", pc.ConnConfig.RuntimeParams["application_name"])
	}
	h, ok := pc.ConnConfig.BuildContextWatcherHandler(&pgconn.PgConn{}).(*pgconn.CancelRequestContextWatcherHandler)
	if !ok || h.DeadlineDelay != 250*time.Millisecond || h.CancelRequestDelay != 0 {
		t.Errorf("the context watcher must send a cancel request at once and wait db.cancel_grace: %#v", h)
	}
}

func TestBadURLNeverQuoted(t *testing.T) {
	req.Covers(t, "CFG-007")
	cfg, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_URL=postgres://reader:planted-pw-55@host:notaport/x"}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.PoolConfig(cfg)
	if err == nil || strings.Contains(err.Error(), "planted-pw-55") {
		t.Fatalf("got %v", err)
	}
}

func TestBudgetUsesConfiguredDeadlineAndReserve(t *testing.T) {
	req.Covers(t, "CFG-006")
	cfg, err := config.Load(config.Options{Environ: []string{
		"VFAPI_DEADLINE_REQUEST=1s",
		"VFAPI_DEADLINE_RESERVE=200ms",
		"VFAPI_DB_STATEMENT_TIMEOUT_FLOOR=300ms",
		"VFAPI_COMPOSE_PART_DEADLINE=400ms",
		"VFAPI_COMPOSE_ALONG_PART_DEADLINE=700ms",
	}})
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(nil, cfg)
	budget, ok := st.Budget(context.Background())
	if !ok || budget < 790*time.Millisecond || budget > 800*time.Millisecond {
		t.Fatalf("no deadline: budget %s %v, want request 1s minus reserve 200ms", budget, ok)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 450*time.Millisecond)
	defer cancel()
	if budget, ok := st.Budget(ctx); ok {
		t.Fatalf("a %s budget is below the 300ms floor and must be refused", budget)
	}
}

// A store without a database (store.New) has no pool of the rare reads.
func TestAStoreWithoutADatabaseHasNoRareConnections(t *testing.T) {
	req.Covers(t, "CFG-004")
	if got := store.New(nil, config.Defaults()).RareConnections(); got != 0 {
		t.Fatalf("rare connections %d, want 0", got)
	}
}
