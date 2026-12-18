package admission_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/admission"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// continuingSettings are settings(1) whose tiers let n continuing reads wait.
func continuingSettings(n int) admission.Settings {
	s := settings(1)
	for i := range s.Tiers {
		s.Tiers[i].ContinuingQueueLen = n
	}
	return s
}

// admitted is a request of tier that one read of has already been granted
// a permit under its key: its next read continues it.
func admitted(t *testing.T, c *admission.Controller, tier admission.Tier, key string) context.Context {
	t.Helper()
	ctx := admission.WithTally(as(tier, key))
	acquire(t, c, ctx)()
	return ctx
}

// served checks the waiters are granted in the order want, releasing each.
func served(t *testing.T, got chan result, want ...string) {
	t.Helper()
	for _, w := range want {
		r := <-got
		if r.err != nil || r.name != w {
			t.Fatalf("served %s (%v), want %s", r.name, r.err, w)
		}
		r.release(true)
	}
}

// A request let in for one read is not wasted at its next: its later reads
// wait before every new request's read of its tier, first in, first out
// among themselves, and a higher tier still goes first (NFR-CAP-003,
// RATE-009).
func TestAContinuingReadIsServedBeforeNewRequests(t *testing.T) {
	req.Covers(t, "NFR-CAP-003", "RATE-009")
	c := admission.New(continuingSettings(4), newClock().now)
	cont1 := admitted(t, c, admission.Standard, "c1")
	cont2 := admitted(t, c, admission.Standard, "c2")
	hold := acquire(t, c, as(admission.Standard, "a"))
	got := make(chan result, 5)
	queue(t, c, as(admission.Standard, "n1"), "new 1", got)
	queue(t, c, cont1, "continuing 1", got)
	queue(t, c, as(admission.Standard, "n2"), "new 2", got)
	queue(t, c, cont2, "continuing 2", got)
	queue(t, c, as(admission.Critical, "x"), "critical", got)
	hold()
	served(t, got, "critical", "continuing 1", "continuing 2", "new 1", "new 2")
}

// A waiter a long wait promoted is never passed by a continuing read: a
// standard request's read promoted to critical, and a bulk waiter counting
// as standard, both go before a continuing standard read, so no tier
// starves (NFR-CAP-003, RATE-010).
func TestAContinuingReadNeverPassesAPromotedWaiter(t *testing.T) {
	req.Covers(t, "NFR-CAP-003", "RATE-010")
	clk := newClock()
	s := continuingSettings(4)
	s.AgingAfter = 100 * time.Millisecond
	for i := range s.Tiers {
		s.Tiers[i].MaxWait = time.Second
	}
	c := admission.New(s, clk.now)
	cont := admitted(t, c, admission.Standard, "c")
	hold := acquire(t, c, as(admission.Standard, "a"))
	got := make(chan result, 3)
	queue(t, c, as(admission.Bulk, "b"), "promoted bulk", got)
	queue(t, c, as(admission.Standard, "n"), "promoted new", got)
	clk.advance(200 * time.Millisecond)
	queue(t, c, cont, "continuing", got)
	hold()
	served(t, got, "promoted new", "promoted bulk", "continuing")
}

// The continuing reads have their own bound: past continuing_queue_len a
// continuing read waits as a new request's, under queue_len, so the queue
// never holds more than both bounds (NFR-CAP-003, RATE-011).
func TestContinuingReadsAreBounded(t *testing.T) {
	req.Covers(t, "NFR-CAP-003", "RATE-011")
	s := continuingSettings(1)
	s.Tiers[admission.Standard].QueueLen = 2
	c := admission.New(s, newClock().now)
	cont1 := admitted(t, c, admission.Standard, "c1")
	cont2 := admitted(t, c, admission.Standard, "c2")
	hold := acquire(t, c, as(admission.Standard, "a"))
	got := make(chan result, 3)
	queue(t, c, as(admission.Standard, "n1"), "new 1", got)
	queue(t, c, as(admission.Standard, "n2"), "new 2", got)
	if _, err := c.AcquireRead(as(admission.Standard, "n3")); !errors.Is(err, admission.ErrOverloaded) {
		t.Fatalf("a new request over the full queue: %v", err)
	}
	queue(t, c, cont1, "continuing 1", got)
	if _, err := c.AcquireRead(cont2); !errors.Is(err, admission.ErrOverloaded) {
		t.Fatalf("a continuing read past its bound, with the new requests' queue full: %v", err)
	}
	if n := c.Snapshot().Waiting[admission.Standard]; n != 3 {
		t.Fatalf("%d waiting, want queue_len 2 + continuing_queue_len 1", n)
	}
	hold()
	served(t, got, "continuing 1", "new 1", "new 2")
}

