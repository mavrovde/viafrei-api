//go:build integration

package store_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/app/breaker"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// TestATrialReadWarmsThePoolBeforeTheBreakerCloses (mcp #217): the trial
// read that storage answers is answered at once, and the breaker closes
// only once the requests' pool's connections (db.pool_max less
// db.rare_pool_max) are open with every named statement the process ran
// prepared on each.
func TestATrialReadWarmsThePoolBeforeTheBreakerCloses(t *testing.T) {
	ctx := bounded(t)
	now := time.Now()
	changes := make(chan breaker.Change, 4)
	b := breaker.New(breaker.Settings{FailureThreshold: 1, Window: time.Minute, OpenFor: time.Minute, HalfOpenProbes: 1},
		func() time.Time { return now }, func(c breaker.Change) { changes <- c })
	st := openStore(t, ctx, "VFAPI_DB_POOL_MIN=4", "VFAPI_DB_POOL_MAX=5", "VFAPI_DB_READER_CONNECTION_LIMIT=20").WithBreaker(b)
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
	st := openStore(t, ctx, "VFAPI_DB_POOL_MAX=5", "VFAPI_DB_READER_CONNECTION_LIMIT=20")
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if w, err := st.Warm(gone); err == nil || w.Conns != 0 {
		t.Errorf("warm-up under an ended context: %+v, %v; want nothing warmed and its error", w, err)
	}
	// An acquire cut by the deadline warms nothing and says so.
	cut, stop := context.WithDeadline(ctx, time.Now())
	defer stop()
	if w, err := st.Warm(cut); !errors.Is(err, context.DeadlineExceeded) || w.Conns != 0 {
		t.Errorf("warm-up past its deadline: %+v, %v; want nothing warmed and the deadline", w, err)
	}
	start := time.Now()
	w, err := st.Warm(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if w.Conns != 4 || w.Stmts != store.RanReads() {
		t.Errorf("warmed %+v, want the 4 connections of the pool and the %d statements that ran", w, store.RanReads())
	}
	t.Logf("warm-up of the pool, %d statements a connection: %s", w.Stmts, time.Since(start))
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
// trial's failure, and the breaker opens again; one cut by its bound after
// it warmed a connection is a success; one cut before it warmed any (an
// acquire the deadline cut) tells nothing, and the next trial warms again.
// Each is logged with what it warmed, at warn when it ended early.
func TestAWarmUpFailureReopensTheBreaker(t *testing.T) {
	ctx := bounded(t)
	now := time.Now()
	changes := make(chan breaker.Change, 8)
	b := breaker.New(breaker.Settings{FailureThreshold: 1, Window: time.Minute, OpenFor: time.Minute, HalfOpenProbes: 1},
		func() time.Time { return now }, func(c breaker.Change) { changes <- c })
	type answer struct {
		w   store.Warmth
		err error
	}
	warming, verdict := make(chan struct{}), make(chan answer)
	var logs syncBuffer
	st := openStore(t, ctx).WithBreaker(b).WithLogger(slog.New(slog.NewTextHandler(&logs, nil))).
		WithWarm(func(context.Context) (store.Warmth, error) {
			warming <- struct{}{}
			a := <-verdict
			return a.w, a.err
		})
	open := func() {
		t.Helper()
		if tk, err := b.Allow(); err == nil {
			tk.Done(breaker.Failure)
		}
		now = now.Add(time.Minute)
	}
	trial := func(a answer) {
		t.Helper()
		ctx := bounded(t)
		if err := st.Read(ctx, func(context.Context, pgx.Tx) error { return nil }); err != nil {
			t.Fatalf("trial read: %v", err)
		}
		<-warming
		if err := st.Read(ctx, func(context.Context, pgx.Tx) error { return nil }); !errors.As(err, new(*breaker.Refusal)) {
			t.Errorf("read while warming: %v, want the refusal", err)
		}
		verdict <- a
	}
	await := func(want breaker.State) {
		t.Helper()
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
	open()
	trial(answer{store.Warmth{Conns: 1, Stmts: 4}, errors.New("storage refused")})
	await(breaker.Open)
	open()
	trial(answer{store.Warmth{Conns: 1, Stmts: 4}, context.DeadlineExceeded})
	await(breaker.Closed)
	open()
	// Nothing warmed before the bound: the breaker stays half-open and lets
	// the next trial through, which warms again.
	trial(answer{store.Warmth{}, context.DeadlineExceeded})
	ok := false
	for !ok {
		select {
		case c := <-changes:
			if c.From == breaker.HalfOpen {
				t.Fatalf("a warm-up that warmed nothing moved the breaker to %v", c.To)
			}
		case <-time.After(50 * time.Millisecond):
			ok = b.State() == breaker.HalfOpen
		}
	}
	trial(answer{store.Warmth{Conns: 4, Stmts: 4}, nil})
	await(breaker.Closed)
	got := logs.String()
	for _, line := range []string{
		`level=WARN msg="store: the pool's warm-up after a repair ended early" connections=1 statements=4`,
		`outcome=failure err="storage refused"`,
		`outcome=success err="context deadline exceeded"`,
		`connections=0 statements=0`,
		`outcome=ignored`,
		`level=INFO msg="store: the pool is warm after a repair" connections=4 statements=4`,
	} {
		if !strings.Contains(got, line) {
			t.Errorf("the warm-up's log lacks %q:\n%s", line, got)
		}
	}
}

// TestTheTrialsOfOneHalfOpenPeriodShareOneWarmUp (mcp #217): with
// db.breaker.half_open_probes at its default, 2, both trials that succeed
// together wait for one warm-up, and the breaker closes once.
func TestTheTrialsOfOneHalfOpenPeriodShareOneWarmUp(t *testing.T) {
	ctx := bounded(t)
	now := time.Now()
	changes := make(chan breaker.Change, 8)
	b := breaker.New(breaker.Settings{FailureThreshold: 1, Window: time.Minute, OpenFor: time.Minute, HalfOpenProbes: 2},
		func() time.Time { return now }, func(c breaker.Change) { changes <- c })
	var calls atomic.Int32
	release := make(chan struct{})
	started := make(chan struct{}, 2)
	st := openStore(t, ctx).WithBreaker(b).WithWarm(func(context.Context) (store.Warmth, error) {
		calls.Add(1)
		started <- struct{}{}
		<-release
		return store.Warmth{Conns: 3, Stmts: 1}, nil
	})
	tk, err := b.Allow()
	if err != nil {
		t.Fatal(err)
	}
	tk.Done(breaker.Failure)
	<-changes // closed > open
	now = now.Add(time.Minute)
	for range 2 {
		if err := st.Read(ctx, func(context.Context, pgx.Tx) error { return nil }); err != nil {
			t.Fatalf("trial read: %v", err)
		}
	}
	<-started
	// The second trial's warm-up would have started by now.
	select {
	case <-started:
		t.Fatal("a second warm-up started for the same half-open period")
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	closed := 0
	for c := range closing(t, changes) {
		if c.To == breaker.Closed {
			closed++
		}
	}
	if n := calls.Load(); n != 1 || closed != 1 {
		t.Errorf("%d warm-ups, %d closings; want one of each", n, closed)
	}
}

// syncBuffer is a bytes.Buffer safe for the logger's writes from the
// read's goroutine.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
