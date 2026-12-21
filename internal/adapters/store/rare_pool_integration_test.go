//go:build integration

package store_test

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/app/admission"
	"github.com/mavrovde/viafrei-api/internal/app/breaker"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/runtime/wire"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// #338: an area's punctuality runs on the rare reads' own connections
// (db.rare_pool_max, taken out of db.pool_max), with no request permit:
// while requests hold every permit, the read is answered, as the region
// watch answers it. The permits are the requests' pool alone.
func TestAnAreasPunctualityRunsOnTheRareConnections(t *testing.T) {
	req.Covers(t, "NFR-PERF-001", "CFG-004")
	plain, cp := private(t, append(areaTripDelays(), plantPunctualitySnapshot())...)
	reg, err := plain.Register(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	var fams []string
	for _, r := range reg {
		fams = append(fams, r.Family)
	}
	want, err := plain.Disruptions(bounded(t), transit.DisruptionQuery{Area: "09", Limit: 5, Now: time.Now()}, fams)
	if err != nil || want.Punctuality == nil || want.Punctuality.Previous == nil {
		t.Fatalf("the Land's punctuality and its window before: %+v, %v", want.Punctuality, err)
	}
	cfg, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_URL=" + cp.ReaderURL, "VFAPI_DB_POOL_MAX=4", "VFAPI_DB_RARE_POOL_MAX=1",
		"VFAPI_TIERS_CRITICAL_RESERVED=0", "VFAPI_TIERS_PER_KEY_INFLIGHT=1"}, RequireSecrets: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx := bounded(t)
	st, err := store.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	c := admission.New(wire.AdmissionSettings(cfg), nil)
	st = st.WithAdmission(c)
	if got := st.RareConnections(); got != 1 {
		t.Fatalf("rare connections %d, want 1", got)
	}
	if s := st.RareGate().Snapshot(); s.Held != 0 || s.Waiting != 0 {
		t.Fatalf("the rare gate %+v before any read", s)
	}
	if got := c.Snapshot().Free; got != 3 {
		t.Fatalf("%d permits, want 3: db.pool_max 4 less db.rare_pool_max 1", got)
	}
	free := holdPermits(t, ctx, st, c)
	got, err := st.AreaPunctualityOf(ctx, "09", fams)
	if err != nil {
		t.Fatalf("an area's punctuality while requests hold every permit: %v", err)
	}
	if *got.Previous != *want.Punctuality.Previous || got.TripsObserved != want.Punctuality.TripsObserved || got.TripsLate != want.Punctuality.TripsLate {
		t.Errorf("on the rare connections %+v, want %+v", got, want.Punctuality)
	}
	// An area with no punctuality answers none.
	if p, err := st.AreaPunctualityOf(ctx, "11", fams); err != nil || p != nil {
		t.Errorf("an area without trips: %+v, %v", p, err)
	}
	free()
}

// nothing is a read that asks nothing of its transaction.
func nothing(context.Context, pgx.Tx) (struct{}, error) { return struct{}{}, nil }

