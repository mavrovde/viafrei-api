package admission_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/admission"
	"github.com/mavrovde/viafrei-api/internal/testkit/pace"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// clock is a settable clock: the controller reads it for arrival times,
// aging and service times; the waits themselves use real timers.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

// newClock starts at the real time, so a deadline taken from it is a real
// deadline too.
func newClock() *clock { return &clock{t: time.Now()} }

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// settings are permits permits, every tier with a queue of 8 and a wait of
// 300 ms, no reservations, no bulk cap below the permits.
func settings(permits int) admission.Settings {
	t := admission.TierSettings{QueueLen: 8, MaxWait: 300 * time.Millisecond, MaxInflight: permits}
	return admission.Settings{
		Permits: permits, Tiers: [3]admission.TierSettings{t, t, t},
		PerKey: permits, AgingAfter: time.Hour, Alpha: 0.5,
	}
}

func as(tier admission.Tier, key string) context.Context {
	return admission.WithCaller(context.Background(), admission.Caller{Tier: tier, Key: key})
}

func acquire(t *testing.T, c *admission.Controller, ctx context.Context) func() {
	t.Helper()
	release, err := c.AcquireRead(ctx)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	return func() { release(true) }
}

// waitUntil polls cond for at most one second.
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("%s did not happen within 1 s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

type result struct {
	name    string
	release func(answered bool)
	err     error
}

// queue starts an AcquireRead for ctx in the background and waits until it is
// queued.
func queue(t *testing.T, c *admission.Controller, ctx context.Context, name string, out chan<- result) {
	t.Helper()
	before := waiting(c)
	go func() {
		r, err := c.AcquireRead(ctx)
		out <- result{name, r, err}
	}()
	waitUntil(t, name+" queued", func() bool { return waiting(c) > before })
}

func waiting(c *admission.Controller) int {
	s := c.Snapshot()
	return s.Waiting[0] + s.Waiting[1] + s.Waiting[2]
}

func TestTierNames(t *testing.T) {
	req.Covers(t, "RATE-009")
	for _, tier := range []admission.Tier{admission.Critical, admission.Standard, admission.Bulk} {
		if admission.TierNamed(tier.String()) != tier {
			t.Errorf("%v does not round-trip", tier)
		}
	}
	if admission.TierNamed("gold") != admission.Bulk {
		t.Error("an unknown tier is not bulk")
	}
}

// TestAHeldPermitCountsUpToNow: a request answered while one of its reads
// still holds its permit (a read cut at the deadline, its cancel still
// landing) counts that read up to now, and its release adds it once.
func TestAHeldPermitCountsUpToNow(t *testing.T) {
	req.Covers(t, "RATE-014")
	clk := newClock()
	c := admission.New(settings(2), clk.now)
	ctx := admission.WithTally(as(admission.Standard, "k"))
	done := acquire(t, c, ctx)
	clk.advance(30 * time.Millisecond)
	done()
	held := acquire(t, c, ctx)
	clk.advance(50 * time.Millisecond)
	if got := admission.StorageTime(ctx); got != 80*time.Millisecond {
		t.Fatalf("storage time with a permit held 50ms after a 30ms read: %v, want 80ms", got)
	}
	clk.advance(20 * time.Millisecond)
	if got := admission.StorageTime(ctx); got != 100*time.Millisecond {
		t.Fatalf("a held permit counts up to now: %v, want 100ms", got)
	}
	held()
	clk.advance(time.Second)
	if got := admission.StorageTime(ctx); got != 100*time.Millisecond {
		t.Fatalf("after its release the permit counts its 70ms once: %v, want 100ms", got)
	}
}

func TestAPermitIsGrantedAndReleasedOnce(t *testing.T) {
	req.Covers(t, "RATE-008")
	clk := newClock()
	c := admission.New(settings(2), clk.now)
	ctx := admission.WithTally(as(admission.Standard, "k"))
	release := acquire(t, c, ctx)
	if s := c.Snapshot(); s.Free != 1 || s.Inflight[admission.Standard] != 1 {
		t.Fatalf("after acquire: %+v", s)
	}
	clk.advance(40 * time.Millisecond)
	release()
	release()
	if s := c.Snapshot(); s.Free != 2 || s.Inflight[admission.Standard] != 0 || s.Average != 40*time.Millisecond {
		t.Fatalf("after release: %+v", s)
	}
	if got := admission.StorageTime(ctx); got != 40*time.Millisecond {
		t.Fatalf("storage time %v", got)
	}
	// The moving average weighs the newest service time by alpha.
	release = acquire(t, c, ctx)
	clk.advance(80 * time.Millisecond)
	release()
	if s := c.Snapshot(); s.Average != 60*time.Millisecond {
		t.Fatalf("average %v, want 60ms", s.Average)
	}
	if got := admission.StorageTime(ctx); got != 120*time.Millisecond {
		t.Fatalf("storage time adds up: %v", got)
	}
	if admission.StorageTime(context.Background()) != 0 {
		t.Fatal("storage time without a tally")
	}
	// A read without a caller is critical and under no key.
	release = acquire(t, c, context.Background())
	if s := c.Snapshot(); s.Inflight[admission.Critical] != 1 {
		t.Fatalf("a read without a caller: %+v", s)
	}
	release()
}

func TestAReleasedPermitGoesToTheHighestTierFirstInFirstOut(t *testing.T) {
	req.Covers(t, "RATE-009", "RATE-016")
	c := admission.New(settings(1), newClock().now)
	hold := acquire(t, c, as(admission.Standard, "a"))
	got := make(chan result, 4)
	queue(t, c, as(admission.Bulk, "b"), "bulk", got)
	queue(t, c, as(admission.Standard, "s1"), "standard 1", got)
	queue(t, c, as(admission.Standard, "s2"), "standard 2", got)
	queue(t, c, as(admission.Critical, "c"), "critical", got)
	hold()
	for _, want := range []string{"critical", "standard 1", "standard 2", "bulk"} {
		r := <-got
		if r.err != nil || r.name != want {
			t.Fatalf("served %s (%v), want %s", r.name, r.err, want)
		}
		r.release(true)
	}
}

func TestReservationsKeepPermitsForHigherTiers(t *testing.T) {
	req.Covers(t, "RATE-009")
	s := settings(2)
	s.Tiers[admission.Critical].Reserved = 1
	s.Tiers[admission.Standard].MaxWait = 30 * time.Millisecond
	c := admission.New(s, newClock().now)
	first := acquire(t, c, as(admission.Standard, "a"))
	// One permit is free, but it is critical's reservation.
	_, err := c.AcquireRead(as(admission.Standard, "b"))
	var refusal *admission.Refusal
	if !errors.As(err, &refusal) || !errors.Is(err, admission.ErrOverloaded) || err.Error() != admission.ErrOverloaded.Error() {
		t.Fatalf("standard took the reserved permit: %v", err)
	}
	crit := acquire(t, c, as(admission.Critical, "c"))
	defer crit()
	// While critical holds its reservation, nothing more is kept for it: a
	// released permit is standard's again.
	first()
	second := acquire(t, c, as(admission.Standard, "b"))
	second()
}

func TestTheBulkCapAndThePerKeyCapHoldWithFreePermits(t *testing.T) {
	req.Covers(t, "RATE-009", "RATE-016")
	s := settings(3)
	s.Tiers[admission.Bulk].MaxInflight = 1
	s.PerKey = 1
	s.Tiers[admission.Bulk].MaxWait = 20 * time.Millisecond
	c := admission.New(s, newClock().now)
	bulk := acquire(t, c, as(admission.Bulk, "a"))
	if _, err := c.AcquireRead(as(admission.Bulk, "b")); !errors.Is(err, admission.ErrOverloaded) {
		t.Fatalf("a second bulk read passed the cap: %v", err)
	}
	bulk()
	// The per-key cap: key a's second read waits while b is served.
	first := acquire(t, c, as(admission.Standard, "a"))
	got := make(chan result, 1)
	queue(t, c, as(admission.Standard, "a"), "a again", got)
	other := acquire(t, c, as(admission.Standard, "b"))
	other()
	if s := c.Snapshot(); s.Waiting[admission.Standard] != 1 {
		t.Fatalf("key a's second read did not wait: %+v", s)
	}
	first()
	r := <-got
	if r.err != nil || r.name != "a again" {
		t.Fatalf("key a's second read: %v", r.err)
	}
	r.release(true)
	if s := c.Snapshot(); s.Free != 3 {
		t.Fatalf("permits leaked: %+v", s)
	}
}

func TestAnOldWaiterIsPromotedOneTier(t *testing.T) {
	req.Covers(t, "RATE-010")
	clk := newClock()
	s := settings(1)
	s.AgingAfter = 100 * time.Millisecond
	c := admission.New(s, clk.now)
	hold := acquire(t, c, as(admission.Critical, "x"))
	got := make(chan result, 3)
	queue(t, c, as(admission.Bulk, "old bulk"), "old bulk", got)
	clk.advance(100 * time.Millisecond)
	// The bulk waiter now counts as standard and is older than this one.
	queue(t, c, as(admission.Standard, "new standard"), "new standard", got)
	queue(t, c, as(admission.Critical, "critical"), "critical", got)
	hold()
	for _, want := range []string{"critical", "old bulk", "new standard"} {
		r := <-got
		if r.err != nil || r.name != want {
			t.Fatalf("served %s, want %s", r.name, want)
		}
		r.release(true)
	}
}

func TestAWaiterBelowTheAgingThresholdIsNotPromoted(t *testing.T) {
	req.Covers(t, "RATE-010")
	clk := newClock()
	s := settings(1)
	s.AgingAfter = 100 * time.Millisecond
	c := admission.New(s, clk.now)
	hold := acquire(t, c, as(admission.Critical, "x"))
	got := make(chan result, 2)
	queue(t, c, as(admission.Bulk, "bulk"), "bulk", got)
	clk.advance(99 * time.Millisecond)
	queue(t, c, as(admission.Standard, "standard"), "standard", got)
	hold()
	for _, want := range []string{"standard", "bulk"} {
		r := <-got
		if r.name != want {
			t.Fatalf("served %s, want %s", r.name, want)
		}
		r.release(true)
	}
}

func TestARequestIsRefusedAtOnceWhenItsWaitWillNotFit(t *testing.T) {
	req.Covers(t, "RATE-011", "RATE-007")
	clk := newClock()
	s := settings(1)
	s.Reserve = 50 * time.Millisecond
	s.Tiers[admission.Standard].MaxWait = time.Second
	c := admission.New(s, clk.now)
	// One read of 200 ms sets the moving average.
	r := acquire(t, c, as(admission.Standard, "a"))
	clk.advance(200 * time.Millisecond)
	r()
	hold := acquire(t, c, as(admission.Standard, "a"))
	defer hold()
	// Position 1 at 200 ms a read on one permit is 200 ms: a deadline of
	// 240 ms minus the reserve of 50 ms leaves 190 ms, so it is refused
	// without waiting.
	var refusal *admission.Refusal
	if took, ok := pace.Within(100*time.Millisecond, func() time.Duration {
		ctx, cancel := context.WithDeadline(as(admission.Standard, "b"), clk.now().Add(240*time.Millisecond))
		defer cancel()
		start := time.Now()
		if _, err := c.AcquireRead(ctx); !errors.As(err, &refusal) {
			t.Fatalf("not refused: %v", err)
		}
		return time.Since(start)
	}); !ok {
		t.Fatalf("not refused at once: after %v", took)
	}
	// Retry-After is the drain of what waits now plus this request.
	if refusal.RetryAfter != 200*time.Millisecond {
		t.Fatalf("retry after %v", refusal.RetryAfter)
	}
	// A deadline inside the reserve is refused too, whatever the average.
	ctx2, cancel2 := context.WithDeadline(as(admission.Standard, "b"), clk.now().Add(50*time.Millisecond))
	defer cancel2()
	if _, err := c.AcquireRead(ctx2); !errors.Is(err, admission.ErrOverloaded) {
		t.Fatalf("a budget inside the reserve: %v", err)
	}
	// With room for the wait the request queues and times out at its
	// deadline instead.
	ctx3, cancel3 := context.WithDeadline(as(admission.Standard, "b"), clk.now().Add(300*time.Millisecond))
	defer cancel3()
	start := time.Now()
	if _, err := c.AcquireRead(ctx3); !errors.Is(err, admission.ErrOverloaded) || time.Since(start) < 200*time.Millisecond {
		t.Fatalf("a request that fits did not wait out its budget: %v", err)
	}
}

// During a storm of reads a deadline cut, the moving average keeps its
// value from before the storm (only answered reads enter it), so a refusal
// would say come back in its 100 ms; the cut reads' hold time floors
// Retry-After instead, halving every CutHalfLife, and never moves the wait
// estimate: the next read that fits is still admitted (#218).
func TestRetryAfterIsFlooredByTheReadsADeadlineCut(t *testing.T) {
	req.Covers(t, "RATE-011")
	clk := newClock()
	s := settings(1)
	s.Tiers[admission.Standard].MaxWait = time.Second
	s.Tiers[admission.Standard].QueueLen = 0
	s.CutHalfLife = 2 * time.Second
	c := admission.New(s, clk.now)
	r := acquire(t, c, as(admission.Standard, "a"))
	clk.advance(100 * time.Millisecond)
	r()
	refused := func() time.Duration {
		t.Helper()
		// The holder takes no time and is not answered: it moves neither
		// the average nor (being shorter) the floor.
		hold, err := c.AcquireRead(as(admission.Standard, "a"))
		if err != nil {
			t.Fatal(err)
		}
		defer hold(false)
		_, err = c.AcquireRead(as(admission.Standard, "b"))
		var refusal *admission.Refusal
		if !errors.As(err, &refusal) {
			t.Fatalf("not refused: %v", err)
		}
		return refusal.RetryAfter
	}
	if got := refused(); got != 100*time.Millisecond {
		t.Fatalf("before the storm: retry after %v", got)
	}
	cut, err := c.AcquireRead(as(admission.Standard, "a"))
	if err != nil {
		t.Fatal(err)
	}
	clk.advance(1600 * time.Millisecond)
	cut(false)
	if got := refused(); got != 1600*time.Millisecond {
		t.Fatalf("in the storm: retry after %v", got)
	}
	if c.Snapshot().Average != 100*time.Millisecond {
		t.Fatalf("a cut read entered the average: %v", c.Snapshot().Average)
	}
	// A shorter cut read does not lower the floor; the floor halves.
	short, _ := c.AcquireRead(as(admission.Standard, "a"))
	clk.advance(time.Millisecond)
	short(false)
	clk.advance(1999 * time.Millisecond)
	if got := refused(); got != 800*time.Millisecond {
		t.Fatalf("one half-life on: retry after %v", got)
	}
	clk.advance(time.Minute)
	if got := refused(); got != 100*time.Millisecond {
		t.Fatalf("after the storm: retry after %v", got)
	}
	// No half-life: the average alone.
	s.CutHalfLife = 0
	c = admission.New(s, clk.now)
	r = acquire(t, c, as(admission.Standard, "a"))
	clk.advance(100 * time.Millisecond)
	r()
	cut, _ = c.AcquireRead(as(admission.Standard, "a"))
	clk.advance(time.Second)
	cut(false)
	if got := refused(); got != 100*time.Millisecond {
		t.Fatalf("no half-life: retry after %v", got)
	}
}

func TestAFullQueueShedsAndTheWaitIsBounded(t *testing.T) {
	req.Covers(t, "RATE-012")
	s := settings(1)
	s.Tiers[admission.Bulk].QueueLen = 1
	s.Tiers[admission.Bulk].MaxWait = 50 * time.Millisecond
	c := admission.New(s, newClock().now)
	hold := acquire(t, c, as(admission.Critical, "x"))
	defer hold()
	got := make(chan result, 1)
	queue(t, c, as(admission.Bulk, "b1"), "b1", got)
	// The queue holds one: the second bulk request is shed at once.
	if _, err := c.AcquireRead(as(admission.Bulk, "b2")); !errors.Is(err, admission.ErrOverloaded) {
		t.Fatalf("over the queue: %v", err)
	}
	// The queued one is shed when its wait ends, and leaves the queue.
	r := <-got
	if !errors.Is(r.err, admission.ErrOverloaded) || r.release != nil {
		t.Fatalf("after its wait: %v", r.err)
	}
	if waiting(c) != 0 {
		t.Fatal("a shed waiter stayed in the queue")
	}
}

func TestARequestThatEndsWhileWaitingLeavesTheQueue(t *testing.T) {
	req.Covers(t, "RATE-011")
	c := admission.New(settings(1), newClock().now)
	hold := acquire(t, c, as(admission.Critical, "x"))
	ctx, cancel := context.WithCancel(as(admission.Standard, "a"))
	got := make(chan result, 1)
	queue(t, c, ctx, "a", got)
	cancel()
	r := <-got
	if !errors.Is(r.err, context.Canceled) || errors.Is(r.err, admission.ErrOverloaded) {
		t.Fatalf("a cancelled wait: %v", r.err)
	}
	hold()
	if s := c.Snapshot(); s.Free != 1 || waiting(c) != 0 {
		t.Fatalf("after a cancelled wait: %+v", s)
	}
}

func TestTierOfReadsTheCallersTier(t *testing.T) {
	req.Covers(t, "NFR-CAP-002")
	if got := admission.TierOf(context.Background()); got != admission.Critical {
		t.Errorf("a read without a caller is admitted as %v", got)
	}
	if got := admission.TierOf(admission.WithCaller(context.Background(), admission.Caller{Tier: admission.Bulk, Key: "k"})); got != admission.Bulk {
		t.Errorf("a bulk caller reads as %v", got)
	}
}

func TestAReadWithoutACallerTakesNoCriticalSlot(t *testing.T) {
	req.Covers(t, "NFR-CAP-002")
	if got := admission.SlotTierOf(context.Background()); got != admission.Standard {
		t.Errorf("a read without a caller takes its shared slot as %v, want standard", got)
	}
	for _, tier := range []admission.Tier{admission.Critical, admission.Standard, admission.Bulk} {
		if got := admission.SlotTierOf(admission.WithCaller(context.Background(), admission.Caller{Tier: tier, Key: "k"})); got != tier {
			t.Errorf("a %v caller takes its shared slot as %v", tier, got)
		}
	}
}

// A service key that carries many users' calls (the MCP server's, on a
// critical-tier plan) holds as many permits as its tier's own share allows,
// while a standard key keeps the general share: 16 parallel reads of the
// critical key are all admitted at once, a standard key's fifth waits.
func TestATiersOwnKeyShareAdmitsAServiceKeysConcurrency(t *testing.T) {
	req.Covers(t, "RATE-016")
	s := settings(16)
	s.PerKey = 4
	s.Tiers[admission.Critical].PerKey = 16
	s.Tiers[admission.Standard].MaxWait = 20 * time.Millisecond
	c := admission.New(s, newClock().now)
	var held []func()
	for range 16 {
		held = append(held, acquire(t, c, as(admission.Critical, "mcp")))
	}
	if s := c.Snapshot(); s.Free != 0 || s.Inflight[admission.Critical] != 16 {
		t.Fatalf("the service key's reads: %+v", s)
	}
	for _, r := range held {
		r()
	}
	held = held[:0]
	for range 4 {
		held = append(held, acquire(t, c, as(admission.Standard, "site")))
	}
	if _, err := c.AcquireRead(as(admission.Standard, "site")); !errors.Is(err, admission.ErrOverloaded) {
		t.Fatalf("a standard key's fifth read passed the general share: %v", err)
	}
	for _, r := range held {
		r()
	}
	if s := c.Snapshot(); s.Free != 16 {
		t.Fatalf("permits leaked: %+v", s)
	}
}

// TestAReadsWaitForAPermitIsTallied: the time a read waited for a permit,
// granted or given up at its deadline, is added to its request's tally; a
// permit granted at once adds nothing.
func TestAReadsWaitForAPermitIsTallied(t *testing.T) {
	clk := newClock()
	c := admission.New(settings(1), clk.now)
	ctx := admission.WithTally(as(admission.Standard, "k"))
	hold := acquire(t, c, ctx)
	if got := admission.AdmissionWait(ctx); got != 0 {
		t.Fatalf("a permit granted at once waited %v", got)
	}
	got := make(chan result, 1)
	queue(t, c, ctx, "waiter", got)
	clk.advance(70 * time.Millisecond)
	hold()
	r := <-got
	if r.err != nil {
		t.Fatal(r.err)
	}
	r.release(true)
	if w := admission.AdmissionWait(ctx); w != 70*time.Millisecond {
		t.Fatalf("waited %v, want 70ms", w)
	}
	// A wait the deadline ends counts too.
	hold = acquire(t, c, as(admission.Standard, "other"))
	defer hold()
	dctx, cancel := context.WithCancel(ctx)
	queue(t, c, dctx, "cut", got)
	clk.advance(30 * time.Millisecond)
	cancel()
	if r := <-got; r.err == nil {
		t.Fatal("a cancelled wait was granted")
	}
	if w := admission.AdmissionWait(ctx); w != 100*time.Millisecond {
		t.Fatalf("waited %v, want 100ms", w)
	}
	if admission.AdmissionWait(context.Background()) != 0 {
		t.Fatal("a wait without a tally")
	}
}

// TestTheFirstCutStatementIsKept: the statement a deadline cut is the first
// one noted; an empty name notes nothing; WithTally on a tallied context
// keeps its tally, so the log line reads what the metering reads.
func TestTheFirstCutStatementIsKept(t *testing.T) {
	ctx := admission.WithTally(context.Background())
	admission.NoteCut(ctx, "")
	if got := admission.CutStatement(ctx); got != "" {
		t.Fatalf("an empty name was noted: %q", got)
	}
	admission.NoteCut(admission.WithTally(ctx), "api_first")
	admission.NoteCut(ctx, "api_second")
	if got := admission.CutStatement(ctx); got != "api_first" {
		t.Fatalf("cut %q, want api_first", got)
	}
	admission.NoteCut(context.Background(), "api_x")
	if admission.CutStatement(context.Background()) != "" {
		t.Fatal("a cut without a tally")
	}
}

// The site reserve at pool 8 (#168): with the MCP server's key on a share of
// 4 and the general share 4, both keys full at once hold all 8 permits; each
// key's next read is over its own share, so the full service key never takes
// a permit the site's key reads with.
func TestAFullServiceKeyLeavesTheSiteKeyItsShare(t *testing.T) {
	req.Covers(t, "RATE-016")
	s := settings(8)
	s.PerKey = 4
	s.Tiers[admission.Critical].PerKey = 4
	s.Tiers[admission.Critical].MaxWait = 20 * time.Millisecond
	s.Tiers[admission.Standard].MaxWait = 20 * time.Millisecond
	c := admission.New(s, newClock().now)
	var held []func()
	for range 4 {
		held = append(held, acquire(t, c, as(admission.Critical, "mcp")))
	}
	if _, err := c.AcquireRead(as(admission.Critical, "mcp")); !errors.Is(err, admission.ErrOverloaded) {
		t.Fatalf("the service key's fifth read took a site permit: %v", err)
	}
	for range 4 {
		held = append(held, acquire(t, c, as(admission.Standard, "site")))
	}
	if snap := c.Snapshot(); snap.Free != 0 || snap.Inflight[admission.Critical] != 4 || snap.Inflight[admission.Standard] != 4 {
		t.Fatalf("the two keys' reads: %+v", snap)
	}
	if _, err := c.AcquireRead(as(admission.Standard, "site")); !errors.Is(err, admission.ErrOverloaded) {
		t.Fatalf("the site key's fifth read: %v", err)
	}
	for _, r := range held {
		r()
	}
	if snap := c.Snapshot(); snap.Free != 8 {
		t.Fatalf("permits leaked: %+v", snap)
	}
}

// Reads Below are admitted in the tier named, or in their caller's own when
// that is lower, hold at most their number together, whichever keys ask, take
// no permit out of a key's share, and are never served before another read,
// however long they waited.
func TestBelowTakesNoPermitAnotherWaitsFor(t *testing.T) {
	req.Covers(t, "RATE-009")
	s := settings(3)
	s.PerKey, s.AgingAfter = 2, 0
	c := admission.New(s, time.Now)
	below := admission.Below(as(admission.Critical, "k"), admission.Standard, 1)
	if admission.TierOf(below) != admission.Standard || admission.MostOf(below) != 1 || admission.MostOf(as(admission.Critical, "k")) != 0 {
		t.Errorf("tier %s, most %d", admission.TierOf(below), admission.MostOf(below))
	}
	if got := admission.TierOf(admission.Below(as(admission.Bulk, "k"), admission.Standard, 1)); got != admission.Bulk {
		t.Errorf("a bulk caller was raised to %s", got)
	}
	if none := admission.Below(context.Background(), admission.Bulk, 1); admission.TierOf(none) != admission.Critical {
		t.Error("a read without a caller got a tier")
	}
	late := acquire(t, c, below)
	// The caller's own share is whole.
	first, second := acquire(t, c, as(admission.Critical, "k")), acquire(t, c, as(admission.Critical, "k"))
	second()
	// A permit is free, and another key's late read waits all the same;
	// then the pool is full and a read of the caller waits behind it.
	order := make(chan string, 2)
	wait := func(name string, ctx context.Context) {
		release, err := c.AcquireRead(ctx)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			order <- name
			return
		}
		order <- name
		release(true)
	}
	go wait("late", admission.Below(as(admission.Critical, "other"), admission.Standard, 1))
	waitUntil(t, "the late read waits", func() bool { return c.Snapshot().Late == 1 })
	third := acquire(t, c, as(admission.Critical, "k2"))
	go wait("own", as(admission.Critical, "k3"))
	waitUntil(t, "the own read waits", func() bool { return c.Snapshot().Waiting[admission.Critical] == 1 })
	late()
	if a, b := <-order, <-order; a != "own" || b != "late" {
		t.Errorf("served %s, then %s", a, b)
	}
	first()
	third()
}

