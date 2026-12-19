package admission_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/admission"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// A gate of one place and one waiter (#338): the first read holds the
// place, the second waits and is served once it is released, a third
// beyond the queue is shed at once with a Retry-After of its tier's wait,
// and the gate counts what it holds.
func TestAGateHoldsItsSizeAndQueuesItsWaiters(t *testing.T) {
	req.Covers(t, "RATE-008", "RATE-011")
	g := admission.New(settings(4), nil).Gate(1, 1)
	first, err := g.Acquire(as(admission.Standard, "a"))
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan func(), 1)
	go func() {
		r, err := g.Acquire(as(admission.Standard, "b"))
		if err != nil {
			t.Error(err)
		}
		served <- r
	}()
	for g.Snapshot().Waiting == 0 {
		time.Sleep(time.Millisecond)
	}
	var r *admission.Refusal
	if _, err := g.Acquire(as(admission.Critical, "c")); !errors.As(err, &r) || r.RetryAfter != 300*time.Millisecond {
		t.Fatalf("a read beyond the queue: %v, want a refusal after the tier's wait", err)
	}
	if s := g.Snapshot(); s.Held != 1 || s.Waiting != 1 {
		t.Fatalf("snapshot %+v, want 1 held and 1 waiting", s)
	}
	first()
	first() // a second release is nothing
	second := <-served
	second()
	if s := g.Snapshot(); s.Held != 0 || s.Waiting != 0 {
		t.Fatalf("snapshot %+v after both released, want nothing", s)
	}
}

// A waiter is shed once it waited its tier's wait, and one whose context
// ends while waiting is answered its context's error; neither keeps a
// place or the key's share.
func TestAGateShedsAWaiterAfterItsTiersWait(t *testing.T) {
	req.Covers(t, "RATE-011")
	s := settings(4)
	s.Tiers[admission.Bulk].MaxWait = 10 * time.Millisecond
	g := admission.New(s, nil).Gate(1, 4)
	held, err := g.Acquire(as(admission.Standard, "a"))
	if err != nil {
		t.Fatal(err)
	}
	defer held()
	if _, err := g.Acquire(as(admission.Bulk, "b")); !errors.Is(err, admission.ErrOverloaded) {
		t.Fatalf("a waiter past its wait: %v, want overloaded", err)
	}
	ctx, cancel := context.WithTimeout(as(admission.Standard, "b"), 10*time.Millisecond)
	defer cancel()
	if _, err := g.Acquire(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a waiter whose context ended: %v, want its deadline", err)
	}
	if s := g.Snapshot(); s.Held != 1 || s.Waiting != 0 {
		t.Fatalf("snapshot %+v, want the one held", s)
	}
}

// No key holds or waits for more than its share of the gate (RATE-016),
// its tier's own when set; a read with no key is under no share.
func TestAGateKeepsEachKeysShare(t *testing.T) {
	req.Covers(t, "RATE-016")
	s := settings(4)
	s.PerKey = 1
	s.Tiers[admission.Critical].PerKey = 2
	g := admission.New(s, nil).Gate(6, 4)
	a, err := g.Acquire(as(admission.Standard, "a"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.Acquire(as(admission.Standard, "a")); !errors.Is(err, admission.ErrOverloaded) {
		t.Fatalf("a key past its share: %v, want overloaded", err)
	}
	for range 2 {
		r, err := g.Acquire(as(admission.Critical, "svc"))
		if err != nil {
			t.Fatalf("the critical share of 2: %v", err)
		}
		defer r()
	}
	for range 2 {
		r, err := g.Acquire(context.Background())
		if err != nil {
			t.Fatalf("a read with no key: %v", err)
		}
		defer r()
	}
	a()
	if r, err := g.Acquire(as(admission.Standard, "a")); err != nil {
		t.Fatalf("the key's share after its release: %v", err)
	} else {
		r()
	}
}
