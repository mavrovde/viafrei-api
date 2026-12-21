//go:build integration

package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// A client that leaves cancels its wait, not its read: the statement runs
// to its answer on the same connection, so the pool keeps the connection
// and its prepared statements and plans (a cancel that lands late closes
// the connection, and the next one plans every statement anew). The
// caller is answered at once.
func TestAClientThatLeavesKeepsTheReadsConnection(t *testing.T) {
	req.Covers(t, "NFR-PERF-001")
	st, err := store.Open(context.Background(), readerConfig(t, "VFAPI_DB_POOL_MAX=2", "VFAPI_DB_RARE_POOL_MAX=1", "VFAPI_DB_POOL_MIN=1", "VFAPI_TIERS_CRITICAL_RESERVED=0", "VFAPI_TIERS_PER_KEY_INFLIGHT=1"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	type ran struct {
		pid int32
		err error
	}
	got := make(chan ran, 1)
	ctx, cancel := context.WithCancel(bounded(t))
	defer cancel()
	time.AfterFunc(150*time.Millisecond, cancel)
	start := time.Now()
	_, err = store.ReadValue(ctx, st, func(ctx context.Context, tx pgx.Tx) (struct{}, error) {
		var r ran
		r.err = tx.QueryRow(ctx, `select pg_backend_pid() from pg_sleep(0.6)`).Scan(&r.pid)
		got <- r
		return struct{}{}, r.err
	})
	// #105: the caller's cancel is a client gone, not a deadline.
	if !errors.Is(err, context.Canceled) || !errors.Is(err, store.ErrClientGone) || errors.Is(err, store.ErrDeadlineExhausted) {
		t.Fatalf("err %v, want the caller's cancel", err)
	}
	if waited := time.Since(start); waited > 500*time.Millisecond {
		t.Fatalf("the caller waited %v for a read it left", waited)
	}
	var r ran
	select {
	case r = <-got:
	case <-bounded(t).Done():
		t.Fatal("the read never ended")
	}
	if r.err != nil {
		t.Fatalf("the read ended with %v, want its answer: the client's leaving cancelled it", r.err)
	}
	pid, err := store.ReadValue(bounded(t), st, func(ctx context.Context, tx pgx.Tx) (int32, error) {
		var p int32
		return p, tx.QueryRow(ctx, `select pg_backend_pid()`).Scan(&p)
	})
	if err != nil {
		t.Fatal(err)
	}
	if pid != r.pid {
		t.Fatalf("the next read ran on backend %d, want %d: the connection was lost", pid, r.pid)
	}
}
