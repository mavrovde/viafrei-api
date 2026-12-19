//go:build integration

package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/app/admission"
	"github.com/mavrovde/viafrei-api/internal/runtime/wire"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// backend reads the server process a read ran on.
func backend(ctx context.Context, tx pgx.Tx) (int32, error) {
	var p int32
	return p, tx.QueryRow(ctx, `select pg_backend_pid()`).Scan(&p)
}

// admitted opens a store of one request connection and one permit, with
// keepers connections of the keepers' own (db.keeper_pool_max), under
// admission.
func admitted(t *testing.T, keepers string) (*store.Store, *admission.Controller) {
	t.Helper()
	cfg := readerConfig(t, "VFAPI_DB_POOL_MAX=2", "VFAPI_DB_RARE_POOL_MAX=1", "VFAPI_DB_KEEPER_POOL_MAX="+keepers, "VFAPI_TIERS_CRITICAL_RESERVED=0", "VFAPI_TIERS_PER_KEY_INFLIGHT=1")
	st, err := store.Open(bounded(t), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	c := admission.New(wire.AdmissionSettings(cfg), nil)
	return st.WithAdmission(c), c
}

// #338: a kept read runs on the keepers' own connections with no request
// permit: while a request holds the only permit and the only request
// connection, the kept read is answered, on another server process, and
// leaves the permit to the requests. Its statements keep their plans on
// those few connections, not spread over the request pool's.
func TestAKeptReadRunsOnTheKeepersOwnConnections(t *testing.T) {
	req.Covers(t, "NFR-PERF-001", "CFG-004")
	st, c := admitted(t, "1")
	ctx := bounded(t)
	held, release := make(chan int32), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := store.ReadValue(admission.WithTally(ctx), st, func(ctx context.Context, tx pgx.Tx) (struct{}, error) {
			p, err := backend(ctx, tx)
			held <- p
			<-release
			return struct{}{}, err
		})
		done <- err
	}()
	request := <-held
	if free := c.Snapshot().Free; free != 0 {
		t.Fatalf("%d permits free while the request reads, want 0", free)
	}
	kctx, cancel := context.WithTimeout(store.OnKeeper(ctx), 5*time.Second)
	defer cancel()
	keeper, err := store.ReadValue(kctx, st, backend)
	if err != nil {
		t.Fatalf("the kept read beside a held permit: %v", err)
	}
	if keeper == request {
		t.Fatalf("the kept read ran on the request's server process %d", request)
	}
	again, err := store.ReadValue(kctx, st, backend)
	if err != nil || again != keeper {
		t.Fatalf("the next kept read on %d (%v), want the keepers' one connection %d", again, err, keeper)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if free := c.Snapshot().Free; free != 1 {
		t.Fatalf("%d permits free after the request, want 1: a kept read took one", free)
	}
}

// With db.keeper_pool_max 0 a kept read runs as before: on the request
// pool, under a request permit.
func TestWithoutKeeperConnectionsAKeptReadTakesARequestPermit(t *testing.T) {
	req.Covers(t, "NFR-PERF-001", "CFG-004")
	st, c := admitted(t, "0")
	ctx := bounded(t)
	request, err := store.ReadValue(admission.WithTally(ctx), st, backend)
	if err != nil {
		t.Fatal(err)
	}
	held := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := store.ReadValue(store.OnKeeper(ctx), st, func(ctx context.Context, tx pgx.Tx) (int32, error) {
			p, err := backend(ctx, tx)
			if err == nil && p != request {
				t.Errorf("the kept read ran on %d, want the request pool's one connection %d", p, request)
			}
			close(held)
			<-release
			return p, err
		})
		done <- err
	}()
	<-held
	if free := c.Snapshot().Free; free != 0 {
		t.Errorf("%d permits free while the kept read runs, want 0: it holds the one", free)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
