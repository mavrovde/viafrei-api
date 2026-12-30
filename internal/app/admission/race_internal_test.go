package admission

import (
	"context"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestAPermitGrantedAsTheWaitEndsIsKept: a permit handed to a waiter whose
// request ends at the same moment belongs to that waiter, and is released
// through it; it is never lost. Both endings are made ready at once, so the
// waiter's select takes either; each round must keep the permit count.
func TestAPermitGrantedAsTheWaitEndsIsKept(t *testing.T) {
	req.Covers(t, "RATE-008")
	ts := TierSettings{QueueLen: 1, MaxWait: time.Second, MaxInflight: 1}
	for range 64 {
		c := New(Settings{Permits: 1, Tiers: [tierCount]TierSettings{ts, ts, ts}, PerKey: 1, AgingAfter: time.Hour, Alpha: 1}, nil)
		// The first permit is taken back by hand below, not through its release.
		_, err := c.AcquireRead(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(WithCaller(context.Background(), Caller{Tier: Standard, Key: "k"}))
		done := make(chan func(answered bool), 1)
		go func() {
			release, err := c.AcquireRead(ctx)
			if err != nil {
				t.Error("a granted permit was refused:", err)
			}
			done <- release
		}()
		deadline := time.Now().Add(time.Second)
		for c.Snapshot().Waiting[Standard] == 0 {
			if time.Now().After(deadline) {
				t.Fatal("the waiter never queued")
			}
			time.Sleep(time.Millisecond)
		}
		// Grant and cancel under the lock, so the waiter sees both together.
		c.mu.Lock()
		c.free++
		c.inflight[Critical]--
		delete(c.perKey, "")
		c.dispatch(c.now())
		cancel()
		c.mu.Unlock()
		release := <-done
		if release == nil {
			t.Fatal("no release for a granted permit")
		}
		release(true)
		if s := c.Snapshot(); s.Free != 1 || s.Waiting[Standard] != 0 {
			t.Fatalf("the permit leaked: %+v", s)
		}
	}
}

func TestSaturatedOnlyWhileAReadWaits(t *testing.T) {
	ts := TierSettings{QueueLen: 1, MaxWait: time.Second, MaxInflight: 1}
	c := New(Settings{Permits: 1, Tiers: [tierCount]TierSettings{ts, ts, ts}, PerKey: 1, AgingAfter: time.Hour, Alpha: 1}, nil)
	c.ewma = 100 * time.Millisecond
	if c.Saturated() || c.ExpectedWait(Caller{Tier: Bulk}) != 0 {
		t.Fatal("an idle controller is saturated")
	}
	release, err := c.AcquireRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if c.Saturated() {
		t.Fatal("every slot taken and nobody waiting is not saturated")
	}
	if w := c.ExpectedWait(Caller{Tier: Standard}); w != 100*time.Millisecond {
		t.Fatalf("the next read waits %v, want one read's time", w)
	}
	got := make(chan func(answered bool), 1)
	go func() {
		r, _ := c.AcquireRead(WithCaller(context.Background(), Caller{Tier: Standard, Key: "k"}))
		got <- r
	}()
	deadline := time.Now().Add(time.Second)
	for !c.Saturated() {
		if time.Now().After(deadline) {
			t.Fatal("never saturated with a read waiting")
		}
		time.Sleep(time.Millisecond)
	}
	// The waiting read is a standard one: one of a lower tier waits for it
	// too, one of a higher tier does not.
	for tier, want := range map[Tier]time.Duration{Critical: 100 * time.Millisecond, Standard: 200 * time.Millisecond, Bulk: 200 * time.Millisecond} {
		if w := c.ExpectedWait(Caller{Tier: tier}); w != want {
			t.Errorf("behind one waiting standard read a %v one waits %v, want %v", tier, w, want)
		}
	}
	release(true)
	if r := <-got; r != nil {
		r(true)
	}
	if c.Saturated() {
		t.Fatal("still saturated once the waiter was served")
	}
}

// TestExpectedWaitIsTheCallersOwn: a slot kept for a tier above the caller's
// is no slot of the caller's, a key that holds its share waits though slots
// are free, and the hold time of cut reads counts as for a refusal.
func TestExpectedWaitIsTheCallersOwn(t *testing.T) {
	ts := func(reserved int) TierSettings {
		return TierSettings{Reserved: reserved, QueueLen: 4, MaxWait: time.Second, MaxInflight: 2}
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := New(Settings{Permits: 2, Tiers: [tierCount]TierSettings{ts(1), ts(0), ts(0)}, PerKey: 1, AgingAfter: time.Hour, Alpha: 1, CutHalfLife: time.Hour}, func() time.Time { return at })
	c.ewma = 100 * time.Millisecond
	wait := func(tier Tier, key string, want time.Duration) {
		t.Helper()
		if w := c.ExpectedWait(Caller{Tier: tier, Key: key}); w != want {
			t.Errorf("a %v read of key %q waits %v, want %v", tier, key, w, want)
		}
	}
	wait(Standard, "k", 0)
	release, err := c.AcquireRead(WithCaller(context.Background(), Caller{Tier: Standard, Key: "k"}))
	if err != nil {
		t.Fatal(err)
	}
	wait(Critical, "other", 0)
	wait(Critical, "k", 50*time.Millisecond) // its key holds its share
	wait(Standard, "other", 50*time.Millisecond)
	c.cut, c.cutAt = 600*time.Millisecond, at
	wait(Standard, "other", 300*time.Millisecond)
	release(true)
	wait(Standard, "k", 0)
	if s := c.Snapshot(); s.Free != 2 || s.Waiting != [tierCount]int{} {
		t.Errorf("asking left %+v", s)
	}
}
