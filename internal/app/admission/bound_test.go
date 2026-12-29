package admission_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/admission"
	"github.com/mavrovde/viafrei-api/internal/testkit/pace"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// A bounded request's reads hold at most its bound of permits at once, each
// a permit of the controller, and the next read takes the one released.
func TestABoundedRequestHoldsAtMostItsBound(t *testing.T) {
	req.Covers(t, "RATE-008", "FR-PLACE-009")
	c := admission.New(settings(4), nil)
	ctx := admission.WithTally(admission.WithBound(as(admission.Standard, "k"), 2))
	a, b := acquire(t, c, ctx), acquire(t, c, ctx)
	if s := c.Snapshot(); s.Free != 2 {
		t.Fatalf("two bounded reads hold %d permits", 4-s.Free)
	}
	got := make(chan error, 1)
	go func() {
		release, err := c.AcquireRead(ctx)
		if err == nil {
			release(true)
			release(true) // a second release gives nothing back twice
		}
		got <- err
	}()
	time.Sleep(20 * time.Millisecond)
	if s := c.Snapshot(); s.Free != 2 {
		t.Fatalf("a third read past the bound took a permit: %d free", s.Free)
	}
	a()
	if err := <-got; err != nil {
		t.Fatal(err)
	}
	b()
	if s := c.Snapshot(); s.Free != 4 {
		t.Fatalf("free after: %d", s.Free)
	}
	if admission.AdmissionWait(ctx) <= 0 {
		t.Fatal("the wait for the bound is not admission wait")
	}
}

func TestABoundedReadPastItsWaitOrItsRequestIsRefused(t *testing.T) {
	req.Covers(t, "RATE-011", "FR-PLACE-009")
	c := admission.New(settings(4), nil)
	ctx := admission.WithBound(as(admission.Standard, "k"), 0) // below 1 is 1
	hold := acquire(t, c, ctx)
	defer hold()
	if _, err := c.AcquireRead(ctx); !errors.Is(err, admission.ErrOverloaded) {
		t.Fatalf("past the tier's wait: %v", err)
	}
	ended, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := c.AcquireRead(ended); !errors.Is(err, context.Canceled) {
		t.Fatalf("an ended request: %v", err)
	}
	if took, ok := pace.Within(200*time.Millisecond, func() time.Duration {
		short, stop := context.WithTimeout(ctx, 20*time.Millisecond)
		defer stop()
		start := time.Now()
		if _, err := c.AcquireRead(short); err == nil {
			t.Fatal("the deadline did not end the wait")
		}
		return time.Since(start)
	}); !ok {
		t.Fatalf("the deadline did not bound the wait: %s", took)
	}
}

// A bounded read the controller refuses gives its bound back.
func TestARefusedBoundedReadGivesItsBoundBack(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	s := settings(1)
	s.Tiers[admission.Standard].QueueLen = 0
	c := admission.New(s, nil)
	other := acquire(t, c, as(admission.Standard, "o"))
	ctx := admission.WithBound(as(admission.Standard, "k"), 1)
	if _, err := c.AcquireRead(ctx); !errors.Is(err, admission.ErrOverloaded) {
		t.Fatalf("no permit: %v", err)
	}
	other()
	acquire(t, c, ctx)()
}

// A read that waits for its request's bound and then for a permit waits
// once: both within its tier's longest wait together.
func TestABoundedReadWaitsItsTiersWaitOnceInAll(t *testing.T) {
	req.Covers(t, "RATE-011", "FR-PLACE-009")
	c := admission.New(settings(2), nil) // the tier's longest wait is 300 ms
	ctx := admission.WithBound(as(admission.Standard, "k"), 1)
	first, err := c.AcquireRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	other := acquire(t, c, as(admission.Standard, "o"))
	defer other()
	// Another key queues for a permit, so the first read's permit goes to it
	// when the first read ends, and the bounded read waits on for one.
	queued := make(chan func(), 1)
	go func() { queued <- acquire(t, c, as(admission.Standard, "q")) }()
	waitUntil(t, "the other key queues", func() bool { return c.Snapshot().Waiting[admission.Standard] > 0 })
	go func() {
		time.Sleep(200 * time.Millisecond)
		first(true)
	}()
	start := time.Now()
	_, err = c.AcquireRead(ctx)
	took := time.Since(start)
	(<-queued)()
	if !errors.Is(err, admission.ErrOverloaded) || took > 400*time.Millisecond {
		t.Fatalf("refused %v after %s: the bound's wait and the permit's wait are one", err, took)
	}
	if took < 200*time.Millisecond {
		t.Fatalf("answered after %s, before the bound was free", took)
	}
}