// Past its bound a continuing read gets no precedence; with the bound 0 no
// read does.
func TestAContinuingReadPastItsBoundWaitsAsANewOne(t *testing.T) {
	req.Covers(t, "NFR-CAP-003")
	for _, n := range []int{0, 1} {
		c := admission.New(continuingSettings(n), newClock().now)
		cont1 := admitted(t, c, admission.Standard, "c1")
		cont2 := admitted(t, c, admission.Standard, "c2")
		hold := acquire(t, c, as(admission.Standard, "a"))
		got := make(chan result, 3)
		queue(t, c, as(admission.Standard, "n1"), "new", got)
		queue(t, c, cont1, "continuing 1", got)
		queue(t, c, cont2, "continuing 2", got)
		hold()
		if n == 0 {
			served(t, got, "new", "continuing 1", "continuing 2")
		} else {
			served(t, got, "continuing 1", "new", "continuing 2")
		}
	}
}

// Only a permit granted under the request's own keyed caller makes it
// continuing: a read before the caller is known (the key lookup, under no
// key), or under another caller, does not (NFR-CAP-003).
func TestOnlyTheRequestsOwnCallerMakesItContinuing(t *testing.T) {
	req.Covers(t, "NFR-CAP-003")
	c := admission.New(continuingSettings(4), newClock().now)
	lookup := admission.WithTally(context.Background())
	acquire(t, c, lookup)()
	keyed := admission.WithCaller(lookup, admission.Caller{Tier: admission.Standard, Key: "k"})
	other := admission.WithTally(as(admission.Standard, "o"))
	acquire(t, c, other)()
	otherKey := admission.WithCaller(other, admission.Caller{Tier: admission.Standard, Key: "p"})
	hold := acquire(t, c, as(admission.Standard, "a"))
	got := make(chan result, 3)
	queue(t, c, as(admission.Standard, "n"), "new", got)
	queue(t, c, keyed, "after the lookup", got)
	queue(t, c, otherKey, "under another key", got)
	hold()
	served(t, got, "new", "after the lookup", "under another key")
}

// The wait a continuing read is judged by counts only the reads served
// before it: a queue of new requests does not refuse it at once (RATE-011).
func TestAContinuingReadsEstimateSkipsTheNewRequests(t *testing.T) {
	req.Covers(t, "NFR-CAP-003", "RATE-011")
	clk := newClock()
	s := continuingSettings(4)
	s.Tiers[admission.Standard].MaxWait = time.Second
	c := admission.New(s, clk.now)
	r := acquire(t, c, as(admission.Standard, "a"))
	clk.advance(100 * time.Millisecond)
	r()
	cont := admitted(t, c, admission.Standard, "c")
	hold := acquire(t, c, as(admission.Standard, "a"))
	got := make(chan result, 3)
	queue(t, c, as(admission.Standard, "n1"), "new 1", got)
	queue(t, c, as(admission.Standard, "n2"), "new 2", got)
	ctx, cancel := context.WithDeadline(as(admission.Standard, "n3"), clk.now().Add(250*time.Millisecond))
	defer cancel()
	if _, err := c.AcquireRead(ctx); !errors.Is(err, admission.ErrOverloaded) {
		t.Fatalf("a new request whose wait does not fit: %v", err)
	}
	cctx, ccancel := context.WithDeadline(cont, clk.now().Add(250*time.Millisecond))
	defer ccancel()
	queue(t, c, cctx, "continuing", got)
	hold()
	served(t, got, "continuing", "new 1", "new 2")
}