// #338: a flood of rare reads beyond their pool and its queue is shed at
// the rare reads' gate, before storage is asked: while one holds the one
// rare connection and one waits, every other is refused overloaded at
// once; the waiter is refused once it waited its tier's wait; a key past
// its share is refused; and a read whose context ends while it waits is
// answered deadline exhausted. None of them counts against the breaker,
// which stays closed and never opened, and no request permit is held
// meanwhile.
func TestAFloodOfRareReadsIsShedAndKeepsTheBreakerClosed(t *testing.T) {
	req.Covers(t, "NFR-PERF-001", "RATE-011", "RATE-016", "NFR-RES-002")
	ctx := bounded(t)
	cfg := readerConfig(t, "VFAPI_DB_POOL_MAX=3", "VFAPI_DB_RARE_POOL_MAX=1", "VFAPI_DB_RARE_QUEUE_LEN=1",
		"VFAPI_TIERS_CRITICAL_RESERVED=0", "VFAPI_TIERS_PER_KEY_INFLIGHT=1", "VFAPI_TIERS_STANDARD_QUEUE_MAX_WAIT=150ms")
	opened, err := store.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(opened.Close)
	var mu sync.Mutex
	var changes []breaker.Change
	b := breaker.New(breaker.Settings{FailureThreshold: 1, Window: time.Minute, OpenFor: time.Minute, HalfOpenProbes: 1}, nil,
		func(c breaker.Change) {
			mu.Lock()
			defer mu.Unlock()
			changes = append(changes, c)
		})
	c := admission.New(wire.AdmissionSettings(cfg), nil)
	st := opened.WithAdmission(c).WithBreaker(b)
	gate := st.RareGate()
	as := func(ctx context.Context, tier admission.Tier, key string) context.Context {
		return store.OnRare(admission.WithCaller(ctx, admission.Caller{Tier: tier, Key: key}))
	}
	// One read holds the one rare connection until released.
	release, held, holder := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		_, err := store.ReadValue(as(ctx, admission.Standard, "a"), st, func(ctx context.Context, tx pgx.Tx) (struct{}, error) {
			_, err := backend(ctx, tx)
			close(held)
			<-release
			return struct{}{}, err
		})
		holder <- err
	}()
	<-held
	if free := c.Snapshot().Free; free != 2 {
		t.Fatalf("%d request permits free while a rare read runs, want all 2", free)
	}
	// One more waits in the queue, and is shed once it waited its tier's
	// 150 ms.
	waiter := make(chan error, 1)
	go func() {
		_, err := store.ReadValue(as(ctx, admission.Standard, "b"), st, nothing)
		waiter <- err
	}()
	for gate.Snapshot().Waiting == 0 {
		time.Sleep(time.Millisecond)
	}
	// The flood: the queue is full, so every other read is shed at once,
	// never reaching storage.
	for i := range 16 {
		start := time.Now()
		_, err := store.ReadValue(as(ctx, admission.Standard, "c"+strconv.Itoa(i)), st, func(context.Context, pgx.Tx) (struct{}, error) {
			t.Error("a shed rare read reached storage")
			return struct{}{}, nil
		})
		var r *admission.Refusal
		if took := time.Since(start); !errors.As(err, &r) || took > 100*time.Millisecond {
			t.Fatalf("a rare read past the queue: %v after %s, want shed at once", err, took)
		}
	}
	if err := <-waiter; !errors.Is(err, admission.ErrOverloaded) {
		t.Fatalf("the waiter past its tier's wait: %v, want overloaded", err)
	}
	// A key past its share of the gate (one) is shed although the queue
	// has room again.
	if _, err := store.ReadValue(as(ctx, admission.Standard, "a"), st, nothing); !errors.Is(err, admission.ErrOverloaded) {
		t.Fatalf("a key past its share: %v, want overloaded", err)
	}
	// A critical waiter (800 ms) whose context ends first is answered
	// deadline exhausted.
	short, cancel := context.WithTimeout(ctx, 600*time.Millisecond)
	defer cancel()
	if _, err := store.ReadValue(as(short, admission.Critical, "d"), st, nothing); !errors.Is(err, store.ErrDeadlineExhausted) {
		t.Fatalf("a waiter whose context ended: %v, want deadline exhausted", err)
	}
	close(release)
	if err := <-holder; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if s := b.Snapshot(); s.State != breaker.Closed || s.Opened != 0 || len(changes) != 0 {
		t.Fatalf("the breaker after the flood: %+v, changes %v; want closed, never opened", s, changes)
	}
	// The gate is free again: a rare read is answered.
	if _, err := store.ReadValue(as(ctx, admission.Standard, "e"), st, func(ctx context.Context, tx pgx.Tx) (int32, error) { return backend(ctx, tx) }); err != nil {
		t.Fatalf("a rare read after the flood: %v", err)
	}
	if s := gate.Snapshot(); s.Held != 0 || s.Waiting != 0 {
		t.Fatalf("the rare gate %+v after the flood, want empty", s)
	}
}
