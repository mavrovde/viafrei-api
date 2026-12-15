package store

import (
	"strings"
	"sync"
	"time"
)

// statusMemo keeps the last data-status read of each family set for ttl
// (db.provenance_status_ttl): the provenance's status half
// (api_provenance_fresh) and the lamps' and the situations' sources
// (api_road_sources) are read for the same few family sets by almost every
// answer, about 60 reads a second on prod (2026-12-15), while a family's
// status changes once a feed cycle. A set read within ttl answers that
// read's rows; ttl 0 reads on every ask. Entries older than ttl are dropped
// as a new one is kept, so the memo holds at most the sets asked within ttl.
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

// memoKey is the key of a family set, in the order asked.
func memoKey(families []string) string { return strings.Join(families, "\x00") }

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
