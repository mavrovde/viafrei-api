package store

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// statusMemo keeps the last data-status read of each family set for ttl
// (db.provenance_status_ttl): the lamps' and the situations' sources
// (api_road_sources; the provenance's status half is held per family,
// freshHeld) are read for the same few family sets by almost every
// answer, about 60 reads a second on prod (2026-12-15), while a family's
// status changes once a source's update cycle. A set read within ttl answers that
// read's rows; ttl 0 reads on every ask. Entries older than ttl are dropped
// as a new one is kept, so the memo holds at most the sets asked within ttl.
// A read is kept under the versions the asking request's answer is tagged
// with (memoKey), so a kept read never answers a request holding newer
// versions than it was read under.
type statusMemo[V any] struct {
	ttl time.Duration

	mu    sync.Mutex
	byKey map[string]memoEntry[V]
}

// memoEntry is one kept read and when it was read.
type memoEntry[V any] struct {
	at time.Time
	v  V
}

// memoKey is the key of the family set families (in the order asked) at
// the versions ctx carries (provenance.WithVersions): the register's
// fingerprint and each family's data and confirmation versions. The answer
// cache reads the versions before the operation and tags its answer with
// them, so every read made for that answer must be no older than they are;
// a read kept under the same versions was made after a read of those
// versions, and one under other versions is never answered. A read without
// versions (one no answer is tagged for: a keeper's, or a request's whose
// answer is not cached, as with the cache off or terms accepted) has a key of
// its own: these reads share one read of the status, at most ttl old, and it
// never answers a tagged answer.
func memoKey(ctx context.Context, families []string) string {
	vs, ok := provenance.VersionsIn(ctx)
	if !ok {
		return "\x02" + strings.Join(families, "\x00")
	}
	var b strings.Builder
	b.WriteString(vs.Register)
	for _, f := range families {
		b.WriteString("\x00" + f + "\x01" + vs.Families[f] + "\x01" + vs.Confirmations[f])
	}
	return b.String()
}

// get is the read of key kept at most ttl before now.
func (m *statusMemo[V]) get(key string, now time.Time) (V, bool) {
	var zero V
	if m.ttl <= 0 {
		return zero, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.byKey[key]
	if !ok || now.Sub(e.at) >= m.ttl {
		return zero, false
	}
	return e.v, true
}

// put keeps v, read at now, as the read of key, and drops every entry
// older than ttl.
func (m *statusMemo[V]) put(key string, now time.Time, v V) {
	if m.ttl <= 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.byKey == nil {
		m.byKey = map[string]memoEntry[V]{}
	}
	for k, e := range m.byKey {
		if now.Sub(e.at) >= m.ttl {
			delete(m.byKey, k)
		}
	}
	m.byKey[key] = memoEntry[V]{at: now, v: v}
}

// size is how many reads the memo holds.
func (m *statusMemo[V]) size() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.byKey)
}
