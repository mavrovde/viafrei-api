package store

import (
	"context"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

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
// of its warnings. By key.
var mapWeatherDistricts = named("api_map_weather_districts", `
select substring(w.warncell_id from 2 for 5), max(w.level::int)::int,
       coalesce(array_agg(distinct w.event order by w.event) filter (where w.event is not null), '{}'),
       array_agg(distinct w.source_feed order by w.source_feed)
`+warningsInForceOf+`
group by 1
order by 1`, "text[]", "timestamptz")

// mapWeatherNext is when the districts of mapWeatherDistricts next change
// with the clock alone: the earliest start after $2, or end, of a warning
// they count or will count; null when none starts or ends.
var mapWeatherNext = named("api_map_weather_next", `
select min(least(case when w.valid_from > (select $2::timestamptz) then w.valid_from end, w.valid_to))
`+warningsOpenOf, "text[]", "timestamptz")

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
		rows, _ := run(ctx, tx, mapWeatherDistricts, families, now)
		var err error
		if out.districts, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (weather.District, error) {
			var d weather.District
			return d, r.Scan(&d.AGS, &d.Level, &d.Events, &d.Families)
		}); err != nil {
			return out, err
		}
		if err := runRow(ctx, tx, mapWeatherNext, families, now).Scan(&out.next); err != nil {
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
