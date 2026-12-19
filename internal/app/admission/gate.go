package admission

import (
	"context"
	"sync"
	"time"
)

// Gate bounds the reads of a pool of their own that take no permit (the
// rare reads', #338): at most size of them hold a connection at once, at
// most queueLen more wait for one, each no longer than its tier's MaxWait,
// and no key holds or waits for more than its share (RATE-016) of the gate.
// A read beyond the queue or the key's share, or one that waited its
// tier's MaxWait, is refused with a *Refusal (errors.Is ErrOverloaded),
// shed before storage was asked, as the controller sheds.
type Gate struct {
	slots    chan struct{}
	s        Settings
	queueLen int

	mu      sync.Mutex
	waiting int
	perKey  map[string]int
}

// Gate returns a gate of size connections and queueLen waiters, under the
// controller's tiers and key shares.
func (c *Controller) Gate(size, queueLen int) *Gate {
	return &Gate{slots: make(chan struct{}, size), s: c.s, queueLen: queueLen, perKey: map[string]int{}}
}

// Acquire waits for a place of the gate for the caller in ctx. It answers
// a *Refusal when the read is shed, or ctx's error when the read ends
// while waiting. release must be called exactly once when the read is over.
func (g *Gate) Acquire(ctx context.Context) (release func(), err error) {
	c := callerFrom(ctx)
	g.mu.Lock()
	if c.Key != "" && g.perKey[c.Key] >= g.s.keyShare(c.Tier) {
		g.mu.Unlock()
		return nil, g.refusal(c.Tier)
	}
	select {
	case g.slots <- struct{}{}:
		g.perKey[c.Key]++
		g.mu.Unlock()
		return g.releaser(c), nil
	default:
	}
	if g.waiting >= g.queueLen {
		g.mu.Unlock()
		return nil, g.refusal(c.Tier)
	}
	g.waiting++
	g.perKey[c.Key]++
	g.mu.Unlock()
	t := time.NewTimer(g.s.Tiers[c.Tier].MaxWait)
	defer t.Stop()
	select {
	case g.slots <- struct{}{}:
	case <-t.C:
		err = g.refusal(c.Tier)
	case <-ctx.Done():
		err = ctx.Err()
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.waiting--
	if err != nil {
		g.drop(c.Key)
		return nil, err
	}
	return g.releaser(c), nil
}

// refusal is the shed of a read of tier t: retry once a waiter of the tier
// could have been served.
func (g *Gate) refusal(t Tier) *Refusal {
	return &Refusal{RetryAfter: g.s.Tiers[t].MaxWait}
}

// releaser returns the release of c's place.
func (g *Gate) releaser(c Caller) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			<-g.slots
			g.mu.Lock()
			defer g.mu.Unlock()
			g.drop(c.Key)
		})
	}
}

// drop counts one place less for key; g.mu is held.
func (g *Gate) drop(key string) {
	if g.perKey[key]--; g.perKey[key] == 0 {
		delete(g.perKey, key)
	}
}

// GateSnapshot is a gate's state, for operators and tests.
type GateSnapshot struct {
	Held, Waiting int
}

// Snapshot returns the gate's current state.
func (g *Gate) Snapshot() GateSnapshot {
	g.mu.Lock()
	defer g.mu.Unlock()
	return GateSnapshot{Held: len(g.slots), Waiting: g.waiting}
}
