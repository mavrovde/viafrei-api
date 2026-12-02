package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// motorwayTimeline reads the road's ($1) hours of the road operator's
// hourly jam ledger from $2 to $3, earliest first, as the platform's
// motorway page reads its day (one row per hour the road was swept, with
// the jams listed in it by headline and second line).
var motorwayTimeline = named("api_motorway_timeline", `
select h.hour_start, h.jam_titles, h.jam_subtitles
from autobahn_jam_hours h
where h.road = (select $1::text)
  and h.hour_start >= (select $2::timestamptz) and h.hour_start <= (select $3::timestamptz)
order by h.hour_start`, "text", "timestamptz", "timestamptz")

// Timeline reads the road's hours of the hourly jam ledger from from to
// until, earliest first.
func (s *Store) Timeline(ctx context.Context, road string, from, until time.Time) ([]roads.TimelineRow, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]roads.TimelineRow, error) {
		rows, _ := run(ctx, tx, motorwayTimeline, road, from, until)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.TimelineRow, error) {
			var x roads.TimelineRow
			err := r.Scan(&x.Start, &x.Titles, &x.Subtitles)
			x.Start = x.Start.UTC()
			return x, err
		})
	})
}

// motorwayWarnings reads the warnings of the families $1 in force at $2,
// or starting by $4, whose area holds one of the points of the road $3 (the
// location code list's points of the road, as the platform's motorway page
// draws its line), worst first, then the earliest start, then id, at most
// $5, the issuer's English joined to those kept alone; each with the
// points it holds, by location code. A withdrawn, closed
// or deleted warning, and one stored with no area, is none. The box test is
// on the area's geometry, the expression of the open rows' area index.
//
//nolint:misspell // materialized is the SQL keyword
var motorwayWarnings = named("api_motorway_warnings", `
with p as materialized (
  select t.lcd, t.geom::geometry(Point,4326) g
  from tmc_locations t
  where t.cid = 58 and t.tabcd = 1 and t.road_number = (select $3::text) and t.geom is not null
), hit as materialized (
  select w.id, array_agg(st_y(p.g) order by p.lcd) lats, array_agg(st_x(p.g) order by p.lcd) lons
  from p
  join weather_warnings w on w.area::geometry && p.g and st_intersects(w.area::geometry, p.g)
  where w.closed_at is null and w.deleted_at is null and w.valid_from is not null
    and w.closed_reason is distinct from 'withdrawn'
    and w.source_feed = any((select $1::text[])::text[])
    and (w.valid_to is null or w.valid_to > (select $2::timestamptz))
    and w.valid_from <= (select $4::timestamptz)
  group by w.id
), top as materialized (
  select h.id, h.lats, h.lons
  from hit h
  join weather_warnings w on w.id = h.id
  order by w.level::int desc, w.valid_from, 'dwd:' || w.id
  limit (select $5::bigint)
)
`+warningColumns+`, h.lats, h.lons
from top h
join weather_warnings w on w.id = h.id
`+warningEnglish+`order by warning_level desc, w.valid_from, warning_id`, "text[]", "timestamptz", "text", "timestamptz", "bigint")

// MotorwayWarnings reads, in one snapshot, the warnings of families on the
// road in force at now or starting by until, worst first, at most limit,
// each with the road's points its area holds, and the road's junctions.
func (s *Store) MotorwayWarnings(ctx context.Context, road string, families []string, now, until time.Time, limit int) (roads.RoadWarnings, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (roads.RoadWarnings, error) {
		var out roads.RoadWarnings
		rows, _ := run(ctx, tx, motorwayWarnings, families, now, road, until, limit)
		var err error
		out.Warnings, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.RoadWarning, error) {
			var lats, lons []float64
			w, err := scanWarning(&tail{CollectableRow: r, extra: []any{&lats, &lons}})
			x := roads.RoadWarning{Warning: w, Points: make([]geo.Point, len(lats))}
			for i := range lats {
				x.Points[i] = geo.Point{Lat: lats[i], Lon: lons[i]}
			}
			return x, err
		})
		if err != nil || len(out.Warnings) == 0 {
			return out, err
		}
		rows, _ = run(ctx, tx, motorwayExitsWarm, road)
		out.Exits, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.Junction, error) {
			var j roads.Junction
			err := r.Scan(&j.ID, &j.Name, &j.Kind, &j.Number, &j.State, &j.Lat, &j.Lon)
			return j, err
		})
		return out, err
	})
}

// tail scans a row whose leading columns another scanner reads, with the
// trailing ones into extra.
type tail struct {
	pgx.CollectableRow
	extra []any
}

// Scan reads the row into dest followed by extra.
func (t *tail) Scan(dest ...any) error {
	return t.CollectableRow.Scan(append(dest, t.extra...)...)
}
