// Package admission is the priority admission in front of storage (Spec:
// Rate Limiting, Quotas and Priority, gate 4). Its permits equal the storage
// connection pool, so nothing ever waits inside the pool (RATE-008): every
// wait happens in a bounded queue per tier, where priority applies.
//
// A released permit goes to the highest non-empty tier, minus the permits
// higher tiers hold in reserve and within the bulk tier's in-flight cap
// (RATE-009). A waiter older than the aging threshold counts one tier higher
// (RATE-010). A request whose estimated wait does not fit what is left of
// its deadline is refused at once (RATE-011). Within a tier waiters are
// served first in, first out, and no key holds more than its share of
// permits (RATE-016). A later read of a request its keyed caller was
// granted a permit for waits before the new requests' reads of its tier, up
// to the tier's ContinuingQueueLen, so the work admission let in is
// finished rather than thrown away above the knee (NFR-CAP-003); a waiter a
// long wait promoted is never passed by it.
package admission

import (
	"container/list"
	"context"
	"errors"
	"math"
	"sync"
	"sync/atomic"
	"time"
)

// Tier is a priority tier; a smaller value is served first.
type Tier int

// The tiers, highest first.
const (
	Critical Tier = iota
	Standard
	Bulk
	tierCount
)

var tierNames = [tierCount]string{"critical", "standard", "bulk"}

// String returns the tier's name.
func (t Tier) String() string { return tierNames[t] }

// TierNamed returns the tier of a plan's tier name. A name it does not know
// is the bulk tier: the least a misconfigured plan can take.
func TierNamed(name string) Tier {
	for i, n := range tierNames {
		if n == name {
			return Tier(i)
		}
	}
	return Bulk
}

// TierSettings are one tier's queue and caps.
type TierSettings struct {
	// Reserved permits are kept free for this tier and the ones above it.
	Reserved int
	// QueueLen waiters of the tier may wait at once.
	QueueLen int
	// ContinuingQueueLen continuing reads of the tier (later reads of a
	// request the tier's caller was granted a permit for) may wait at once
	// before the new requests' reads; one more waits as a new request's
	// read, under QueueLen. 0 gives continuing reads no precedence
	// (NFR-CAP-003).
	ContinuingQueueLen int
	// MaxWait is the longest a waiter of the tier waits.
	MaxWait time.Duration
	// MaxInflight is the most permits the tier may hold at once.
	MaxInflight int
	// PerKey is the most permits one key of the tier's callers may hold,
	// in place of Settings.PerKey; 0 keeps Settings.PerKey. A caller's own
	// tier decides it, not the tier a long wait promoted it to.
	PerKey int
}

// Settings configure a controller.
type Settings struct {
	// Permits equals the storage pool size (RATE-008).
	Permits int
	Tiers   [tierCount]TierSettings
	// PerKey is the most permits one key may hold (RATE-016).
	PerKey int
	// AgingAfter promotes a waiter one tier (RATE-010).
	AgingAfter time.Duration
	// Alpha weighs the newest service time in the moving average.
	Alpha float64
	// Reserve is kept back from the deadline: a wait must leave it free.
	Reserve time.Duration
	// CutHalfLife is the half-life of the hold time of the reads a deadline
	// cut: Retry-After is never shorter than the queues take to drain at it
	// (RATE-011, #218). 0 keeps Retry-After on the moving average alone.
	CutHalfLife time.Duration
}

// ErrOverloaded is the refusal of an overloaded controller; errors.As finds
// the *Refusal carrying the Retry-After estimate.
var ErrOverloaded = errors.New("admission: overloaded")

// Refusal is a shed request.
type Refusal struct {
	// RetryAfter estimates when the queues will have drained.
	RetryAfter time.Duration
}

func (r *Refusal) Error() string { return ErrOverloaded.Error() }

// Unwrap makes errors.Is(err, ErrOverloaded) hold.
func (r *Refusal) Unwrap() error { return ErrOverloaded }

// Caller is who asks for a permit: the tier and the key of the request.
type Caller struct {
	Tier Tier
	Key  string
	// Most is set on the reads others do without (Below): the most permits
	// all such reads may hold at once, whichever keys ask. They wait in a
	// queue of their own behind every other read, and no wait promotes them.
	// 0 is any other read.
	Most int
}

// late reports whether c's reads are those others do without (Below).
func (c Caller) late() bool { return c.Most > 0 }

type callerKey struct{}

