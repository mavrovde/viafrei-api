package store

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// motorwayCount is one motorway's situations now and the delay its worst item
// states, as its summary row has them.
type motorwayCount struct {
	counts roads.SituationCounts
	worst  *int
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
// seen on any road in the last half hour nothing is counted. The map is every
// request's.
func (s *Store) ownCounts(ctx context.Context, families []string, now time.Time) (map[string]motorwayCount, error) {
	if !slices.Contains(families, roads.MotorwayFamily) {
		return nil, nil
	}
	v, _, err := motorwayKeptRead(ctx, s, "motorway_counts", nil, now, s.readOwnCounts,
		func(m map[string]motorwayCount) map[string]motorwayCount { return m })
	return v, err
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
			out[ref] = motorwayCount{counts: c, worst: worst[[2]string{ref, kind}]}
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
