package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// MotorwayExit reads what the platform's exit page judges an exit's both
// directions by: the road's register with its junctions' towns and, with
// live, the road operator's live half as the platform's motorway page reads
// it. With the road's summary row at most fresh old: at the row's sweep, the
// closures and works and the warnings (those the
// worker wrote beside the row at that sweep, else read at it). Without one: the
// road's reading of the last half hour (else the newest sweep of any road),
// and at it the lists and the counts, from the motorways' keeper while it holds
// them (motorwayKeptRead).
func (s *Store) MotorwayExit(ctx context.Context, road string, now time.Time, fresh time.Duration, live bool) (roads.ExitRead, error) {
	shapes, err := s.roadShapes(ctx)
	if err != nil {
		return roads.ExitRead{}, err
	}
	lands := s.lands.current(s.nowFn(), s.roads.staleFor)
	summed := true
	out, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (roads.ExitRead, error) {
		var out roads.ExitRead
		reg, err := registerOf(ctx, tx, shapes, lands, road)
		if err != nil || reg == nil {
			return out, err
		}
		out.Register = *reg
		if !live {
			return out, nil
		}
		// The live half under a savepoint of its own: a failed statement
		// rolls back to it, and the page reads the half as unread (its
		// liveOf says error) beside the register already read. A read cut
		// by its deadline is the read's own failure.
		sp, err := tx.Begin(ctx)
		if err != nil {
			return out, err
		}
		if summed, err = readExitSummary(ctx, sp, road, now, fresh, &out); err != nil {
			if ctx.Err() != nil {
				return out, err
			}
			summed = true
			out = roads.ExitRead{Register: out.Register, LiveFailed: err}
			return out, sp.Rollback(ctx)
		}
		return out, sp.Commit(ctx)
	})
	if err != nil || summed {
		return out, err
	}
	own, err := ownRead(ctx, s, "motorway_live", []string{road}, now, func(ctx context.Context, at time.Time) (roads.ExitRead, error) {
		return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (roads.ExitRead, error) { return readExitOwn(ctx, tx, road, at) })
	})
	if err != nil {
		out.LiveFailed = err
		return out, ctx.Err()
	}
	own.Register, own.Listing, own.Warnings = out.Register, slices.Clone(own.Listing), slices.Clone(own.Warnings)
	if own.Live.Tick.IsZero() {
		return own, nil
	}
	// The road's counts are the country's (ownCounts), read once for all roads;
	// without them the warnings listed tell that something stands on the road.
	if c, ok := s.ownCounts(ctx, []string{roads.MotorwayFamily}, now)[road]; ok {
		own.Live.Counts = slices.Clone(c.rows)
	} else if n := len(own.Warnings); n > 0 {
		own.Live.Counts = []roads.MotorwayCountRow{{Kind: "warning", N: n}}
	}
	return own, nil
}

// readExitSummary reads the live half of an exit's page by the road's summary
// row into out, and answers false when there is none at most fresh old.
func readExitSummary(ctx context.Context, tx pgx.Tx, road string, now time.Time, fresh time.Duration, out *roads.ExitRead) (bool, error) {
	var sum roads.ExitSummary
	var held bool
	err := runRow(ctx, tx, motorwayExitSummary, road).Scan(&sum.ReadAt, &sum.Tick, &sum.Closures, &sum.Jams, &sum.Warnings, &sum.Roadworks, &held)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return false, nil
	case err != nil:
		return false, err
	case sum.ReadAt == nil || now.Sub(*sum.ReadAt) > fresh:
		return false, nil
	}
	out.Live.Summary = &sum
	switch {
	case sum.Tick == nil:
		return true, nil
	case held:
		return true, readExitHeld(ctx, tx, road, out)
	}
	return true, readExitLists(ctx, tx, road, *sum.Tick, now, out)
}

// readExitOwn reads the live half of an exit's page from the road operator's
// messages, the register and the counts left out.
func readExitOwn(ctx context.Context, tx pgx.Tx, road string, now time.Time) (out roads.ExitRead, err error) {
	rows, _ := run(ctx, tx, roadStatusTicks, []string{road}, now)
	ticks, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (time.Time, error) {
		var name string
		var t time.Time
		return t, r.Scan(&name, &t)
	})
	if err != nil {
		return out, err
	}
	if len(ticks) == 0 {
		return out, runRow(ctx, tx, autobahnNewestTick, now).Scan(&out.Live.Newest)
	}
	out.Live.Tick = ticks[0]
	err = readExitLists(ctx, tx, road, out.Live.Tick, now, &out)
	return out, err
}

// readExitHeld reads the page's closures and works and its warnings the
// summary worker wrote beside the road's row at its sweep, as the
// platform's page takes them instead of asking again (the summary worker's held rows).
func readExitHeld(ctx context.Context, tx pgx.Tx, road string, out *roads.ExitRead) error {
	rows, _ := run(ctx, tx, motorwayExitHeldListing, road)
	var lerr, werr error
	out.Listing, lerr = pgx.CollectRows(rows, scanRoadStatusLive)
	if len(out.Listing) > 0 {
		out.Live.Listed = out.Listing[0].Total
	}
	rows, _ = run(ctx, tx, motorwayExitHeldWarnings, road)
	out.Warnings, werr = pgx.CollectRows(rows, scanMotorwayEvent)
	return errors.Join(lerr, werr)
}

// readExitLists reads, at the sweep tick, the page's closures and works
// (the road status listing, at most roads.ExitListMax, its window ending
// now) and its warnings (at most roads.ExitListMax).
func readExitLists(ctx context.Context, tx pgx.Tx, road string, tick, now time.Time, out *roads.ExitRead) error {
	r, at := []string{road}, []time.Time{tick}
	rows, _ := run(ctx, tx, roadStatusAutobahn, r, at, []string{"closure", "roadworks"}, []string{roads.MotorwayFamily}, roads.ExitListMax, nil, nil, nil, now, now, true)
	var lerr, werr error
	out.Listing, lerr = pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.RoadStatusLiveRow, error) { return scanRoadStatusListed(r, nil) })
	if len(out.Listing) > 0 {
		out.Live.Listed = out.Listing[0].Total
	}
	rows, _ = run(ctx, tx, motorwayEvents, r, at, []string{"warning"}, roads.ExitListMax, 0, now)
	out.Warnings, werr = pgx.CollectRows(rows, scanMotorwayEvent)
	return errors.Join(lerr, werr)
}