// WithCaller returns ctx carrying the caller of its storage reads. A read
// without a caller (a service operation such as readiness) is admitted as
// critical and under no key's share (in-process admission; its shared slot
// is standard, SlotTierOf).
func WithCaller(ctx context.Context, c Caller) context.Context {
	return context.WithValue(ctx, callerKey{}, c)
}

// Below returns ctx whose storage reads are admitted in tier, or in the
// caller's own when that is lower, and hold at most most permits at once
// together with every other request's such reads: what an answer can do
// without waits behind every other read, however long, and leaves the other
// permits free. Such reads count under a share of their key's own, apart from
// its other reads, and the key that holds the fewest is served first, so no
// key keeps another's from their turn. A read without a caller stays one.
// What others wait for is read under Own.
func Below(ctx context.Context, tier Tier, most int) context.Context {
	c, ok := ctx.Value(callerKey{}).(Caller)
	if !ok {
		return ctx
	}
	below := WithCaller(ctx, Caller{Tier: max(c.Tier, tier), Key: c.Key + "|below", Most: most})
	return context.WithValue(below, ownKey{}, ctx)
}

type ownKey struct{}

// Own returns ctx whose storage reads are admitted as they were before Below,
// under the caller's own tier, share and bound (WithBound), or ctx itself
// when it is not Below: a read that other reads wait for (one in flight for
// everybody who asks) must not wait behind them.
func Own(ctx context.Context) context.Context {
	before, ok := ctx.Value(ownKey{}).(context.Context)
	if !ok || !callerFrom(ctx).late() {
		return ctx
	}
	return context.WithValue(WithCaller(ctx, callerFrom(before)), boundKey{}, before.Value(boundKey{}))
}

// MostOf is the most permits the reads under ctx may hold (Below), 0 for
// reads held to their key's share alone.
func MostOf(ctx context.Context) int { return callerFrom(ctx).Most }

func callerFrom(ctx context.Context) Caller {
	c, _ := ctx.Value(callerKey{}).(Caller)
	return c
}

// TierOf returns the tier the storage reads under ctx are admitted in: the
// caller's, or critical for a read without one (in-process admission; its
// shared slot is standard, SlotTierOf).
func TierOf(ctx context.Context) Tier { return callerFrom(ctx).Tier }

// SlotTierOf returns the tier the storage reads under ctx take a slot of the
// shared budget in (NFR-CAP-002): the caller's, or standard for a read
// without one. A service read with no caller (readiness, which anyone may
// ask for without a key, and background reads) must not take the slots the
// budget keeps for critical callers, which the other readers of the store
// rely on too.
func SlotTierOf(ctx context.Context) Tier {
	if c, ok := ctx.Value(callerKey{}).(Caller); ok {
		return c.Tier
	}
	return Standard
}

type tallyKey struct{}

// Tally is what the reads of one request spent: their permit-held time
// (storage), the time they waited for one, and the named statement
// a read had started last when the request's deadline cut it.
type Tally struct {
	storage atomic.Int64
	wait    atomic.Int64

	mu  sync.Mutex
	cut string
	// held is every permit of the request still held, by its number: a read
	// cut by the deadline is answered before its goroutine gives the permit
	// back (after the cancel lands), so the request's log line and its
	// metering, written when the answer is, count it up to their own read.
	held map[uint64]heldPermit
	next uint64
	// granted is every keyed caller a read of the request was granted a
	// permit under (admitted).
	granted map[Caller]bool
}

// heldPermit is a permit a read still holds: since when, on whose clock.
type heldPermit struct {
	since time.Time
	now   func() time.Time
}

// TallyOf is the tally of ctx (WithTally), or nil; a nil tally reads zero.
func TallyOf(ctx context.Context) *Tally {
	t, _ := ctx.Value(tallyKey{}).(*Tally)
	return t
}

// Wait is the time the reads waited for a permit, granted or not.
func (t *Tally) Wait() time.Duration {
	if t == nil {
		return 0
	}
	return time.Duration(t.wait.Load())
}

// Storage is the permit-held time, summed over the request's reads: it
// includes opening each transaction, taking its slot and the Go work inside
// the read, and exceeds the request's duration when reads run at the same
// time. A permit still held (a read the deadline cut, whose cancel is still
// landing) counts up to now.
func (t *Tally) Storage() time.Duration {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	d := time.Duration(t.storage.Load())
	for _, h := range t.held {
		d += h.now().Sub(h.since)
	}
	return d
}

