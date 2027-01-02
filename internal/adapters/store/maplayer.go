package store

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// frameCache keeps the live map's past frames by roads and instant, and
// reads each one once at a time (a read of a frame in flight is joined).
// freshFor is how long the frame of the hour now is in answers before it is
// read again (db.map_frame_fresh_for): it may still gain a sweep stamped
// before its instant and written after it.
type frameCache struct {
	freshFor time.Duration
	mu       sync.Mutex
	frames   map[string]keptFrame
	flights  map[string]*frameFlight
}

type keptFrame struct {
	at, readAt time.Time
	counts     map[string]roads.SituationCounts
}

// frameFlight is a frame's read in progress; done closes when it ends.
type frameFlight struct {
	done   chan struct{}
	counts map[string]roads.SituationCounts
	err    error
}

// get answers the frame of key at now when it is kept and still answers: a
// frame read once its hour had ended (settled: a past instant's sweeps no
// longer change) always, any other for freshFor after its read.
func (c *frameCache) get(key string, now time.Time) (map[string]roads.SituationCounts, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lookup(key, now)
}

// MapFrameFreshFor is how long the live map's frame of the hour now
// answers before it is read again (db.map_frame_fresh_for).
func (s *Store) MapFrameFreshFor() time.Duration { return s.frames.freshFor }

// lookup is get with c.mu held.
func (c *frameCache) lookup(key string, now time.Time) (map[string]roads.SituationCounts, bool) {
	f, ok := c.frames[key]
	if !ok {
		return nil, false
	}
	settled := f.at.Before(f.readAt.Truncate(time.Hour))
	return f.counts, settled || now.Sub(f.readAt) < c.freshFor
}

// put keeps the frame of key at at, read at now. Every frame of an earlier
// Berlin day, which the slider no longer offers, is dropped.
func (c *frameCache) put(key string, at, now time.Time, counts map[string]roads.SituationCounts) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.keep(key, at, now, counts)
}

// keep is put with c.mu held.
func (c *frameCache) keep(key string, at, now time.Time, counts map[string]roads.SituationCounts) {
	if c.frames == nil {
		c.frames = map[string]keptFrame{}
	}
	hours := roads.FrameHours(now)
	for k, f := range c.frames {
		if len(hours) == 0 || f.at.Before(hours[0].At) {
			delete(c.frames, k)
		}
	}
	c.frames[key] = keptFrame{at: at, readAt: now, counts: counts}
}

// frame answers the frame of key at at: kept, or read by read once at a
// time. A caller that finds a read in flight waits for it, and reads
// itself when that read failed (its error may be its own caller's ended
// context).
func (c *frameCache) frame(ctx context.Context, key string, at time.Time, now func() time.Time,
	read func(context.Context) (map[string]roads.SituationCounts, error)) (map[string]roads.SituationCounts, error) {
	for {
		c.mu.Lock()
		if counts, ok := c.lookup(key, now()); ok {
			c.mu.Unlock()
			return counts, nil
		}
		if f, ok := c.flights[key]; ok {
			c.mu.Unlock()
			select {
			case <-f.done:
				if f.err == nil {
					return f.counts, nil
				}
				// An ended context makes the caller's own read fail at once.
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if c.flights == nil {
			c.flights = map[string]*frameFlight{}
		}
		f := &frameFlight{done: make(chan struct{})}
		c.flights[key] = f
		c.mu.Unlock()
		readAt := now()
		f.counts, f.err = read(ctx)
		c.mu.Lock()
		delete(c.flights, key)
		if f.err == nil {
			c.keep(key, at, readAt, f.counts)
		}
		c.mu.Unlock()
		close(f.done)
		return f.counts, f.err
	}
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
// absent. With none, the counts are this API's own (ownCounts).
func (s *Store) MotorwayCountsNow(ctx context.Context, families []string, now time.Time, fresh time.Duration) (map[string]roads.SituationCounts, error) {
	out, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[string]roads.SituationCounts, error) {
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
	if err != nil || len(out) > 0 {
		return out, err
	}
	own, err := s.ownCounts(ctx, families, now)
	for road, c := range own {
		out[road] = c.counts
	}
	return out, err
}

// MotorwayFrame returns the counts of each road of refs at the past
// instant at, as the platform's live map counts a past frame: each road's
// latest Autobahn GmbH sweep within half an hour before at
// (motorwayFrameTicks), its rows counted as the summary counts them
// (motorwayCountsEvery); a road without a sweep counts nothing (all zero).
// With no sweep of any road the frame is unknown: nil. A frame is read once
// at a time and kept (frameCache): a settled one until the Berlin day ends,
// the one of the hour now is in for db.map_frame_fresh_for.
func (s *Store) MotorwayFrame(ctx context.Context, refs []string, at time.Time) (map[string]roads.SituationCounts, error) {
	return s.motorwayFrame(ctx, refs, at, s.nowFn)
}

// motorwayFrame is MotorwayFrame with the frame cache on the clock now.
func (s *Store) motorwayFrame(ctx context.Context, refs []string, at time.Time, now func() time.Time) (map[string]roads.SituationCounts, error) {
	key := fmt.Sprintf("%d|%s", at.UnixNano(), familiesKey(refs))
	return s.frames.frame(ctx, key, at, now, func(ctx context.Context) (map[string]roads.SituationCounts, error) {
		return s.readFrame(ctx, refs, at)
	})
}

// readFrame reads the frame MotorwayFrame answers.
func (s *Store) readFrame(ctx context.Context, refs []string, at time.Time) (map[string]roads.SituationCounts, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[string]roads.SituationCounts, error) {
		swept, ticks, err := readingsOf(ctx, tx, motorwayFrameTicks, refs, at)
		if err != nil || len(swept) == 0 {
			return nil, err
		}
		byRoad := map[string][]roads.MotorwayCountRow{}
		rows, _ := run(ctx, tx, motorwayCountsEvery, swept, ticks, at)
		var (
			road string
			r    roads.MotorwayCountRow
		)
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
}
