package store

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// RoadStatus reads q's road as the platform's road status by road number
// does: the road operator's sweep and, when it swept the road in the last
// half hour, its closures and works; the plan, message and works sources'
// entries in the window; when each listed source was last checked; and, on
// a motorway, the switched strategies of the current strategy sources.
// A question over the tool's own horizon is answered from the road's kept
// read while the motorway keeper holds one (motorwayKeptRead), as of that
// read: q's every input but its instant and its limit keys it. The read is
// of the most rows (roads.RoadStatusMaxLimit) and each question takes its
// own limit of them (cutRoadStatus), so a road is kept once, not once per
// limit asked. A window of its own is read on its request.
func (s *Store) RoadStatus(ctx context.Context, q roads.RoadStatusQuery) (roads.RoadStatusRead, error) {
	if !q.WindowEnd.Equal(q.Now.Add(roads.RoadStatusHorizonDays * 24 * time.Hour)) {
		return s.roadStatusAt(ctx, q)
	}
	limit, asked := q.Limit, q.Now
	inputs := []string{q.Road, strings.Join(q.Open, ","), strings.Join(q.Strategies, ",")}
	r, at, err := motorwayKeptRead(ctx, s, "road_status", inputs, q.Now, func(ctx context.Context, at time.Time) (roads.RoadStatusRead, error) {
		q.Now, q.WindowEnd, q.Limit = at, at.Add(roads.RoadStatusHorizonDays*24*time.Hour), roads.RoadStatusMaxLimit
		return s.roadStatusAt(ctx, q)
	}, cloneRoadStatus)
	if at.IsZero() {
		at = asked
	}
	return cutRoadStatus(r, limit, at), err
}

// cutRoadStatus is r, read at the most rows as of now, as a read of limit
// rows would answer it: the statements number the rows of each class
// (closed or not) in the answer's order and keep those up to the limit,
// and the last checks are those of the sources of the rows kept.
func cutRoadStatus(r roads.RoadStatusRead, limit int, now time.Time) roads.RoadStatusRead {
	r.Live = cutByClass(r.Live, limit, func(v roads.RoadStatusLiveRow) int {
		return boolClass(v.Kind == "closure" || (v.Blocked != nil && *v.Blocked == "true"))
	})
	r.Planned = cutByClass(r.Planned, limit, func(v roads.RoadStatusPlannedRow) int { return plannedClass(v, now) })
	if r.Checked != nil {
		kept := map[string]bool{}
		for _, v := range r.Planned {
			kept[v.Family] = true
		}
		maps.DeleteFunc(r.Checked, func(f string, _ time.Time) bool { return !kept[f] })
	}
	return r
}

// cutByClass keeps the rows, in their order, up to limit of each class.
func cutByClass[T any](rows []T, limit int, class func(T) int) []T {
	if rows == nil {
		return nil
	}
	n := map[int]int{}
	out := make([]T, 0, len(rows))
	for _, v := range rows {
		c := class(v)
		if n[c]++; n[c] <= limit {
			out = append(out, v)
		}
	}
	return out
}

// Row classes of the road status statements' numbering: they number the
// rows by a boolean, which SQL lets be null.
const (
	classFalse = iota
	classTrue
	classNull
)

func boolClass(b bool) int {
	if b {
		return classTrue
	}
	return classFalse
}

// plannedClass is the class api_road_status_planned numbers v in: in
// force at now (begun, not a plans-only source, in a window of its own
// when it has some) and closing the road, by type or by text.
func plannedClass(v roads.RoadStatusPlannedRow, now time.Time) int {
	if (v.Start != nil && v.Start.After(now)) || v.Family == "roadworks_akd" || (isSet(v.Windowed) && !isSet(v.WindowNow)) {
		return classFalse
	}
	switch {
	case isSet(v.TypeCloses) || isSet(v.ClosesText):
		return classTrue
	case v.TypeCloses == nil || v.ClosesText == nil:
		return classNull
	}
	return classFalse
}