// hold notes a permit granted at since on the clock now, and answers its
// number for release; a nil tally notes nothing.
func (t *Tally) hold(since time.Time, now func() time.Time, c Caller) uint64 {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.held == nil {
		t.held = map[uint64]heldPermit{}
	}
	if c.Key != "" {
		if t.granted == nil {
			t.granted = map[Caller]bool{}
		}
		t.granted[c] = true
	}
	t.next++
	t.held[t.next] = heldPermit{since: since, now: now}
	return t.next
}

// admitted reports whether a read of the request was granted a permit
// before under the keyed caller c: its later reads continue a request
// admission already let in. A read under no key (the key lookup itself,
// before the request's caller is known) never marks a request admitted.
func (t *Tally) admitted(c Caller) bool {
	if t == nil || c.Key == "" {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.granted[c]
}

// release moves permit n, held for took, from the held permits to the sum.
func (t *Tally) release(n uint64, took time.Duration) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.held, n)
	t.storage.Add(int64(took))
}

// Cut is the statement a deadline cut (NoteCut), or "".
func (t *Tally) Cut() string {
	if t == nil {
		return ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cut
}

// WithTally returns ctx counting the storage time of its reads, for usage
// metering (RATE-014), their wait for a permit and the statement a deadline
// cut, for the request's log line. A ctx that already counts keeps its
// tally, so the log line and the metering read the same one.
func WithTally(ctx context.Context) context.Context {
	if TallyOf(ctx) != nil {
		return ctx
	}
	return context.WithValue(ctx, tallyKey{}, new(Tally))
}

// StorageTime is the time the reads under ctx held a permit; zero without a
// tally.
func StorageTime(ctx context.Context) time.Duration { return TallyOf(ctx).Storage() }

// AdmissionWait is the time the reads under ctx waited for a permit, granted
// or not; zero without a tally.
func AdmissionWait(ctx context.Context) time.Duration { return TallyOf(ctx).Wait() }

// NoteCut records name as the statement a read under ctx was running when
// the request's deadline cut it; the first one noted is kept. An empty name
// (no statement had started) records nothing.
func NoteCut(ctx context.Context, name string) {
	t := TallyOf(ctx)
	if t == nil || name == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cut == "" {
		t.cut = name
	}
}

// CutStatement is the statement NoteCut recorded under ctx, or "".
func CutStatement(ctx context.Context) string { return TallyOf(ctx).Cut() }

func addWait(ctx context.Context, d time.Duration) {
	if t := TallyOf(ctx); t != nil {
		t.wait.Add(int64(d))
	}
}

type waiter struct {
	caller Caller
	at     time.Time
	// cont is a read of a request a permit was granted to before (its
	// tally's): it continues work admission already let in (NFR-CAP-003).
	cont    bool
	ready   chan struct{}
	granted bool
	elem    *list.Element
}

// Controller hands out the permits.
type Controller struct {
	s   Settings
	now func() time.Time

	mu       sync.Mutex
	free     int
	inflight [tierCount]int
	perKey   map[string]int
	queues   [tierCount + 1]*list.List // one a tier, and lateQueue
	late     int                       // permits the late reads hold (Caller.Most)
	ewma     time.Duration
	// cut is the hold time of the newest unanswered read, a read a
	// deadline cut or whose transaction could not be opened, as of cutAt;
	// it halves every CutHalfLife after. It floors Retry-After only and
	// never enters the wait estimate: a storm of cut reads tells the
	// refused when storage will have room again without shedding healthy
	// reads after the repair.
	cut   time.Duration
	cutAt time.Time
}

// New returns a controller with every permit free. now is the clock
// (time.Now when nil).
func New(s Settings, now func() time.Time) *Controller {
	if now == nil {
		now = time.Now
	}
	c := &Controller{s: s, now: now, free: s.Permits, perKey: map[string]int{}}
	for i := range c.queues {
		c.queues[i] = list.New()
	}
	return c
}

// AcquireRead waits for a permit for the caller in ctx. It answers a
// *Refusal (errors.Is ErrOverloaded) when the request is shed, or ctx's
// error when the request ends while waiting. release must be called exactly
// once when the read is over, with whether storage answered it: only an
// answered read's time enters the moving average the wait estimate uses
// (RATE-011). A read cut at its deadline, or one whose transaction could not
// be opened, measured the deadline or the failure, not storage: counted, it
// would keep the estimate at the deadline after storage has recovered and
// shed healthy requests at once.
func (c *Controller) AcquireRead(ctx context.Context) (release func(answered bool), err error) {
	b, _ := ctx.Value(boundKey{}).(chan struct{})
	if b == nil {
		return c.acquire(ctx, 0)
	}
	waited, err := c.takeBound(ctx, b)
	if err != nil {
		return nil, err
	}
	r, err := c.acquire(ctx, waited)
	if err != nil {
		<-b
		return nil, err
	}
	var once sync.Once
	return func(answered bool) {
		r(answered)
		once.Do(func() { <-b })
	}, nil
}

type boundKey struct{}

// WithBound returns ctx whose storage reads hold at most n permits at once,
// all together: the reads of one request that runs several answers at the
// same time (a page's cards) take their permits one by one, as any read
// does, so admission counts every connection they use, and no more than n
// of them at once, so one such request never takes the whole pool. A read
// waits for one of the n in its tier's queue time, as for a permit, and the
// wait counts as admission wait: the wait for one of the n and the wait for
// the permit after it are one wait, within the tier's longest wait and up
// to deadline.reserve before the request's deadline, as one read's. n below
// 1 is 1.
func WithBound(ctx context.Context, n int) context.Context {
	return context.WithValue(ctx, boundKey{}, make(chan struct{}, max(n, 1)))
}

// takeBound takes one of the request's bounded permits (WithBound) within
// its tier's longest wait and what is left of its deadline, and says how
// long it waited: a refusal when that passes, ctx's error when the request
// ends first.
func (c *Controller) takeBound(ctx context.Context, b chan struct{}) (waited time.Duration, err error) {
	start := c.now()
	select {
	case b <- struct{}{}:
		return 0, nil
	default:
	}
	budget := c.s.Tiers[callerFrom(ctx).Tier].MaxWait
	if d, ok := ctx.Deadline(); ok {
		budget = min(budget, d.Sub(start)-c.s.Reserve)
	}
	timer := time.NewTimer(max(budget, 0))
	defer timer.Stop()
	defer func() { addWait(ctx, waited) }()
	select {
	case b <- struct{}{}:
		return c.now().Sub(start), nil
	case <-ctx.Done():
		return c.now().Sub(start), ctx.Err()
	case <-timer.C:
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.now().Sub(start), c.refusal(c.now())
	}
}

// acquire is AcquireRead without a request's bound; waited is the time the
// read already waited for its bound, spent of the tier's longest wait.
func (c *Controller) acquire(ctx context.Context, waited time.Duration) (release func(answered bool), err error) {
	caller := callerFrom(ctx)
	ts := c.s.Tiers[caller.Tier]
	w := &waiter{caller: caller, ready: make(chan struct{})}

	c.mu.Lock()
	now := c.now()
	w.at = now
	w.cont = !caller.late() && TallyOf(ctx).admitted(caller) && c.continuing(caller.Tier) < ts.ContinuingQueueLen
	ahead := c.ahead(w, now)
	c.enqueue(w)
	c.dispatch(now)
	if w.granted {
		c.mu.Unlock()
		return c.releaser(ctx, w), nil
	}
	budget := ts.MaxWait - waited
	if d, ok := ctx.Deadline(); ok {
		budget = min(budget, d.Sub(now)-c.s.Reserve)
	}
	estimate := c.estimate(ahead + 1)
	// A continuing read is one of a request already in, which a refusal now
	// would waste: its own bound, ContinuingQueueLen, was judged above, and
	// QueueLen bounds the new requests' reads (NFR-CAP-003).
	if (!w.cont && c.queued(caller) > ts.QueueLen) || budget <= 0 || estimate > budget {
		c.queues[caller.queue()].Remove(w.elem)
		r := c.refusal(now)
		c.mu.Unlock()
		return nil, r
	}
	c.mu.Unlock()

	timer := time.NewTimer(budget)
	defer timer.Stop()
	select {
	case <-w.ready:
	case <-timer.C:
	case <-ctx.Done():
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	addWait(ctx, c.now().Sub(w.at))
	if w.granted {
		// Granted, possibly in the same moment the wait ended: the permit
		// is this request's either way.
		return c.releaser(ctx, w), nil
	}
	c.queues[caller.queue()].Remove(w.elem)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, c.refusal(c.now())
}

// ahead counts the waiters the new waiter w is not served before (before):
// every waiter already there, but for a continuing w the new requests' reads
// of its own tier that no wait has promoted (NFR-CAP-003).
func (c *Controller) ahead(w *waiter, now time.Time) int {
	n := 0
	for i := range c.queues {
		for e := c.queues[i].Front(); e != nil; e = e.Next() {
			if o := e.Value.(*waiter); !c.before(w, o, now) {
				n++
			}
		}
	}
	return n
}

// continuing counts the continuing reads of tier t waiting.
func (c *Controller) continuing(t Tier) int {
	n := 0
	for e := c.queues[t].Front(); e != nil; e = e.Next() {
		if e.Value.(*waiter).cont {
			n++
		}
	}
	return n
}

// lateQueue is the queue of the late reads (Caller.Most), behind the tiers'.
const lateQueue = tierCount

// queue is the queue c's reads wait in.
func (c Caller) queue() Tier {
	if c.late() {
		return lateQueue
	}
	return c.Tier
}

// queued counts the waiters QueueLen bounds for a read of caller: the new
// requests' reads of its tier, or, for a late read, its own key's late ones,
// so late reads take no place of any other and no key fills another's.
func (c *Controller) queued(caller Caller) int {
	if !caller.late() {
		return c.queues[caller.Tier].Len() - c.continuing(caller.Tier)
	}
	n := 0
	for e := c.queues[lateQueue].Front(); e != nil; e = e.Next() {
		if e.Value.(*waiter).caller.Key == caller.Key {
			n++
		}
	}
	return n
}

// enqueue puts w last in its queue; before decides the order.
func (c *Controller) enqueue(w *waiter) { w.elem = c.queues[w.caller.queue()].PushBack(w) }

// before reports whether w is served before o when both may take a permit:
// a late read (Caller.Most) behind every other, and of two the one whose key
// holds fewer late permits; else
// the higher effective tier first, then, between two waiters of the same
// tier that no wait has promoted, a continuing read before a new request's
// (NFR-CAP-003), then the older. A promoted waiter is never passed by a
// continuing read (RATE-010), so a lower tier cannot starve.
func (c *Controller) before(w, o *waiter, now time.Time) bool {
	if w.caller.late() != o.caller.late() {
		return o.caller.late()
	}
	if hw, ho := c.perKey[w.caller.Key], c.perKey[o.caller.Key]; w.caller.late() && hw != ho {
		return hw < ho
	}
	tw, to := c.effective(w, now), c.effective(o, now)
	if tw != to {
		return tw < to
	}
	if w.cont != o.cont && tw == w.caller.Tier && to == o.caller.Tier {
		return w.cont
	}
	return w.at.Before(o.at)
}

// estimate is the time n waiters take to be served by every permit at the
// moving average of service time (RATE-011).
func (c *Controller) estimate(n int) time.Duration {
	return time.Duration(n) * c.ewma / time.Duration(c.s.Permits)
}

// refusal is the answer to a shed request: Retry-After is the time the
// queues as they stand now take to drain, at the moving average of service
// time or, when longer, at the decayed hold time of the reads a deadline
// cut (cutHold): during a storm of cut reads the average still holds its
// value from before the storm (#218).
func (c *Controller) refusal(now time.Time) *Refusal {
	waiting := 0
	for i := range tierCount { // a late read keeps no other waiting
		waiting += c.queues[i].Len()
	}
	return &Refusal{RetryAfter: c.drain(waiting+1, now)}
}

// drain is the time n waiters take to be served, at the average or, when
// longer, at the decayed hold time of the reads a deadline cut (refusal).
func (c *Controller) drain(n int, now time.Time) time.Duration {
	return max(c.estimate(n), time.Duration(n)*c.cutHold(now)/time.Duration(c.s.Permits))
}

// cutHold is the hold time of the newest cut read, halved for every
// CutHalfLife since it was released, to the microsecond; 0 with no
// half-life.
func (c *Controller) cutHold(now time.Time) time.Duration {
	if c.s.CutHalfLife <= 0 || c.cut == 0 {
		return 0
	}
	return time.Duration(float64(c.cut) * math.Exp2(-float64(now.Sub(c.cutAt))/float64(c.s.CutHalfLife))).Round(time.Microsecond)
}

// effective is the tier a waiter counts as: one higher once it has waited
// longer than the aging threshold (RATE-010).
func (c *Controller) effective(w *waiter, now time.Time) Tier {
	if w.caller.Tier > Critical && !w.caller.late() && now.Sub(w.at) >= c.s.AgingAfter {
		return w.caller.Tier - 1
	}
	return w.caller.Tier
}

// keyShare is the most permits one key of tier t may hold.
func (c *Controller) keyShare(t Tier) int { return c.s.keyShare(t) }

// keyShare is the most permits, or places of a gate, one key of tier t may
// hold.
func (s Settings) keyShare(t Tier) int {
	if n := s.Tiers[t].PerKey; n > 0 {
		return n
	}
	return s.PerKey
}

// eligible reports whether w may take a free permit now.
func (c *Controller) eligible(w *waiter, now time.Time) bool {
	t := w.caller.Tier
	if c.inflight[t] >= c.s.Tiers[t].MaxInflight {
		return false
	}
	if w.caller.Key != "" && c.perKey[w.caller.Key] >= c.keyShare(t) {
		return false
	}
	if w.caller.late() && c.late >= w.caller.Most {
		return false
	}
	held := 0
	for above := Critical; above < c.effective(w, now); above++ {
		held += max(0, c.s.Tiers[above].Reserved-c.inflight[above])
	}
	return c.free > held
}

// dispatch hands free permits to waiters: the highest effective tier
// first, the oldest waiter first within it (RATE-009, RATE-016).
func (c *Controller) dispatch(now time.Time) {
	for c.free > 0 {
		var best *waiter
		for i := range c.queues {
			for e := c.queues[i].Front(); e != nil; e = e.Next() {
				w := e.Value.(*waiter)
				if !c.eligible(w, now) {
					continue
				}
				if best == nil || c.before(w, best, now) {
					best = w
				}
			}
		}
		if best == nil {
			return
		}
		c.queues[best.caller.queue()].Remove(best.elem)
		if best.caller.late() {
			c.late++
		}
		c.free--
		c.inflight[best.caller.Tier]++
		c.perKey[best.caller.Key]++
		best.granted = true
		close(best.ready)
	}
}

// releaser returns the release of w's permit: the service time updates the
// request's tally and, for a read storage answered, the moving average, and
// the permit goes to the next waiter. A late read enters neither the average
// nor the cut hold time: no other read queues behind a waiting late one. When
// every permit is taken, another read can still wait for a late one already
// running; the estimate leaves that out, and Caller.Most bounds how many
// permits it can be.
func (c *Controller) releaser(ctx context.Context, w *waiter) func(answered bool) {
	start := c.now()
	tally := TallyOf(ctx)
	held := tally.hold(start, c.now, w.caller)
	var once sync.Once
	return func(answered bool) {
		once.Do(func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			now := c.now()
			took := now.Sub(start)
			tally.release(held, took)
			switch {
			case w.caller.late():
			case !answered:
				c.cut, c.cutAt = max(took, c.cutHold(now)), now
			case c.ewma == 0:
				c.ewma = took
			default:
				c.ewma = time.Duration(c.s.Alpha*float64(took) + (1-c.s.Alpha)*float64(c.ewma))
			}
			c.free++
			c.inflight[w.caller.Tier]--
			if w.caller.late() {
				c.late--
			}
			if c.perKey[w.caller.Key]--; c.perKey[w.caller.Key] == 0 {
				delete(c.perKey, w.caller.Key)
			}
			c.dispatch(now)
		})
	}
}

// Snapshot is the controller's state, for operators and tests.
type Snapshot struct {
	Free     int
	Inflight [tierCount]int
	Waiting  [tierCount]int
	Late     int // the waiting late reads (Caller.Most), in no tier's count
	Average  time.Duration
}

// Snapshot returns the current state.
func (c *Controller) Snapshot() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := Snapshot{Free: c.free, Inflight: c.inflight, Average: c.ewma}
	for i := range tierCount {
		s.Waiting[i] = c.queues[i].Len()
	}
	s.Late = c.queues[lateQueue].Len()
	return s
}

// ExpectedWait is how long a new request's read of caller asked now would
// wait for a slot: 0 while it would get one at once, else the time the reads
// served before it (ahead) and itself take. The reads of the tiers below
// caller's are not among them, unless a long wait has promoted them, and a
// slot kept for the tiers above is none of caller's.
func (c *Controller) ExpectedWait(caller Caller) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	w := &waiter{caller: caller, at: now}
	if c.eligible(w, now) {
		return 0
	}
	return c.drain(c.ahead(w, now)+1, now)
}

// Saturated reports whether every slot is taken and a read waits for one:
// the pressure word the site's shell reads (the platform's pressure route).
func (c *Controller) Saturated() bool {
	s := c.Snapshot()
	waiting := 0
	for _, n := range s.Waiting {
		waiting += n
	}
	return s.Free == 0 && waiting > 0
}
