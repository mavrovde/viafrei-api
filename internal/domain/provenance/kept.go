package provenance

import (
	"context"
	"sync"
	"time"
)

type keptKey struct{}

// keptMark is what WithKept puts under ctx: the oldest instant a kept read
// answered a provenance read under it (NoteKeptRead).
type keptMark struct {
	mu sync.Mutex
	at time.Time
}

// WithKept marks the provenance read under ctx as one a kept read may answer
// (#402): the site's Land page answers (the national picture, the motorway
// catalogue, a Land's service alerts) read the same families on every page,
// and their rows already come from kept reads, as of their read. Any other
// answer reads its families' provenance live. The answer reads back the
// instant of a kept provenance read with KeptReadAt on the ctx returned.
func WithKept(ctx context.Context) context.Context {
	return context.WithValue(ctx, keptKey{}, &keptMark{})
}

// Kept reports whether the provenance read under ctx may be answered from a
// kept read (WithKept).
func Kept(ctx context.Context) bool {
	_, ok := ctx.Value(keptKey{}).(*keptMark)
	return ok
}

// NoteKeptRead records that a kept read made at answered a provenance read
// under ctx; the oldest such instant is kept. Outside WithKept, or with a
// zero at, it does nothing.
func NoteKeptRead(ctx context.Context, at time.Time) {
	m, ok := ctx.Value(keptKey{}).(*keptMark)
	if !ok || at.IsZero() {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.at.IsZero() || at.Before(m.at) {
		m.at = at
	}
}

// KeptReadAt is the oldest instant a kept read answered a provenance read
// under ctx (NoteKeptRead), zero when none did: an answer carrying that
// provenance is as of it, never newer.
func KeptReadAt(ctx context.Context) time.Time {
	m, ok := ctx.Value(keptKey{}).(*keptMark)
	if !ok {
		return time.Time{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.at
}
