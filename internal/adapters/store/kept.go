package store

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"sort"
	"sync"
	"time"
)

// keptSettings are a kept read's bounds (#365).
//   - refreshAt: an entry is read again, off the request path, once it is this
//     old.
//   - staleFor: an entry answers until it is this old, even when its refresh
//     failed; then it is dropped and the next request reads live.
//   - spread: each read is due up to this much before refreshAt, by chance, so
//     that two instances started together do not go on reading together; 0
//     reads at refreshAt.
//   - retryFirst, retryMost: how long after the start of a read that failed the
//     next one begins, doubled with each further failure up to retryMost, and
//     never more than half of refreshAt (WithKeptRetry); 0 reads again at every
//     tick.
//   - idle: an entry nobody asked for in this long is no longer refreshed;
//     it is dropped and logged.
//   - timeout: the bound of one background read, the keeper's own, not a
//     request's.
//   - slots: the reads every keeper may run at once, shared by the keepers
//     of a store (WithKeeper's readsAtOnce, db.kept_reads_at_once); nil
//     runs any number.
//   - room: the keeper's share of the entries and the bytes every keeper
//     of a store may hold together (WithKeptRoom, db.kept_max_entries,
//     db.kept_max_bytes and db.kept_reserved_percent); nil holds any
//     number.
type keptSettings struct {
	refreshAt, staleFor, idle, timeout, spread time.Duration
	retryFirst, retryMost                      time.Duration
	slots                                      chan struct{}
	room                                       *keptShare
}

// acquire waits for one of the keepers' read slots, until ctx ends.
func (s keptSettings) acquire(ctx context.Context) error {
	if s.slots == nil {
		return nil
	}
	select {
	case s.slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// release frees a slot acquire took.
func (s keptSettings) release() {
	if s.slots != nil {
		<-s.slots
	}
}

// kept holds the last good answer of one repository read per key (the read's
// real inputs: never a caller's key, header or language), refreshed off the
// request path so that no request pays the read cold (#365). A request finds
// its key's answer while it is younger than staleFor; without one it reads
// live under its own deadline, as it did before, and its key is kept from
// then on. Every refresh that fails, lags or ends an entry is logged, never
// muted: the lines are what the prod check counts.
type kept[V any] struct {
	name string
	set  keptSettings
	now  func() time.Time
	log  *slog.Logger

	// woken asks for a step before the next tick (soon).
	woken chan struct{}

	mu      sync.Mutex
	entries map[string]*keptEntry[V]
}

// setRetry makes k wait after a read that failed: first after one, up to most
// after several (retryAfter).
func (k *kept[V]) setRetry(first, most time.Duration) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.set.retryFirst, k.set.retryMost = first, most
}

// setRoom makes k hold its entries within its share of a room, from its
// next entry on.
func (k *kept[V]) setRoom(room *keptShare) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.set.room = room
}

// keptEntry is one key's last good answer, when it was read and asked for,
// and the read in flight.
type keptEntry[V any] struct {
	read   func(context.Context) (V, error)
	value  V
	has    bool
	at     time.Time
	asked  time.Time
	flight chan struct{}
	// due marks the entry for the next step, whatever its age.
	due bool
	// early is how long before refreshAt its next read is due (spread), and
	// wait until when it is not read at all: its last answer did not fit into
	// the room, and the next would not either, or its last fails reads failed.
	early time.Duration
	wait  time.Time
	fails int
	// key is the entry's key; room is the share that counts it (nil when
	// none did) and size the bytes it counts for its answer (keptSize);
	// gone marks an entry the keeper no longer holds, so a read in flight
	// when it was dropped keeps nothing.
	key  string
	room *keptShare
	size int64
	gone bool
}

func newKept[V any](name string, set keptSettings, now func() time.Time, log *slog.Logger) *kept[V] {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &kept[V]{name: name, set: set, now: now, log: log, woken: make(chan struct{}, 1), entries: map[string]*keptEntry[V]{}}
}

// lookup answers key's kept answer and when it was read, while it is
// younger than staleFor, and marks the key asked. A key not held is
// registered with read for the keeper's next step to read, and answers
// nothing: a request never reads a kept key itself, it reads live, as it did
// before, under its own deadline. due marks a held key for the next step,
// whatever its age (a new question of it its last read did not answer).
func (k *kept[V]) lookup(key string, read func(context.Context) (V, error), due bool) (V, time.Time, bool) {
	var zero V
	now := k.now()
	k.mu.Lock()
	defer k.mu.Unlock()
	e := k.entries[key]
	if e == nil {
		if !k.admitLocked(key, now) {
			return zero, time.Time{}, false
		}
		k.entries[key] = &keptEntry[V]{read: read, asked: now, key: key, room: k.set.room}
		return zero, time.Time{}, false
	}
	e.asked = now
	if due {
		e.due = true
	}
	if e.has && now.Sub(e.at) < k.set.staleFor {
		return e.value, e.at, true
	}
	return zero, time.Time{}, false
}