// cloneRoadStatus copies the lists of a kept road status read, which every
// request shares.
func cloneRoadStatus(r roads.RoadStatusRead) roads.RoadStatusRead {
	r.Live, r.Planned, r.Checked = slices.Clone(r.Live), slices.Clone(r.Planned), maps.Clone(r.Checked)
	r.Strategies, r.StrategiesStale = slices.Clone(r.Strategies), slices.Clone(r.StrategiesStale)
	return r
}

// roadStatusAt reads q's road status at q.Now (RoadStatus).
func (s *Store) roadStatusAt(ctx context.Context, q roads.RoadStatusQuery) (roads.RoadStatusRead, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (roads.RoadStatusRead, error) {
		var out roads.RoadStatusRead
		road := []string{q.Road}
		var errs []error
		if slices.Contains(q.Open, "autobahn") {
			rows, _ := run(ctx, tx, roadStatusTicks, road, q.Now)
			ticks, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (time.Time, error) {
				var name string
				var t time.Time
				return t, r.Scan(&name, &t)
			})
			errs = append(errs, err)
			if len(ticks) > 0 {
				out.Tick = ticks[0]
				rows, _ = run(ctx, tx, roadStatusAutobahn, road, ticks, []string{"closure", "roadworks"}, q.Open, q.Limit, nil, nil, nil, q.WindowEnd, q.Now, true)
				out.Live, err = pgx.CollectRows(rows, scanRoadStatusLive)
				errs = append(errs, err)
			}
		}
		live := []string{}
		if !out.Tick.IsZero() {
			live = road
		}
		rows, _ := run(ctx, tx, roadStatusPlanned, road, q.Now, q.WindowEnd, q.Open, q.Limit, nil, nil, nil, live,
			roads.RoadStatusClosesTextFamilies, roads.RoadStatusMessageFamilies, roads.RoadStatusPlanFamilies, roads.RoadStatusProgrammeFamilies)
		var err error
		out.Planned, err = pgx.CollectRows(rows, scanRoadStatusPlanned)
		errs = append(errs, err, readChecked(ctx, tx, &out), readStrategies(ctx, tx, q, &out))
		return out, errors.Join(errs...)
	})
}

// scanStrategyRow is one row of the strategies' and plans' statement.
func scanStrategyRow(r pgx.CollectableRow) (roads.StrategyRow, error) {
	var v roads.StrategyRow
	return v, r.Scan(&v.Family, &v.SourceID, &v.PublicationID, &v.Road, &v.EventType, &v.From, &v.To, &v.Name, &v.Section, &v.Via, &v.Words,
		&v.CauseValues, &v.CommentValues, &v.WindowFrom, &v.WindowTo, &v.NowInForce, &v.OnRoad, &v.Lat, &v.Lon, &v.Facts, &v.Windows)
}

func scanRoadStatusLive(r pgx.CollectableRow) (roads.RoadStatusLiveRow, error) {
	var v roads.RoadStatusLiveRow
	var rank int64
	return v, r.Scan(&v.Family, &v.Road, &v.Kind, &v.ID, &v.Title, &v.Subtitle, &v.Extent, &v.Lat, &v.Lon, &v.Blocked, &v.Start, &v.Description,
		&v.ObservedAt, &v.DistanceM, &v.Segments, &v.Total, &v.Closed, &v.Near, &v.NearClose, &v.Families, &rank)
}

func scanRoadStatusPlanned(r pgx.CollectableRow) (roads.RoadStatusPlannedRow, error) {
	var v roads.RoadStatusPlannedRow
	return v, r.Scan(&v.Family, &v.PublicationID, &v.Road, &v.EventType, &v.Publisher, &v.From, &v.To, &v.DistanceFromM, &v.DistanceToM,
		&v.Start, &v.End, &v.LastSeenAt, &v.DistanceM, &v.ClosesText, &v.TypeCloses, &v.ClosureFrom, &v.ClosureTo, &v.WindowStarts, &v.WindowEnds,
		&v.WindowCount, &v.Windowed, &v.WindowNow, &v.PublishedAt, &v.SiteName, &v.SectionName, &v.Cause, &v.Total, &v.Planned, &v.Current,
		&v.Closed, &v.Programme, &v.Near, &v.NC, &v.Families, &v.CurrentFamilies, &v.AlsoFamilies, &v.PlaceText, &v.DetailText, &v.DetourVia,
		&v.DetourVehicles)
}

