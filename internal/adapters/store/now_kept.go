package store

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// nowKeptRead answers one read of Germany now's tiles from its kept read
// while it holds one (WithKeeper), as the platform's digest answers the
// home's national picture from its last round, read again in the
// background: a request never pays the nationwide statements cold (their
// live read takes about a second on prod, more than the site's panel
// deadline). The read is named by read and keyed by the request's audience
// and every input list, each sorted: the statements read nothing else of
// the request. The kept read runs at its own instant (live is called with
// the keeper's clock), and that instant is noted on ctx
// (provenance.NoteKeptRead) when it answers, so the answer is as of its
// oldest read. Without a kept answer the read is registered for the keeper
// and live runs now, at at, as before.
func nowKeptRead[T any](ctx context.Context, s *Store, read string, inputs [][]string, at time.Time,
	live func(ctx context.Context, at time.Time) ([]T, error)) ([]T, error) {
	if s.nowKept == nil {
		return live(ctx, at)
	}
	aud := access.AudienceOf(ctx)
	parts := []string{string(aud), read}
	for _, in := range inputs {
		parts = append(parts, familiesKey(in))
	}
	key := strings.Join(parts, "|")
	r, readAt, ok := s.nowKept.lookup(key, func(ctx context.Context) (keptValue[any], error) {
		ctx = access.WithAudience(ctx, aud)
		now := s.nowFn()
		rows, err := live(ctx, now)
		return keptValue[any]{at: now, v: rows}, err
	}, false)
	if !ok {
		rows, err := liveOnce(ctx, s, "germany_now", key, func(ctx context.Context) ([]T, error) { return live(ctx, at) })
		return slices.Clone(rows), err
	}
	provenance.NoteKeptRead(ctx, readAt)
	// The read name in the key fixes T per entry, so this assertion cannot fail.
	rows, _ := r.v.([]T)
	return slices.Clone(rows), nil
}