// One key's late reads keep no other key's from their turn, and take neither
// a place in a tier's queue nor the estimate of its reads.
func TestLateReadsOfOneKeyStarveNobody(t *testing.T) {
	req.Covers(t, "RATE-009", "RATE-016")
	s := settings(4)
	for i := range s.Tiers {
		s.Tiers[i].QueueLen, s.Tiers[i].MaxWait = 3, 5*time.Second
	}
	c := admission.New(s, time.Now)
	lateOf := func(key string) context.Context {
		return admission.Below(as(admission.Critical, key), admission.Standard, 2)
	}
	first, second := acquire(t, c, lateOf("busy")), acquire(t, c, lateOf("busy"))
	order := make(chan string, 8)
	served := make(chan func(bool), 8)
	wait := func(name string, ctx context.Context) {
		release, err := c.AcquireRead(ctx)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			return
		}
		order <- name
		served <- release
	}
	// The busy key fills its own queue: one more is refused, another key's is not.
	for i := range 3 {
		go wait("busy", lateOf("busy"))
		waitUntil(t, "the busy key waits", func() bool { return c.Snapshot().Late == i+1 })
	}
	if _, err := c.AcquireRead(lateOf("busy")); !errors.Is(err, admission.ErrOverloaded) {
		t.Errorf("a full late queue: %v", err)
	}
	go wait("quiet", lateOf("quiet"))
	waitUntil(t, "the quiet key waits", func() bool { return c.Snapshot().Late == 4 })
	// Ordinary standard reads: the two free permits, then their own queue whole.
	a, b := acquire(t, c, as(admission.Standard, "x")), acquire(t, c, as(admission.Standard, "y"))
	for i := range 3 {
		go wait("ordinary", as(admission.Standard, "z"))
		waitUntil(t, "an ordinary read waits", func() bool { return c.Snapshot().Waiting[admission.Standard] == i+1 })
	}
	if _, err := c.AcquireRead(as(admission.Standard, "z")); !errors.Is(err, admission.ErrOverloaded) {
		t.Errorf("a full standard queue: %v", err)
	}
	// Whichever permit is freed, the ordinary reads go first, then the key
	// that holds fewest late permits, though it asked last.
	first()
	a()
	b()
	for range 3 {
		if got := <-order; got != "ordinary" {
			t.Errorf("served %s before an ordinary read", got)
		}
	}
	(<-served)(true)
	if got := <-order; got != "quiet" {
		t.Errorf("served %s before the key that holds none", got)
	}
	second()
	for range 3 {
		(<-served)(true)
	}
	for range 3 {
		if got := <-order; got != "busy" {
			t.Errorf("served %s", got)
		}
		(<-served)(true)
	}
}

