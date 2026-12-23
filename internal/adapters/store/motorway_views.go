package store

import (
	"context"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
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
// until, earliest first. A jam the ledger lists with no second line (a
// NULL element of jam_subtitles) has the empty one, as the platform's
// motorway page reads it and as the Land's day does: scanned into a
// string, the NULL failed the whole read and answered 503.
func (s *Store) Timeline(ctx context.Context, road string, from, until time.Time) ([]roads.TimelineRow, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]roads.TimelineRow, error) {
		rows, _ := run(ctx, tx, motorwayTimeline, road, from, until)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.TimelineRow, error) {
			var x roads.TimelineRow
			var subtitles []*string
			err := r.Scan(&x.Start, &x.Titles, &subtitles)
			x.Start = x.Start.UTC()
			x.Subtitles = make([]string, len(subtitles))
			for i, sub := range subtitles {
				if sub != nil {
					x.Subtitles[i] = *sub
				}
			}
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
  join domains.weather_warnings w on w.geom && p.g and st_intersects(w.geom, p.g)
  where w.closed_at is null and w.valid_from is not null
    and w.closed_reason is distinct from 'withdrawn'
    and `+warningOfFamilies("w", "$1", "$6")+`
    and (w.valid_to is null or w.valid_to > (select $2::timestamptz))
    and w.valid_from <= (select $4::timestamptz)
  group by w.id
), top as materialized (
  select h.id, h.lats, h.lons
  from hit h
  join domains.weather_warnings w on w.id = h.id
  order by w.level::int desc, w.valid_from, 'dwd:' || w.id
  limit (select $5::bigint)
)
`+warningColumns("$6")+`, h.lats, h.lons
from top h
join domains.weather_warnings w on w.id = h.id
`+warningEnglish("$6")+`order by warning_level desc, w.valid_from, warning_id`, "text[]", "timestamptz", "text", "timestamptz", "bigint", "jsonb")

// MotorwayWarnings reads, in one snapshot, the warnings of families on the
// road in force at now or starting by until, worst first, at most limit,
// each with the road's points its area holds, and the road's junctions.
func (s *Store) MotorwayWarnings(ctx context.Context, road string, families []string, now, until time.Time, limit int) (roads.RoadWarnings, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (roads.RoadWarnings, error) {
		var out roads.RoadWarnings
		rows, _ := run(ctx, tx, motorwayWarnings, families, now, road, until, limit, s.sourceNames())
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

// motorwayRoadWeather reads the open, active road-weather stations of the
// families $1 within $3 metres of a point of the road $2 (the location
// code list's points of the road), the $4 lowest station ids, each at its
// distance to the nearest point, with their forecast hours valid from $5
// to $6, by station, then hour; no hour while the forecast's family is not
// among the families, and none while the forecast's last check at $7 is
// older than three of its cadences (ten minutes when it has none), unless
// it is paused. As the platform's motorway page reads its road weather: a
// station with no hour in the window is not listed, and the next station
// id does not take its place.
//
//nolint:misspell // materialized is the SQL keyword
var motorwayRoadWeather = named("api_motorway_road_weather", `
with p as materialized (
  select t.geom g
  from tmc_locations t
  where t.cid = 58 and t.tabcd = 1 and t.road_number = (select $2::text)
), near as materialized (
  select s.station_id, s.name, s.segment_type::int segment_type, s.position_source, s.source_feed,
         st_y(s.geom::geometry) lat, st_x(s.geom::geometry) lon, min(st_distance(s.geom, p.g)) distance_m
  from p
  join road_weather_stations s on st_dwithin(s.geom, p.g, (select $3::float8))
  where s.closed_at is null and not s.inactive
    and s.source_feed = any((select $1::text[])::text[])
    and exists (select 1 from feed_checks k
                where k.feed_key = (select $8::text)
                  and (k.checked_at > (select $7::timestamptz) - make_interval(secs => 3 * coalesce(k.cadence_s, 600))
                       or (k.paused and k.checked_at is not null)))
  group by s.station_id, s.name, s.segment_type, s.position_source, s.source_feed, s.geom
  order by s.station_id
  limit (select $4::int)
)
select n.station_id, n.name, n.segment_type, n.position_source, n.source_feed, n.lat, n.lon, round(n.distance_m)::int,
       f.valid_at, f.run_at, f.rc::int, f.ts::numeric::float8, f.tl::numeric::float8, f.rrl1c::numeric::float8, f.rrs1c::numeric::float8
