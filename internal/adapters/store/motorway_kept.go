package store

import (
	"context"
	"strings"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// WithMotorwayKeeper keeps the reads of one motorway's page off the request
// path (motorwayKeptRead): its situations, the towns along it, its
// crossings and the charging along it, and the rows of the motorway list,
// one read for all roads. An
// exit page asks them all at once, each cold on prod for 0.2 to 0.6 s, and
// about 130 roads are asked, so the site's key waited for its permits past
// the site's deadline; the platform's motorway page answers them from a
// round kept per road and read again at the road operator's sweep. They are
// read again every refreshAt and answered until staleFor (at least
// refreshAt): their own cadence, since every road's reads would not
// fit the keepers' slots every db.kept_refresh_at. They share WithKeeper's
// slots, idle and timeout; a no-op without WithKeeper.
func (s *Store) WithMotorwayKeeper(refreshAt, staleFor time.Duration) *Store {
	if s.nowKept == nil || refreshAt <= 0 {
		return s
	}
	set := s.nowKept.set
	set.refreshAt, set.staleFor = refreshAt, max(staleFor, refreshAt)
	s.motorwayKept = newKept[keptValue[any]]("motorway_page", set, s.nowFn, s.log)
	return s
}

// motorwayKeptRead answers one read of a motorway's page from its kept read
// while it holds one (WithMotorwayKeeper). The read is named by read and
// keyed by the request's audience and its inputs (the road and every other
// argument the read takes, each in a fixed form): the read reads nothing
// else of the request. The kept read runs at its own instant (live is
// called with the keeper's clock); that instant is answered and noted on
// ctx (provenance.NoteKeptRead), so the answer is as of its read. Without
// a kept answer the read is registered for the keeper (the road is kept
// from its first question on) and live runs now, at at, as before, and the
// instant answered is zero. clone copies what the caller may change of a
// kept value, which every request shares.
func motorwayKeptRead[T any](ctx context.Context, s *Store, read string, inputs []string, at time.Time,
	live func(ctx context.Context, at time.Time) (T, error), clone func(T) T) (T, time.Time, error) {
	if s.motorwayKept == nil {
		v, err := live(ctx, at)
		return v, time.Time{}, err
	}
	v, readAt, err := motorwayKeptOr(ctx, s, read, inputs, live, func(ctx context.Context) (T, error) {
		return liveOnce(ctx, s, "motorway_page", append([]string{read}, inputs...), func(ctx context.Context) (T, error) { return live(ctx, at) })
	})
	if err != nil {
		return v, time.Time{}, err
	}
	return clone(v), readAt, nil
}

// motorwayKey is the motorways' keeper's key of a read for the audience of ctx.
func motorwayKey(ctx context.Context, read string, inputs []string) string {
	return strings.Join(append([]string{string(access.AudienceOf(ctx)), read}, inputs...), "|")
}

// motorwayKeptOr is motorwayKeptRead with the read of a request that finds
// nothing kept its own (now), which need not be the kept one (live): a kept
// read may hold more than a request asks. The value is every request's.
func motorwayKeptOr[T any](ctx context.Context, s *Store, read string, inputs []string,
	live func(ctx context.Context, at time.Time) (T, error), now func(context.Context) (T, error)) (T, time.Time, error) {
	if s.motorwayKept == nil {
		v, err := now(ctx)
		return v, time.Time{}, err
	}
	aud, key := access.AudienceOf(ctx), motorwayKey(ctx, read, inputs)
	r, readAt, ok := s.motorwayKept.lookup(key, func(ctx context.Context) (keptValue[any], error) {
		ctx = access.WithAudience(ctx, aud)
		now := s.motorwayKept.now() // the keeper's clock
		v, err := live(ctx, now)
		return keptValue[any]{at: now, v: v}, err
	}, false)
	if !ok {
		v, err := now(ctx)
		return v, time.Time{}, err
	}
	provenance.NoteKeptRead(ctx, readAt)
	// The read name in the key fixes T per entry, so this assertion cannot fail.
	v, _ := r.v.(T)
	return v, readAt, nil
}
