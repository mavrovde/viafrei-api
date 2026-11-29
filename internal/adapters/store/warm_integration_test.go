//go:build integration

package store_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/app/breaker"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// TestATrialReadWarmsThePoolBeforeTheBreakerCloses (mcp #217): the trial
// read that storage answers is answered at once, and the breaker closes
// only once db.pool_max connections are open with every named statement
// the process ran prepared on each.
func TestATrialReadWarmsThePoolBeforeTheBreakerCloses(t *testing.T) {
	ctx := bounded(t)
	now := time.Now()
	changes := make(chan breaker.Change, 4)
	b := breaker.New(breaker.Settings{FailureThreshold: 1, Window: time.Minute, OpenFor: time.Minute, HalfOpenProbes: 1},
		func() time.Time { return now }, func(c breaker.Change) { changes <- c })
	st := openStore(t, ctx, "VFAPI_DB_POOL_MIN=4", "VFAPI_DB_POOL_MAX=4").WithBreaker(b)
	// A read served before the fault: its statements are what is warmed.
	if _, err := st.Addresses(ctx, places.AddressQuery{Street: "Lindenufer", HouseNumber: "1", Limit: 1}, []string{"osm"}); err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, db.ReaderURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	want, err := store.PreparableReads(ctx, conn)
	if err != nil || want == 0 {
		t.Fatalf("%d named statements that ran prepare here: %v", want, err)
	}
	tk, err := b.Allow()
	if err != nil {
		t.Fatal(err)
	}
	tk.Done(breaker.Failure)
	<-changes // closed > open
	now = now.Add(time.Minute)
	if err := st.Read(ctx, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "select 1")
		return err
	}); err != nil {
		t.Fatalf("trial read: %v", err)
	}
	for c := range closing(t, changes) {
		if c.To != breaker.HalfOpen && c.To != breaker.Closed {
			t.Fatalf("change %v > %v, want half-open then closed", c.From, c.To)
		}
	}
	// The four connections, each held by a read of its own at once, carry
	// every statement that ran before.
	ctx = bounded(t)
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		counts  []int
		arrived sync.WaitGroup
	)
	arrived.Add(4)
	for range 4 {
		wg.Go(func() {
			err := st.Read(ctx, func(ctx context.Context, tx pgx.Tx) error {
				arrived.Done()
				arrived.Wait()
				var n int
				if err := tx.QueryRow(ctx, "select count(*) from pg_prepared_statements where name like 'api\\_%'").Scan(&n); err != nil {
					return err
				}
				mu.Lock()
				counts = append(counts, n)
				mu.Unlock()
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for _, n := range counts {
		if n < want {
			t.Errorf("a connection carries %d named statements, want the %d that ran: %v", n, want, counts)
		}
	}
}

// warmWait bounds the wait for a warm-up: deadline.request bounds the
// warm-up itself, at most two seconds, and a margin.
const warmWait = 5 * time.Second

// closing passes on the breaker's changes until it closes, failing the
// test if that takes longer than warmWait.
func closing(t *testing.T, in <-chan breaker.Change) <-chan breaker.Change {
	t.Helper()
	out := make(chan breaker.Change)
	go func() {
		defer close(out)
		for {
			select {
			case c := <-in:
				out <- c
				if c.To == breaker.Closed {
					return
				}
			case <-time.After(warmWait):
				t.Error("the breaker did not close within the warm-up's bound")
				return
			}
		}
	}()
	return out
}

// TestWarmUpFailures: a warm-up whose context ended is an error; a
// statement the server refuses to prepare is left to the read that runs it;
// a connection lost while preparing is an error.
func TestWarmUpFailures(t *testing.T) {
	ctx := bounded(t)
	st := openStore(t, ctx)
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if err := st.Warm(gone); err == nil {
		t.Error("warm-up under an ended context succeeded")
	}
	start := time.Now()
	if err := st.Warm(ctx); err != nil {
		t.Fatal(err)
	}
	t.Logf("warm-up of the pool, %d statements a connection: %s", store.RanReads(), time.Since(start))
	conn, err := pgx.Connect(ctx, db.ReaderURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	// A statement the server refuses is left to the read that runs it.
	if err := store.PrepareOne(ctx, conn, "select from no_such_relation"); err != nil {
		t.Errorf("a refused statement: %v, want no warm-up error", err)
	}
	// A connection lost is the warm-up's error.
	_ = conn.Close(ctx)
	if err := store.PrepareOne(ctx, conn, "select 1"); err == nil {
		t.Error("preparing on a closed connection succeeded")
	}
}

// TestAWarmUpFailureReopensTheBreaker: while the pool warms the breaker
// stays half-open and refuses; a warm-up that storage refused is the
// trial's failure, and the breaker opens again; one cut by its bound is a
// success.
func TestAWarmUpFailureReopensTheBreaker(t *testing.T) {
	ctx := bounded(t)
	now := time.Now()
	changes := make(chan breaker.Change, 8)
	b := breaker.New(breaker.Settings{FailureThreshold: 1, Window: time.Minute, OpenFor: time.Minute, HalfOpenProbes: 1},
		func() time.Time { return now }, func(c breaker.Change) { changes <- c })
	warming, verdict := make(chan struct{}), make(chan error)
	st := openStore(t, ctx).WithBreaker(b).WithWarm(func(ctx context.Context) error {
		warming <- struct{}{}
		err := <-verdict
		if errors.Is(err, context.DeadlineExceeded) {
			<-ctx.Done() // the warm-up's own bound ran out
		}
		return err
	})
	trial := func(want breaker.State, warmErr error) {
		t.Helper()
		ctx := bounded(t)
		tk, err := b.Allow()
		if err == nil {
			tk.Done(breaker.Failure)
		}
		now = now.Add(time.Minute)
		if err := st.Read(ctx, func(context.Context, pgx.Tx) error { return nil }); err != nil {
			t.Fatalf("trial read: %v", err)
		}
		<-warming
		if err := st.Read(ctx, func(context.Context, pgx.Tx) error { return nil }); !errors.As(err, new(*breaker.Refusal)) {
			t.Errorf("read while warming: %v, want the refusal", err)
		}
		verdict <- warmErr
		for {
			select {
			case c := <-changes:
				if c.To == want && c.From == breaker.HalfOpen {
					return
				}
			case <-time.After(warmWait):
				t.Fatalf("no half-open > %v after the warm-up", want)
			}
		}
	}
	trial(breaker.Open, errors.New("storage refused"))
	trial(breaker.Closed, context.DeadlineExceeded)
}
