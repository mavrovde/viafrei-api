package store

import (
	"context"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
)

// mapRailStations are the live map's railway stations, as the platform's
// map reads them (station_index_live, on its tables): every open station of
// the families ($1) of category 1 to transit.MapStationCategoryMax with a
// position and a page slug (its newest), by category, then name, then
// slug.
var mapRailStations = named("api_map_rail_stations", `
select g.slug, s.name, st_y(s.geom::geometry), st_x(s.geom::geometry)
from db_stations s
join lateral (select g.slug from station_slugs g where g.station_no = s.station_no order by g.assigned_at desc, g.slug limit 1) g on true
where s.closed_at is null and s.source_id = any((select $1::text[])::text[])
  and s.category between 1 and `+strconv.Itoa(transit.MapStationCategoryMax)+` and s.geom is not null
order by s.category, s.name, g.slug`, "text[]")

// mapWeatherDistricts are the Kreise with a warning in force at $2 of the
// families ($1), as the platform's live map colours them: the warnings of
// warningsInForceOf grouped by the cell's Kreis key (digits 2 to 6), each
// with its highest level, its events (German, in order) and the families
// of its warnings. By key. The key is grouped under the "C" collation: it
// is five digits, which sort and compare alike under every collation, and
// the sort that groups every warning in force no longer calls the
// database's collation for each comparison (on prod, 6 667 warnings in
// force: 25 to 20 ms, median of 30).
var mapWeatherDistricts = named("api_map_weather_districts", `
select substring(w.warncell_id collate "C" from 2 for 5), max(w.level::int)::int,
       coalesce(array_agg(distinct w.event order by w.event) filter (where w.event is not null), '{}'),
       array_agg(distinct `+warningFamily("w", "$3")+` order by `+warningFamily("w", "$3")+`)
`+warningsInForceOf("$3")+`
group by 1
order by 1`, "text[]", "timestamptz", "jsonb")

// mapWeatherNext is when the districts of mapWeatherDistricts next change
// with the clock alone: the earliest start after $2, or end, of a warning
// they count or will count; null when none starts or ends. A warning not
// begun at $2 next changes at its start (it ends no earlier), one begun at
// its end: the earliest start of those not begun and the earliest end of
// those in force, each read on the open warnings' start index (viafrei-
// database 0393), not every open warning's row (on prod 4 227 rows read for
// the 86 in force).
var mapWeatherNext = named("api_map_weather_next", `
select least(
  (select min(w.valid_from)
   `+warningsOpenOf("$3")+`
     and w.valid_from > (select $2::timestamptz)),
  (select min(w.valid_to)
   `+warningsInForceOf("$3")+`))`, "text[]", "timestamptz", "jsonb")

// MapRailStations returns the live map's railway stations of the families
// (mapRailStations).
func (s *Store) MapRailStations(ctx context.Context, families []string) ([]transit.MapStation, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]transit.MapStation, error) {
		rows, _ := run(ctx, tx, mapRailStations, families)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (transit.MapStation, error) {
			var v transit.MapStation
			return v, r.Scan(&v.Slug, &v.Name, &v.At.Lat, &v.At.Lon)
		})
	})
}

// weatherDistrictsRead is one read of MapWeatherDistricts.
type weatherDistrictsRead struct {
	districts []weather.District
	next      *time.Time
}

// MapWeatherDistricts returns the Kreise with a warning of the families in
// force at now (mapWeatherDistricts), their levels as read, and when they
// next change with the clock alone (mapWeatherNext, UTC; nil for never).
func (s *Store) MapWeatherDistricts(ctx context.Context, families []string, now time.Time) ([]weather.District, *time.Time, error) {
	v, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (weatherDistrictsRead, error) {
		var out weatherDistrictsRead
		rows, _ := run(ctx, tx, mapWeatherDistricts, families, now, s.sourceNames())
		var err error
		if out.districts, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (weather.District, error) {
			var d weather.District
			return d, r.Scan(&d.AGS, &d.Level, &d.Events, &d.Families)
		}); err != nil {
			return out, err
		}
		if err := runRow(ctx, tx, mapWeatherNext, families, now, s.sourceNames()).Scan(&out.next); err != nil {
			return out, err
		}
		if out.next != nil {
			t := out.next.UTC()
			out.next = &t
		}
		return out, nil
	})
	return v.districts, v.next, err
}

// mapTowns are the towns the platform's maps draw as context (its
// MAP_TOWNS_SQL, on the same table): the open Gemeinden of the BKG gazetteer
// ($1 its families) with a label point, of at least $2 people, the $3
// largest (then by name and key), each with its place page slug. The
// population ranks and is not read out. mapTownsIn is the same within the
// box $4..$7 (west, south, east, north): a statement of its own, so each
// keeps one plan.
var mapTowns, mapTownsIn = named("api_map_towns", mapTownsSQL(""), "text[]", "integer", "integer"),
	named("api_map_towns_in", mapTownsSQL(`
  and g.geom && st_makeenvelope($4::float8, $5::float8, $6::float8, $7::float8, 4326)::geography
  and st_x(g.geom::geometry) between $4::float8 and $6::float8 and st_y(g.geom::geometry) between $5::float8 and $7::float8`),
		"text[]", "integer", "integer", "float8", "float8", "float8", "float8")

// mapTownsSQL is the towns' statement, within box when it is set. The $3
// towns are taken first and each one's slug read after, by its key
// (place_slugs' primary key): joined before the limit, every Gemeinde's slug
// was read, a hash of the whole of place_slugs (11 000 rows, a sequential
// scan each read, #338), for the few hundred kept.
func mapTownsSQL(box string) string {
	return `
select t.admin_code, t.name, (select s.slug from place_slugs s where s.ags = t.admin_code), t.lat, t.lon
from (
  select g.admin_code, g.name, g.population, st_y(g.geom::geometry) as lat, st_x(g.geom::geometry) as lon
  from gazetteer_places g
  where ` + keyedGemeinde + ` and g.geom is not null
    and 'bkg_gvisys' = any((select $1::text[])::text[])
    and coalesce(g.population, 0) >= $2::integer` + box + `
  order by g.population desc nulls last, g.name, g.admin_code
  limit $3::integer) t
order by t.population desc nulls last, t.name, t.admin_code`
}

// MapTowns returns the map's town layer of the families as q asks it
// (mapTowns, mapTownsIn).
func (s *Store) MapTowns(ctx context.Context, families []string, q places.MapTownsQuery) ([]places.MapTown, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]places.MapTown, error) {
		var rows pgx.Rows
		if b := q.Box; b != nil {
			rows, _ = run(ctx, tx, mapTownsIn, families, q.MinPopulation, q.Limit, b.West, b.South, b.East, b.North)
		} else {
			rows, _ = run(ctx, tx, mapTowns, families, q.MinPopulation, q.Limit)
		}
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (places.MapTown, error) {
			var v places.MapTown
			return v, r.Scan(&v.AGS, &v.Name, &v.Slug, &v.At.Lat, &v.At.Lon)
		})
	})
}
