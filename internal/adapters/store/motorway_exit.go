package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// MotorwayExit reads what the platform's exit page judges an exit's both
// directions by: the road's register with its junctions' towns and, with
// live, the road operator's live half as the platform's motorway page reads
// it. With the road's summary row: at the row's sweep, while the row is at
// most fresh old, the closures and works and the warnings. Without one: the
// road's sweep of the last half hour (else the newest sweep of any road),
// and at it the lists and the counts.
func (s *Store) MotorwayExit(ctx context.Context, road string, now time.Time, fresh time.Duration, live bool) (roads.ExitRead, error) {
	shapes, err := s.roadShapes(ctx)
	if err != nil {
		return roads.ExitRead{}, err
	}
	lands := s.lands.current(s.nowFn(), s.roads.staleFor)
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (roads.ExitRead, error) {
		var out roads.ExitRead
		reg, err := registerOf(ctx, tx, shapes, lands, road)
		if err != nil || reg == nil {
			return out, err
		}
		out.Register = *reg
		if !live {
			return out, nil
		}
		return out, readExitLive(ctx, tx, road, now, fresh, &out)
	})
}

// readExitLive reads the live half of an exit's page into out.
func readExitLive(ctx context.Context, tx pgx.Tx, road string, now time.Time, fresh time.Duration, out *roads.ExitRead) error {
	var sum roads.ExitSummary
	err := runRow(ctx, tx, motorwayExitSummary, road).Scan(&sum.ReadAt, &sum.Tick, &sum.Closures, &sum.Jams, &sum.Warnings, &sum.Roadworks)
	switch {
	case err == nil:
		out.Live.Summary = &sum
		if sum.Tick == nil || sum.ReadAt == nil || now.Sub(*sum.ReadAt) > fresh {
			return nil
		}
		return readExitLists(ctx, tx, road, *sum.Tick, now, out)
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	rows, _ := run(ctx, tx, roadStatusTicks, []string{road}, now)
	ticks, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (time.Time, error) {
		var name string
		var t time.Time
		return t, r.Scan(&name, &t)
	})
	if err != nil {
		return err
	}
	if len(ticks) == 0 {
		return runRow(ctx, tx, autobahnNewestTick, now).Scan(&out.Live.Newest)
	}
	out.Live.Tick = ticks[0]
	rows, _ = run(ctx, tx, motorwayCounts, []string{road}, ticks, now)
	out.Live.Counts, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.MotorwayCountRow, error) {
		var v roads.MotorwayCountRow
		var name string
		return v, r.Scan(&name, &v.Kind, &v.N, &v.Jams, &v.Announced, &v.AnnouncedFrom)
	})
	return errors.Join(err, readExitLists(ctx, tx, road, out.Live.Tick, now, out))
}

// readExitLists reads, at the sweep tick, the page's closures and works
// (the road status listing, at most roads.ExitListMax, its window ending
// now) and its warnings (at most roads.ExitListMax).
func readExitLists(ctx context.Context, tx pgx.Tx, road string, tick, now time.Time, out *roads.ExitRead) error {
	r, at := []string{road}, []time.Time{tick}
	rows, _ := run(ctx, tx, roadStatusAutobahn, r, at, []string{"closure", "roadworks"}, []string{roads.MotorwayFamily}, roads.ExitListMax, nil, nil, nil, now, now, true)
	var lerr, werr error
	out.Listing, lerr = pgx.CollectRows(rows, scanRoadStatusLive)
	if len(out.Listing) > 0 {
		out.Live.Listed = out.Listing[0].Total
	}
	rows, _ = run(ctx, tx, motorwayEvents, r, at, []string{"warning"}, roads.ExitListMax, 0, now)
	out.Warnings, werr = pgx.CollectRows(rows, scanMotorwayEvent)
	return errors.Join(lerr, werr)
}
