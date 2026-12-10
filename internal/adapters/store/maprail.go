package store

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// mapDelayStations are the stations the live map's rail delay layer may
// draw, each with its IFOPT (the stations of api_map_rail_stations, in its
// order, as the platform's live map reads them from the station index:
// LIVE_MAP_STATIONS_SQL); the IFOPT null when the register holds none.
var mapDelayStations = named("api_map_rail_delay_stations", `
select g.slug, s.name, s.ifopt
from db_stations s
join lateral (select g.slug from station_slugs g where g.station_no = s.station_no order by g.assigned_at desc, g.slug limit 1) g on true
where s.closed_at is null and s.source_id = any((select $1::text[])::text[])
  and s.category between 1 and `+strconv.Itoa(transit.MapStationCategoryMax)+` and s.geom is not null
order by s.category, s.name, g.slug`, "text[]")

// mapDelayStationsOf is stationDisruptionOfHour over the stations whose
// IFOPTs are $2 alone, as the platform's map reads its stations' delays
// (STATION_TOP_DISRUPTION_SQL over their DHIDs).
var mapDelayStationsOf = strings.NewReplacer(stationsWithSlug, `SELECT DISTINCT u.ifopt
           FROM unnest($2::text[]) u(ifopt)
          WHERE u.ifopt IS NOT NULL`).Replace(stationDisruptionOfHour)

// mapDelays are, of the stations whose IFOPTs are $2, those with a
// departure of the next hour cancelled or late, of the families ($1), as
// the platform's live map counts them (STATION_TOP_DISRUPTION_SQL): per
// station, minute and line the sources are folded (the most departures,
// the most cancelled, and as late the most cancelled or late less the most
// cancelled), then summed per station; with the families of its calls.
var mapDelays = namedOpaque("api_map_rail_delays", `
with d as (
  select d.station_ifopt, d.aimed_minute, d.line_key, d.departures, d.cancelled, d.late, d.source_ref
  from (`+mapDelayStationsOf+`) d
  where d.source_ref = any($1) and `+"d.display_class <> 'withhold' and (d.audience = 'public' or "+ownKeyOn+")"+`
), f as (
  select station_ifopt, aimed_minute, line_key, max(departures) as n, max(cancelled) as c, greatest(max(cancelled + late) - max(cancelled), 0) as l
  from d group by 1, 2, 3
), u as (
  select station_ifopt, n, c, l, null::text as src from f
  union all
  select station_ifopt, 0, 0, 0, source_ref from d
)
select station_ifopt, sum(n)::int, sum(c)::int, sum(l)::int, array_agg(distinct src order by src) filter (where src is not null)
from u group by 1 having sum(c) + sum(l) > 0`, "text[]", "text[]")

// MapRailDelays returns the stations of the live map's rail delay layer,
// of the families (the register's and the realtime ones): every station
// api_map_rail_delay_stations lists, in its order, with what
// api_map_rail_delays counts of its next hour (none counted when it holds
// no cancelled or late departure), read over their IFOPTs in sorted chunks
// of at most chunk, as the platform reads them. One snapshot.
func (s *Store) MapRailDelays(ctx context.Context, families []string, chunk int) (transit.MapDelayBoard, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (transit.MapDelayBoard, error) {
		var board transit.MapDelayBoard
		rows, _ := run(ctx, tx, mapDelayStations, families)
		var ifopts []*string
		stations, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (transit.MapDelayStation, error) {
			var v transit.MapDelayStation
			var ifopt *string
			err := r.Scan(&v.Slug, &v.Name, &ifopt)
			ifopts = append(ifopts, ifopt)
			return v, err
		})
		if err != nil {
			return board, err
		}
		var dhids []string
		for _, id := range ifopts {
			if id != nil {
				dhids = append(dhids, *id)
			}
		}
		slices.Sort(dhids)
		dhids = slices.Compact(dhids)
		counted := map[string]transit.MapDelayStation{}
		for from := 0; from < len(dhids); from += chunk {
			rows, _ := run(ctx, tx, mapDelays, families, dhids[from:min(from+chunk, len(dhids))])
			var (
				id   string
				v    transit.MapDelayStation
				fams []string
			)
			_, err := pgx.ForEachRow(rows, []any{&id, &v.Counts.Departures, &v.Counts.Cancelled, &v.Counts.Late, &fams}, func() error {
				v.Families = slices.Clone(fams)
				counted[id] = v
				return nil
			})
			if err != nil {
				return board, err
			}
		}
		board.Stations = make([]transit.MapDelayStation, 0, len(stations))
		for i, st := range stations {
			if id := ifopts[i]; id != nil {
				c := counted[*id]
				st.Counts, st.Families = c.Counts, c.Families
			}
			board.Stations = append(board.Stations, st)
		}
		return board, nil
	})
}
