package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/national"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// keptValue is a kept answer and the instant its rows were read at.
type keptValue[T any] struct {
	at time.Time
	v  T
}

func (r keptValue[T]) readAt() time.Time { return r.at }

// affectedKeptLimit is the length of the kept affected-stations read: the
// largest limit the operation takes. A smaller limit answers its first
// stations, since the board's order is total (AffectedStations) and each
// station is named on its own.
const affectedKeptLimit = 50

// WithKeeper keeps the site's slow reads off the request path (#365): the
// Land questions (keptLandQueries), the national picture by domain, the
// affected stations and the exit catalogue's rows (#357). Each key asked is read again every refreshAt, under
// timeout, and answered until staleFor; one not asked in idle is dropped
// (db.kept_*). A no-op with refreshAt 0.
func (s *Store) WithKeeper(refreshAt, staleFor, idle, timeout time.Duration) *Store {
	if refreshAt <= 0 {
		return s
	}
	set := keptSettings{refreshAt: refreshAt, staleFor: max(staleFor, refreshAt), idle: idle, timeout: timeout}
	s.landKept = &landKeeper{
		kept:     newKept[landRead]("land_road_conditions", set, s.nowFn, s.log),
		idle:     idle,
		variants: map[string]map[string]roads.AreaQuery{},
		families: map[string]time.Time{},
	}
	s.nationalKept = newKept[keptValue[[]national.Row]]("national", set, s.nowFn, s.log)
	s.affectedKept = newKept[keptValue[transit.AffectedBoard]]("affected_stations", set, s.nowFn, s.log)
	s.exitsKept = newKept[keptValue[[]catalogue.ExitRow]]("catalogue_exits", set, s.nowFn, s.log)
	return s
}

// Keep runs every keeper's steps every tick until ctx ends; a no-op without
// WithKeeper.
func (s *Store) Keep(ctx context.Context, tick time.Duration) {
	if s.landKept == nil {
		return
	}
	var wg sync.WaitGroup
	wg.Go(func() { s.landKept.kept.keep(ctx, tick) })
	wg.Go(func() { s.nationalKept.keep(ctx, tick) })
	wg.Go(func() { s.affectedKept.keep(ctx, tick) })
	wg.Go(func() { s.exitsKept.keep(ctx, tick) })
	wg.Wait()
}

// WarmKept reads every key registered with a keeper that holds no answer,
// one at a time, under the keeper's timeout each: the start lap, after the
// site's questions have registered their keys. It answers the keys, by read,
// it could not read before ctx ended. A no-op without WithKeeper.
func (s *Store) WarmKept(ctx context.Context) []string {
	if s.landKept == nil {
		return nil
	}
	var cold []string
	for _, w := range []struct {
		name string
		warm func(context.Context) []string
	}{
		{s.landKept.kept.name, s.landKept.kept.warm},
		{s.nationalKept.name, s.nationalKept.warm},
		{s.affectedKept.name, s.affectedKept.warm},
		{s.exitsKept.name, s.exitsKept.warm},
	} {
		for _, key := range w.warm(ctx) {
			cold = append(cold, w.name+":"+key)
		}
	}
	return cold
}

// familiesKey is a family list's key: sorted, so the order a caller lists
// them in never splits a kept read. Every kept key also holds the audience
// of the request that asked (access.AudienceOf), and its read runs for that
// audience: the licence envelope's row rule gives an own key rows a public
// one may not read, so an own key's kept read never answers a public one.
func familiesKey(families []string) string {
	f := slices.Clone(families)
	slices.Sort(f)
	return strings.Join(f, ",")
}

// keptNational answers one domain's rows from its kept read when it holds
// one; otherwise it registers the read for the keeper and answers false, and
// the caller reads live.
func (s *Store) keptNational(ctx context.Context, domain string, families []string, fuelWindow time.Duration,
	read func(ctx context.Context, now time.Time) ([]national.Row, error)) (national.Read, bool) {
	if s.nationalKept == nil {
		return national.Read{}, false
	}
	aud := access.AudienceOf(ctx)
	key := fmt.Sprintf("%s|%s|%d|%s", aud, domain, int(fuelWindow.Seconds()), familiesKey(families))
	r, at, ok := s.nationalKept.lookup(key, func(ctx context.Context) (keptValue[[]national.Row], error) {
		ctx = access.WithAudience(ctx, aud)
		now := s.nowFn()
		rows, err := read(ctx, now)
		return keptValue[[]national.Row]{at: now, v: rows}, err
	}, false)
	if !ok {
		return national.Read{}, false
	}
	return national.Read{Rows: slices.Clone(r.v), ReadAt: at}, true
}

// keptAffected answers the first limit affected stations of the state (every
// station when empty) from the kept read of the families when it holds one;
// otherwise it registers the read for the keeper and answers false, and the
// caller reads live.
func (s *Store) keptAffected(ctx context.Context, families []string, limit int, state string,
	read func(ctx context.Context, now time.Time, limit int) (transit.AffectedBoard, error)) (transit.AffectedBoard, bool) {
	if s.affectedKept == nil || limit > affectedKeptLimit {
		return transit.AffectedBoard{}, false
	}
	aud := access.AudienceOf(ctx)
	r, at, ok := s.affectedKept.lookup(string(aud)+"|"+familiesKey(families), func(ctx context.Context) (keptValue[transit.AffectedBoard], error) {
		ctx = access.WithAudience(ctx, aud)
		now := s.nowFn()
		b, err := read(ctx, now, affectedKeptLimit)
		return keptValue[transit.AffectedBoard]{at: now, v: b}, err
	}, false)
	if !ok {
		return transit.AffectedBoard{}, false
	}
	return transit.AffectedBoard{Stations: affectedCut(r.v.Stations, state, limit), Realtime: slices.Clone(r.v.Realtime), ReadAt: at}, true
}

// keptExits answers the exit catalogue's rows of the families from the kept
// read when it holds one read on now's Berlin day: an exit is listed by the
// day (a begun situation seen today or yesterday, catalogue.ExitsChangeAt),
// so a read of an earlier day is never answered after midnight. Otherwise it
// registers the read for the keeper and answers false, and the caller reads
// live.
func (s *Store) keptExits(ctx context.Context, families []string, now time.Time,
	read func(ctx context.Context, now time.Time) ([]catalogue.ExitRow, error)) ([]catalogue.ExitRow, time.Time, bool) {
	if s.exitsKept == nil {
		return nil, time.Time{}, false
	}
	aud := access.AudienceOf(ctx)
	r, at, ok := s.exitsKept.lookup(string(aud)+"|"+familiesKey(families), func(ctx context.Context) (keptValue[[]catalogue.ExitRow], error) {
		ctx = access.WithAudience(ctx, aud)
		now := s.nowFn()
		rows, err := read(ctx, now)
		return keptValue[[]catalogue.ExitRow]{at: now, v: rows}, err
	}, false)
	if !ok || !catalogue.ExitsChangeAt(at).After(now) {
		return nil, time.Time{}, false
	}
	return r.v, at, true
}
