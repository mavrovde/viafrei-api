package store

import (
	"context"
	"log/slog"
	"sort"
	"sync"
	"time"
)

// keptSettings are a kept read's bounds (#365).
//   - refreshAt: an entry is read again, off the request path, once it is this
//     old.
//   - staleFor: an entry answers until it is this old, even when its refresh
//     failed; then it is dropped and the next request reads live.
//   - idle: an entry nobody asked for in this long is no longer refreshed;
//     it is dropped and logged.
//   - timeout: the bound of one background read, the keeper's own, not a
//     request's.
type keptSettings struct {
	refreshAt, staleFor, idle, timeout time.Duration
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

	mu      sync.Mutex
	entries map[string]*keptEntry[V]
}

// keptEntry is one key's last good answer, when it was read and asked for,
// and the read in flight.
type keptEntry[V any] struct {
	read    func(context.Context) (V, error)
	value   V
	has     bool
	at      time.Time
	asked   time.Time
	flight  chan struct{}
	lastErr error
}

func newKept[V any](name string, set keptSettings, now func() time.Time, log *slog.Logger) *kept[V] {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &kept[V]{name: name, set: set, now: now, log: log, entries: map[string]*keptEntry[V]{}}
}

// get answers key's kept answer and when it was read, while it is younger
// than staleFor; otherwise it reads under ctx (the request's own deadline),
// keeps a good answer and answers it. A request arriving while the key is
// being read waits for that read, no longer than its own context, and reads
// itself when that read failed.
func (k *kept[V]) get(ctx context.Context, key string, read func(context.Context) (V, error)) (V, time.Time, error) {
	var zero V
	if err := ctx.Err(); err != nil {
		return zero, time.Time{}, err
	}
	now := k.now()
	k.mu.Lock()
	e := k.entries[key]
	if e == nil {
		e = &keptEntry[V]{read: read}
		k.entries[key] = e
	}
	e.asked = now
	if e.has && now.Sub(e.at) < k.set.staleFor {
		v, at := e.value, e.at
		k.mu.Unlock()
		return v, at, nil
	}
	if f := e.flight; f != nil {
		k.mu.Unlock()
		select {
		case <-f:
		case <-ctx.Done():
			return zero, time.Time{}, ctx.Err()
		}
		k.mu.Lock()
		if e.has && k.now().Sub(e.at) < k.set.staleFor {
			v, at := e.value, e.at
			k.mu.Unlock()
			return v, at, nil
		}
		k.mu.Unlock()
		v, err := read(ctx)
		return v, now, err
	}
	done := make(chan struct{})
	e.flight = done
	k.mu.Unlock()
	return k.finish(e, done, now, func() (V, error) { return read(ctx) })
}

// finish runs one read of e that started at at, keeps a good answer, and
// releases the flight.
func (k *kept[V]) finish(e *keptEntry[V], done chan struct{}, at time.Time, read func() (V, error)) (V, time.Time, error) {
	v, err := read()
	k.mu.Lock()
	if err == nil {
		e.value, e.has, e.at, e.lastErr = v, true, at, nil
	} else {
		e.lastErr = err
	}
	e.flight = nil
	k.mu.Unlock()
	close(done)
	return v, at, err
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
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), k.set.timeout)
	defer cancel()
	start := k.now()
	_, _, err := k.finish(e, done, start, func() (V, error) { return read(rctx) })
	took := k.now().Sub(start)
	if err != nil {
		k.mu.Lock()
		served := -1.0
		if e.has {
			served = k.now().Sub(e.at).Seconds()
		}
		k.mu.Unlock()
		k.log.Warn("kept: refresh failed", "read", k.name, "key", key, "took_ms", took.Milliseconds(), "err", err, "served_age_s", served)
		return
	}
	k.log.Info("kept: refreshed", "read", k.name, "key", key, "took_ms", took.Milliseconds())
}

// warm reads every key of keys once, one at a time, under the keeper's
// timeout each, registering each with its read: the start lap. It returns
// the keys it did not warm before ctx ended.
func (k *kept[V]) warm(ctx context.Context, keys map[string]func(context.Context) (V, error)) []string {
	names := make([]string, 0, len(keys))
	for key := range keys {
		names = append(names, key)
	}
	sort.Strings(names)
	now := k.now()
	k.mu.Lock()
	for _, key := range names {
		if k.entries[key] == nil {
			k.entries[key] = &keptEntry[V]{read: keys[key], asked: now}
		}
	}
	k.mu.Unlock()
	var cold []string
	for _, key := range names {
		if ctx.Err() != nil {
			cold = append(cold, key)
			continue
		}
		k.refresh(ctx, key)
		k.mu.Lock()
		if !k.entries[key].has {
			cold = append(cold, key)
		}
		k.mu.Unlock()
	}
	return cold
}

// step is one tick of the keeper: every entry asked for within idle and due
// (refreshAt old) is read again, one at a time; one that is due longer than
// a tick is logged as lagging; one asked for longer ago than idle, or older
// than staleFor with no newer answer, is dropped and logged.
func (k *kept[V]) step(ctx context.Context, tick time.Duration) {
	now := k.now()
	var due []string
	k.mu.Lock()
	for key, e := range k.entries {
		switch {
		case now.Sub(e.asked) >= k.set.idle:
			delete(k.entries, key)
			k.log.Info("kept: dropped idle", "read", k.name, "key", key, "idle_s", now.Sub(e.asked).Seconds())
		case e.has && now.Sub(e.at) >= k.set.staleFor && e.flight == nil:
			e.has = false
			k.log.Warn("kept: dropped stale", "read", k.name, "key", key, "age_s", now.Sub(e.at).Seconds())
			due = append(due, key)
		case !e.has || now.Sub(e.at) >= k.set.refreshAt:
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

// keep runs step every tick until ctx ends.
func (k *kept[V]) keep(ctx context.Context, tick time.Duration) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			k.step(ctx, tick)
		}
	}
}
