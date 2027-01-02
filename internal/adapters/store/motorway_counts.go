package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// motorwayCount is one motorway's situations now and the delay its worst item
// states, as its summary row has them, and the rows counted (motorwayCounts').
type motorwayCount struct {
	counts roads.SituationCounts
	worst  *int
	rows   []roads.MotorwayCountRow
}

// errResting is why a read is not begun: the last one failed a moment ago.
var errResting = errors.New("store: not read again yet after a failed read")

// ownRead answers a read of the road operator's messages that an answer can do
// without, from the motorways' keeper while it holds it, else read now. The
// read now takes at most half of the time the request has left, so the rest of
// the answer keeps its own. One that fails is logged with its cause, never
// kept, and not begun again by the next request but when it is due
// (kept.resting). The value is every request's.
func ownRead[T any](ctx context.Context, s *Store, read string, inputs []string, now time.Time,
	live func(ctx context.Context, at time.Time) (T, error)) (T, error) {
	v, _, err := motorwayKeptOr(ctx, s, read, inputs, live, func(ctx context.Context) (T, error) {
		key := motorwayKey(ctx, read, inputs)
		if s.motorwayKept.resting(key) {
			var none T
			return none, errResting
		}
		part := ctx
		if end, ok := ctx.Deadline(); ok {
			var cancel context.CancelFunc
			part, cancel = context.WithTimeout(ctx, time.Until(end)/2)
			defer cancel()
		}
		v, err := liveOnce(part, s, read, inputs, func(ctx context.Context) (T, error) { return live(ctx, now) })
		// A caller that left says nothing of the read; of those that waited for
		// one read, the first notes its failure.
		if err != nil && !errors.Is(ctx.Err(), context.Canceled) && s.motorwayKept.failed(key) {
			s.log.WarnContext(ctx, "store: the road operator's messages could not be read, the answer goes without them", "read", read, "of", inputs, "err", err)
		}
		return v, err
	})
	return v, err
}

// autobahnRuled is whether $1 holds the road operator's family, by the source
// rules (ruledFamilies).
var autobahnRuled = `'autobahn' = any((` + ruledFamilies("$1::text[]") + `)::text[])`

// motorwaysCounted are the roads the road operator lists, each counted though
// nothing stands on it, when the source rules give its rows to the key.
var motorwaysCounted = namedOpaque("api_motorways_counted", `
select r.road from autobahn_roads r where `+autobahnRuled, "text[]")

// ownCounts counts every motorway now from the road operator's messages, for
// the time the motorway summary is old or missing: the same counts by the same
// rules, and the delay of the item its summary names worst. One read counts
// the country; it is kept (motorwayKeptRead), so each replica reads it once
// every db.kept_motorway_refresh_at for an audience that asks. With no message
// seen on any road in the last half hour nothing is counted, nor when the read
// fails (ownRead): the answer then goes without counts. The map is every
// request's.
func (s *Store) ownCounts(ctx context.Context, families []string, now time.Time) map[string]motorwayCount {
	if !slices.Contains(families, roads.MotorwayFamily) {
		return nil
	}
	v, _ := ownRead(ctx, s, "motorway_counts", nil, now, s.readOwnCounts) // a failure is logged there
	return v
}

// ownCounted gives the motorways of l their counts and worst delay by ownCounts
// where no summary counted them. They are no part of a kept list: a failed read
// of them is never kept with it.
func (s *Store) ownCounted(ctx context.Context, l motorwayList, families []string, now time.Time, fresh time.Duration) {
	if l.summed || len(l.ms) == 0 || fresh <= 0 {
		return
	}
	own := s.ownCounts(ctx, families, now)
	for i := range l.ms {
		if c, ok := own[l.ms[i].Road]; ok {
			l.ms[i].Counts, l.ms[i].WorstDelayS = &c.counts, c.worst
		}
	}
}

// readOwnCounts reads what ownCounts answers at now.
func (s *Store) readOwnCounts(ctx context.Context, now time.Time) (map[string]motorwayCount, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[string]motorwayCount, error) {
		rows, _ := run(ctx, tx, motorwaysCounted, []string{roads.MotorwayFamily})
		refs, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil || len(refs) == 0 {
			return nil, err
		}
		swept, ticks, err := readingsOf(ctx, tx, motorwayLatest, refs, now)
		if err != nil || len(swept) == 0 {
			return nil, err
		}
		var (
			byRoad = map[string][]roads.MotorwayCountRow{}
			worst  = map[[2]string]*int{}
			road   string
			r      roads.MotorwayCountRow
			delay  *int
		)
		rows, _ = run(ctx, tx, motorwayCountsNow, swept, ticks, now)
		if _, err := pgx.ForEachRow(rows, []any{&road, &r.Kind, &r.N, &r.Jams, &r.Announced, &r.AnnouncedFrom, &delay}, func() error {
			byRoad[road], worst[[2]string{road, r.Kind}] = append(byRoad[road], r), delay
			return nil
		}); err != nil {
			return nil, err
		}
		out := make(map[string]motorwayCount, len(refs))
		for _, ref := range refs {
			c := roads.FrameCountsOf(byRoad[ref])
			// The worst item is a jam, else a closure, else another warning.
			kind := "warning"
			if c.Jams == 0 && c.Closures > 0 {
				kind = "closure"
			}
			out[ref] = motorwayCount{counts: c, worst: worst[[2]string{ref, kind}], rows: byRoad[ref]}
		}
		return out, nil
	})
}

// readingsOf reads the roads of refs with a reading at the instant, and each
// one's newest, by the statement st (motorwayLatest, motorwayFrameTicks).
func readingsOf(ctx context.Context, tx pgx.Tx, st stmt, refs []string, at time.Time) (swept []string, ticks []time.Time, err error) {
	rows, _ := run(ctx, tx, st, refs, at)
	var (
		road string
		t    time.Time
	)
	_, err = pgx.ForEachRow(rows, []any{&road, &t}, func() error {
		swept, ticks = append(swept, road), append(ticks, t)
		return nil
	})
	return swept, ticks, err
}