from near n
join road_weather_forecast f on f.station_id = n.station_id
where (select $8::text) = any((select $1::text[])::text[])
  and f.valid_at >= (select $5::timestamptz) and f.valid_at <= (select $6::timestamptz)
order by n.station_id, f.valid_at`, "text[]", "text", "float8", "int", "timestamptz", "timestamptz", "timestamptz", "text")

// roadForecastChecked is whether the road-weather forecast is offered at
// $2: its family among the families $1, its source checked within three
// of its cadences (or paused after a check), the test api_motorway_road_weather
// makes for every station, and the newest run of the stations that
// statement takes along the road $3 ($4 metres, the $5 lowest ids) not
// older than $6 (weather.motorway_run_unavailable before $2), the age past
// which the card lists none; a road with no such station, or none with an
// hour, is offered. Read when that statement lists none, so a road with no
// station answering is told from a forecast not offered, also when the
// stations' newest run holds no hour of the card's window.
//
//nolint:misspell // materialized is the SQL keyword
var roadForecastChecked = named("api_road_forecast_checked", `
with p as materialized (
  select t.geom g
  from tmc_locations t
  where t.cid = 58 and t.tabcd = 1 and t.road_number = (select $3::text)
), near as materialized (
  select distinct s.station_id
  from p
  join road_weather_stations s on st_dwithin(s.geom, p.g, (select $4::float8))
  where s.closed_at is null and not s.inactive
    and s.source_feed = any((select $1::text[])::text[])
  order by s.station_id
  limit (select $5::int)
)
select (select $7::text) = any((select $1::text[])::text[])
   and exists (select 1 from feed_checks k
               where k.feed_key = (select $7::text)
                 and (k.checked_at > (select $2::timestamptz) - make_interval(secs => 3 * coalesce(k.cadence_s, 600))
                      or (k.paused and k.checked_at is not null)))
   and coalesce((select max(f.run_at) from near n join road_weather_forecast f on f.station_id = n.station_id) >= (select $6::timestamptz), true) checked`,
	"text[]", "timestamptz", "text", "float8", "int", "timestamptz", "text")

// MotorwayRoadWeather reads at now, in one snapshot, the road-weather
// stations of families along the road with their hours from from to until,
// by station id, and, when one is read, the road's junctions; with none,
// whether the forecast is offered, its newest run along the road not older
// than oldest.
func (s *Store) MotorwayRoadWeather(ctx context.Context, road string, families []string, now, from, until, oldest time.Time) (roads.RoadWeatherRead, error) {
	forecast := answers.First(answers.ReadRoadForecast)
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (roads.RoadWeatherRead, error) {
		out := roads.RoadWeatherRead{Stations: []weather.RoadStation{}}
		rows, _ := run(ctx, tx, motorwayRoadWeather, families, road, float64(roads.RoadWeatherRadiusM), roads.RoadWeatherStations, from, until, now, forecast)
		type row struct {
			st weather.RoadStation
			h  weather.RoadHour
		}
		read, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
			var x row
			err := r.Scan(&x.st.ID, &x.st.Name, &x.st.Segment, &x.st.PositionSource, &x.st.Family, &x.st.Location.Lat, &x.st.Location.Lon,
				&x.st.DistanceM, &x.h.ValidAt, &x.h.RunAt, &x.h.Class, &x.h.SurfaceTempC, &x.h.AirTempC, &x.h.RainMm, &x.h.SnowMm)
			x.h.ValidAt, x.h.RunAt = x.h.ValidAt.UTC(), x.h.RunAt.UTC()
			return x, err
		})
		if err != nil {
			return out, err
		}
		for _, x := range read {
			if n := len(out.Stations); n == 0 || out.Stations[n-1].ID != x.st.ID {
				x.st.ForecastFamily = forecast
				out.Stations = append(out.Stations, x.st)
			}
			last := &out.Stations[len(out.Stations)-1]
			last.Hours = append(last.Hours, x.h)
		}
		if len(out.Stations) == 0 {
			return out, runRow(ctx, tx, roadForecastChecked, families, now, road, float64(roads.RoadWeatherRadiusM), roads.RoadWeatherStations, oldest, forecast).Scan(&out.Checked)
		}
		out.Checked = true
		rows, _ = run(ctx, tx, motorwayExitsWarm, road)
		out.Exits, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.Junction, error) {
			var j roads.Junction
			err := r.Scan(&j.ID, &j.Name, &j.Kind, &j.Number, &j.State, &j.Lat, &j.Lon)
			return j, err
		})
		return out, err
	})
}