// soon has the held key read again at once, not at the next tick: once, so a
// key whose read fails then waits for the ticks as any other.
func (k *kept[V]) soon(key string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if e := k.entries[key]; e != nil && !e.due {
		e.due = true
		select {
		case k.woken <- struct{}{}:
		default: // a step is asked for already
		}
	}
}

// held is key's last good answer, however old, without asking for it.
func (k *kept[V]) held(key string) (v V, ok bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if e := k.entries[key]; e != nil && e.has {
		return e.value, true
	}
	return v, false
}

// readInstant is an answer that knows the instant its rows were read at:
// a kept answer's age, and what it answers as of, are that instant's, not
// the one its read started at (#365 review, Should 3).
type readInstant interface {
	readAt() time.Time
}

// failed notes that a request's own read of key failed: the next one waits as
// the keeper's does (retryAfter). It answers false when that is noted already.
// Without the keeper or the key nothing is noted, and every failure is a first.
func (k *kept[V]) failed(key string) bool {
	if k == nil {
		return true
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	e := k.entries[key]
	if e == nil {
		return true
	}
	if e.restingAt(k.now()) {
		return false
	}
	e.fails++
	e.wait = k.now().Add(k.set.retryAfter(e.fails))
	return true
}

// restingAt is whether the last read of e, the keeper's or a request's, failed
// and the next is not due at now.
func (e *keptEntry[V]) restingAt(now time.Time) bool { return e.fails > 0 && now.Before(e.wait) }

// resting is restingAt of key now.
func (k *kept[V]) resting(key string) bool {
	if k == nil {
		return false
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	e := k.entries[key]
	return e != nil && e.restingAt(k.now())
}

// finish runs one read of e that started at at, keeps a good answer as of
// its own read instant when it has one, else at, and releases the flight.
func (k *kept[V]) finish(e *keptEntry[V], done chan struct{}, at time.Time, read func() (V, error)) (V, time.Time, error) {
	start := at
	v, err := read()
	// A value that does not state its instant is as of the read's start:
	// a zero instant would make it stale the moment it is kept.
	if r, ok := any(v).(readInstant); ok && err == nil && !r.readAt().IsZero() {
		at = r.readAt()
	}
	var size int64
	if err == nil && k.set.room != nil {
		size = keptSize(v)
	}
	k.mu.Lock()
	if err == nil && !e.gone {
		e.due, e.fails, e.wait = false, 0, time.Time{}
		if k.fitLocked(e, size) {
			e.value, e.has, e.at, e.early = v, true, at, spreadOf(k.set.spread, rand.Float64()) //nolint:gosec // a spread of reads, no secret
		} else {
			e.wait = k.now().Add(k.set.refreshAt)
		}
	}
	if err != nil {
		e.fails++
		e.wait = start.Add(k.set.retryAfter(e.fails))
	}
	e.flight = nil
	k.mu.Unlock()
	close(done)
	return v, at, err
}

// retryAfter is how long after the start of the last of fails reads that failed
// in a row the next one is not begun. It ends half a tick before the tick it is
// meant for, which a read that began a little after its own tick would miss.
func (s keptSettings) retryAfter(fails int) time.Duration {
	most, after := min(s.retryMost, s.refreshAt/2), s.retryFirst
	for i := 1; i < fails && after < most; i++ {
		after *= 2
	}
	return min(after, most) - s.retryFirst/2
}

// spreadOf is the part of spread that chance, a number from 0 to 1, picks.
func spreadOf(spread time.Duration, chance float64) time.Duration {
	return time.Duration(chance * float64(spread))
}

// refresh reads key again under the keeper's own timeout, unless a read of
// it is in flight; a failure keeps the last good answer and is logged with
// the age of the answer that goes on being served.
func (k *kept[V]) refresh(ctx context.Context, key string) {
	k.mu.Lock()
	e := k.entries[key]
	if e == nil || e.flight != nil {
		k.mu.Unlock()
		return
	}
	done := make(chan struct{})
	e.flight = done
	read := e.read
	k.mu.Unlock()
	// The read waits for a slot of the keepers' own (db.kept_reads_at_once), in
	// flight meanwhile, so the step and the start lap never read it twice.
	if err := k.set.acquire(ctx); err != nil {
		k.mu.Lock()
		e.flight = nil
		k.mu.Unlock()
		close(done)
		k.log.Warn("kept: refresh not started", "read", k.name, "key", key, "err", err)
		return
	}
	defer k.set.release()
	rctx, cancel := context.WithTimeout(onKeeper(context.WithoutCancel(ctx)), k.set.timeout)
	defer cancel()
	start := k.now()
	_, _, err := k.finish(e, done, start, func() (v V, err error) {
		// The keeper's goroutine is no request's: a read's panic, raised
		// again here by ReadValue, would end the process. It fails this
		// refresh instead, with its stack, logged as an error below; the
		// last good answer goes on being served.
		defer func() {
			if p := recover(); p != nil {
				err = asReadPanic(p)
			}
		}()
		return read(rctx)
	})
	took := k.now().Sub(start)
	if err != nil {
		k.mu.Lock()
		served := -1.0
		if e.has {
			served = k.now().Sub(e.at).Seconds()
		}
		k.mu.Unlock()
		if rp, ok := errors.AsType[*ReadPanic](err); ok {
			k.log.Error("kept: refresh panicked", "read", k.name, "key", key, "took_ms", took.Milliseconds(), "served_age_s", served, "panic", rp.Value, "stack", string(rp.Stack))
			return
		}
		k.log.Warn("kept: refresh failed", "read", k.name, "key", key, "took_ms", took.Milliseconds(), "err", err, "served_age_s", served)
		return
	}
	k.log.Info("kept: refreshed", "read", k.name, "key", key, "took_ms", took.Milliseconds())
}

// warm reads every registered key that holds no answer, once, one at a
// time, under the keeper's timeout each: the start lap. A key whose read the
// keeper's step already has in flight is waited for, until ctx ends, not
// read again and not named cold while that read runs (#365: on 2.2.4's first
// prod lap four Land reads were named cold seconds before the step's read
// of them answered). It returns the keys still without an answer, read or
// not before ctx ended.
func (k *kept[V]) warm(ctx context.Context) []string {
	k.mu.Lock()
	var names []string
	for key, e := range k.entries {
		if !e.has {
			names = append(names, key)
		}
	}
	k.mu.Unlock()
	sort.Strings(names)
	var cold []string
	for _, key := range names {
		if ctx.Err() == nil {
			k.refresh(ctx, key)
			k.awaitFlight(ctx, key)
		}
		k.mu.Lock()
		if e := k.entries[key]; e == nil || !e.has {
			cold = append(cold, key)
		}
		k.mu.Unlock()
	}
	return cold
}

// awaitFlight waits until the read of key in flight, if any, has finished,
// or ctx ends.
func (k *kept[V]) awaitFlight(ctx context.Context, key string) {
	k.mu.Lock()
	var done chan struct{}
	if e := k.entries[key]; e != nil {
		done = e.flight
	}
	k.mu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// step is one tick of the keeper: every entry asked for within idle and due
// (refreshAt old) is read again, one at a time; one that is due longer than
// a tick is logged as lagging; one asked for longer ago than idle, or older
// than staleFor with no newer answer, is dropped and logged. One whose last
// answer did not fit into the room is not read before refreshAt has passed, and
// one whose reads fail is read less and less often (retryAfter).
func (k *kept[V]) step(ctx context.Context, tick time.Duration) {
	now := k.now()
	var due []string
	k.mu.Lock()
	for key, e := range k.entries {
		switch {
		case now.Sub(e.asked) >= k.set.idle:
			k.dropLocked(key, e)
			k.log.Info("kept: dropped idle", "read", k.name, "key", key, "idle_s", now.Sub(e.asked).Seconds())
		case e.has && now.Sub(e.at) >= k.set.staleFor && e.flight == nil:
			var zero V
			e.has, e.value = false, zero
			k.fitLocked(e, 0)
			k.log.Warn("kept: dropped stale", "read", k.name, "key", key, "age_s", now.Sub(e.at).Seconds())
			if !now.Before(e.wait) {
				due = append(due, key)
			}
		case now.Before(e.wait):
		case !e.has || e.due || now.Sub(e.at) >= k.set.refreshAt-e.early:
			if e.has {
				if behind := now.Sub(e.at) - k.set.refreshAt; behind > tick {
					k.log.Warn("kept: refresh lagging", "read", k.name, "key", key, "behind_s", behind.Seconds())
				}
			}
			due = append(due, key)
		}
	}
	k.mu.Unlock()
	sort.Strings(due)
	for _, key := range due {
		if ctx.Err() != nil {
			return
		}
		k.refresh(ctx, key)
	}
}

// keep runs step every tick, and at once for a key wanted soon, until ctx
// ends.
func (k *kept[V]) keep(ctx context.Context, tick time.Duration) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-k.woken:
		}
		k.step(ctx, tick)
	}
}