// A late read that waits holds none of its request's bounded permits when it
// has a bound of its own, and Own admits a read others wait for as the
// request's: it passes the late ones, in the request's tier, share and bound.
func TestOwnIsTheReadBeforeBelow(t *testing.T) {
	req.Covers(t, "RATE-009")
	s := settings(3)
	s.PerKey = 3
	c := admission.New(s, time.Now)
	ctx := admission.WithBound(as(admission.Critical, "k"), 1)
	if admission.Own(ctx) != ctx {
		t.Error("a read not below was changed")
	}
	below := admission.WithBound(admission.Below(ctx, admission.Standard, 1), 2)
	late := acquire(t, c, below)
	ended := make(chan error, 1)
	waiting, stop := context.WithCancel(below)
	go func() { _, err := c.AcquireRead(waiting); ended <- err }()
	waitUntil(t, "a second late read waits", func() bool { return c.Snapshot().Late == 1 })
	own := admission.Own(below)
	if admission.TierOf(own) != admission.Critical || admission.MostOf(own) != 0 {
		t.Errorf("tier %s, most %d", admission.TierOf(own), admission.MostOf(own))
	}
	read := acquire(t, c, own)
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if _, err := c.AcquireRead(short); err == nil {
		t.Error("the own read took none of the request's bound")
	}
	read()
	acquire(t, c, ctx)()
	stop()
	if err := <-ended; !errors.Is(err, context.Canceled) {
		t.Errorf("the late read: %v", err)
	}
	late()
}

