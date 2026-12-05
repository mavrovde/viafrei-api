package store

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// frameCache keeps the live map's settled past frames by roads and instant:
// a past instant's ticks no longer change, so a frame is read once.
type frameCache struct {
	mu     sync.Mutex
	frames map[string]keptFrame
}

type keptFrame struct {
	at     time.Time
	counts map[string]roads.SituationCounts
}

// get answers the frame of key when it is kept.
func (c *frameCache) get(key string) (map[string]roads.SituationCounts, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f, ok := c.frames[key]
	return f.counts, ok
}

// put keeps the frame of key at at, read at now, once it has settled: the
// frame of the hour now is in may still gain a sweep stamped before its
// instant and written after it, so it is kept only once the next hour has
// begun. Every frame of an earlier Berlin day, which the slider no longer
// offers, is dropped.
func (c *frameCache) put(key string, at, now time.Time, counts map[string]roads.SituationCounts) {
	if !at.Before(now.Truncate(time.Hour)) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.frames == nil {
		c.frames = map[string]keptFrame{}
	}
	hours := roads.FrameHours(now)
	for k, f := range c.frames {
		if len(hours) == 0 || f.at.Before(hours[0].At) {
			delete(c.frames, k)
		}
	}
	c.frames[key] = keptFrame{at: at, counts: counts}
}

// MotorwayLines answers every motorway's line on the live map
// (roads.MapLinesOf over the location code list's points), from the
// snapshot renewed with the road shapes when it is on.
func (s *Store) MotorwayLines(ctx context.Context) ([]roads.MapLine, error) {
	if s.roads.ttl <= 0 {
		return s.readMapLines(ctx)
	}
	return s.mapLines.get(ctx, s.nowFn, s.readMapLines)
}

// readMapLines reads the live map's lines, whatever a key may read: the
// answer applies the location code list's family rule.
func (s *Store) readMapLines(ctx context.Context) ([]roads.MapLine, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]roads.MapLine, error) {
		points, err := roadPointsIn(ctx, tx)
		if err != nil {
			return nil, err
		}
		return roads.MapLinesOf(points), nil
	})
}

// MotorwayCountsNow returns the counts of each motorway the motorway
// summary counts at now (motorwaySummary), while it is at most fresh old
// and its sources are families of families; a road without a row is
// absent.
func (s *Store) MotorwayCountsNow(ctx context.Context, families []string, now time.Time, fresh time.Duration) (map[string]roads.SituationCounts, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[string]roads.SituationCounts, error) {
		out := map[string]roads.SituationCounts{}
		rows, _ := run(ctx, tx, motorwaySummary, families, now, int(fresh/time.Second))
		var (
			road  string
			c     roads.SituationCounts
			worst *int
		)
		_, err := pgx.ForEachRow(rows, []any{&road, &c.Closures, &c.Jams, &c.Warnings, &c.Roadworks, &worst}, func() error {
			out[road] = c
			return nil
		})
		return out, err
	})
}

// MotorwayFrame returns the counts of each road of refs at the past
// instant at, as the platform's live map counts a past frame: each road's
// latest Autobahn GmbH sweep within half an hour before at
// (motorwayLatest), its rows counted as the summary counts them
// (motorwayCountsEvery); a road without a sweep counts nothing (all zero).
// With no sweep of any road the frame is unknown: nil. A settled frame is
// kept (frameCache.put), and answered from then on.
func (s *Store) MotorwayFrame(ctx context.Context, refs []string, at time.Time) (map[string]roads.SituationCounts, error) {
	key := fmt.Sprintf("%d|%s", at.UnixNano(), familiesKey(refs))
	if c, ok := s.frames.get(key); ok {
		return c, nil
	}
	now := s.nowFn()
	out, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[string]roads.SituationCounts, error) {
		rows, _ := run(ctx, tx, motorwayLatest, refs, at)
		var (
			swept []string
			ticks []time.Time
			road  string
			t     time.Time
		)
		if _, err := pgx.ForEachRow(rows, []any{&road, &t}, func() error {
			swept, ticks = append(swept, road), append(ticks, t)
			return nil
		}); err != nil || len(swept) == 0 {
			return nil, err
		}
		byRoad := map[string][]roads.MotorwayCountRow{}
		rows, _ = run(ctx, tx, motorwayCountsEvery, swept, ticks, at)
		var r roads.MotorwayCountRow
		if _, err := pgx.ForEachRow(rows, []any{&road, &r.Kind, &r.N, &r.Jams, &r.Announced, &r.AnnouncedFrom}, func() error {
			byRoad[road] = append(byRoad[road], r)
			return nil
		}); err != nil {
			return nil, err
		}
		out := make(map[string]roads.SituationCounts, len(refs))
		for _, ref := range refs {
			out[ref] = roads.FrameCountsOf(byRoad[ref])
		}
		return out, nil
	})
	if err != nil {
		return nil, err
	}
	s.frames.put(key, at, now, out)
	return out, nil
}