// readChecked reads the last good run of every source a listed row is of.
func readChecked(ctx context.Context, tx pgx.Tx, out *roads.RoadStatusRead) error {
	fams := []string{}
	for _, r := range out.Planned {
		if !slices.Contains(fams, r.Family) {
			fams = append(fams, r.Family)
		}
	}
	out.Checked = map[string]time.Time{}
	if len(fams) == 0 {
		return nil
	}
	rows, _ := run(ctx, tx, roadStatusChecked, fams)
	_, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (struct{}, error) {
		var f string
		var at *time.Time
		err := r.Scan(&f, &at)
		if at != nil {
			out.Checked[f] = *at
		}
		return struct{}{}, err
	})
	return err
}

// readStrategies reads the strategy sources' checks and the current ones'
// switched strategies on the road.
func readStrategies(ctx context.Context, tx pgx.Tx, q roads.RoadStatusQuery, out *roads.RoadStatusRead) error {
	if len(q.Strategies) == 0 {
		return nil
	}
	rows, _ := run(ctx, tx, roadStatusChecks, q.Strategies)
	checks, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.SourceCheck, error) {
		var v roads.SourceCheck
		return v, r.Scan(&v.Family, &v.CadenceS, &v.CheckedAt, &v.Paused)
	})
	current, stale := roads.CurrentStrategyFamilies(q.Strategies, checks, q.Now)
	out.StrategiesStale = stale
	if err != nil || len(current) == 0 {
		return err
	}
	rows, _ = run(ctx, tx, roadStatusStrategy, current, []string{q.Road}, q.Now, q.Now.Add(roads.StrategyPlanDays*24*time.Hour),
		roads.StrategyPlanMax, roads.StrategyFamilies)
	out.Strategies, err = pgx.CollectRows(rows, scanStrategyRow)
	return err
}

// MotorwayPlans reads the switched strategies and the plans of families on
// road at now, as the platform's motorway page reads them: the sources'
// checks, then over the current ones the strategies' and plans' statement
// (StrategyPlanMax a road, StrategyPlanDays ahead), the plans placed on the
// road's register when place is set.
func (s *Store) MotorwayPlans(ctx context.Context, road string, families []string, now time.Time, place bool) (roads.MotorwayPlansRead, error) {
	var shapes map[string]roadShape
	if place {
		var err error
		if shapes, err = s.roadShapes(ctx); err != nil {
			return roads.MotorwayPlansRead{}, err
		}
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (roads.MotorwayPlansRead, error) {
		var out roads.MotorwayPlansRead
		if len(families) == 0 {
			return out, nil
		}
		rows, _ := run(ctx, tx, roadStatusChecks, families)
		checks, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.SourceCheck, error) {
			var v roads.SourceCheck
			return v, r.Scan(&v.Family, &v.CadenceS, &v.CheckedAt, &v.Paused)
		})
		if err != nil {
			return out, err
		}
		current, stale := roads.CurrentStrategyFamilies(families, checks, now)
		out.Stale = stale
		if len(current) == 0 {
			return out, nil
		}
		rows, _ = run(ctx, tx, roadStatusStrategy, current, []string{road}, now, now.Add(roads.StrategyPlanDays*24*time.Hour),
			roads.StrategyPlanMax, roads.StrategyFamilies)
		if out.Rows, err = pgx.CollectRows(rows, scanStrategyRow); err != nil || !place {
			return out, err
		}
		out.Register, err = registerOf(ctx, tx, shapes, s.lands.current(s.nowFn(), s.roads.staleFor), road)
		return out, err
	})
}