// A late read's time, answered or cut, moves neither the average the wait
// estimate uses nor the Retry-After of the other reads.
func TestLateReadsMoveNoOtherReadsEstimate(t *testing.T) {
	req.Covers(t, "RATE-011")
	now := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	s := settings(1)
	s.CutHalfLife = time.Hour
	s.Tiers[admission.Critical].QueueLen = 0
	c := admission.New(s, func() time.Time { return now })
	read := func(ctx context.Context, took time.Duration, answered bool) {
		t.Helper()
		release, err := c.AcquireRead(ctx)
		if err != nil {
			t.Fatal(err)
		}
		now = now.Add(took)
		release(answered)
	}
	retryAfter := func() time.Duration {
		t.Helper()
		release, err := c.AcquireRead(as(admission.Critical, "holds"))
		if err != nil {
			t.Fatal(err)
		}
		defer release(true)
		_, err = c.AcquireRead(as(admission.Critical, "k"))
		refusal, ok := errors.AsType[*admission.Refusal](err)
		if !ok {
			t.Fatalf("a full queue: %v", err)
		}
		return refusal.RetryAfter
	}
	own := as(admission.Critical, "k")
	late := admission.Below(own, admission.Standard, 1)
	read(own, 10*time.Millisecond, true)
	first, before := c.Snapshot().Average, retryAfter()
	average := c.Snapshot().Average
	read(late, 5*time.Second, true)
	read(late, 5*time.Second, false)
	if got := c.Snapshot().Average; first != 10*time.Millisecond || got != average {
		t.Errorf("average %s, then %s, after late reads %s", first, average, got)
	}
	if got := retryAfter(); got > before {
		t.Errorf("retry after %s, before the late reads %s", got, before)
	}
	// The same reads of the request itself move both.
	read(own, 5*time.Second, false)
	if got := retryAfter(); got <= before {
		t.Errorf("retry after a cut read of its own: %s", got)
	}
}
