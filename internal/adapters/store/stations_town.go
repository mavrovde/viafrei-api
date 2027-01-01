package store

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// The stations a town's bare name means (transit.StationsMeant): up to three small
// reads beside a search by name alone. The second needs a town that has a station, the
// third the beginning of a smaller town's name that a stop bears whole.

// townFamily is the gazetteer family whose Gemeinden name the towns.
const townFamily = "bkg_gvisys"

// stationTowns are the stations DB's register holds in the Gemeinden a text
// may name: those whose folded name is one of $1, and those whose name begins
// with one of $2 and a space (transit.TownNames); in the area whose official
// key starts with $3, empty for any. Each with its town, the town's key and
// population, its own name, its category and the DHID it is filed under.
//
// The names are read from the gazetteer's two indexes of them, the beginnings
// as a range of the pattern operators: "!" is the character behind the space.
// Each range is read on its own (the offset): joined, every Gemeinde was read
// and compared with each beginning.
var stationTowns = namedOpaque("api_station_towns", `
with towns as (
  select g.name, g.admin_code, coalesce(g.population, 0) population
    from gazetteer_places g
   where g.closed_at is null and g.source_id = '`+townFamily+`' and g.kind = 'city' and g.admin_code ~ '^[0-9]{8}$'
     and g.name_norm = any($1::text[])
  union
  select g.name, g.admin_code, coalesce(g.population, 0)
    from unnest($2::text[]) p(w)
    cross join lateral (select x.name, x.admin_code, x.population, x.source_id, x.kind from gazetteer_places x
                         where x.closed_at is null and x.name_norm ~>=~ (p.w || ' ') and x.name_norm ~<~ (p.w || '!') offset 0) g
   where g.source_id = '`+townFamily+`' and g.kind = 'city' and g.admin_code ~ '^[0-9]{8}$')
select t.name, t.admin_code, t.population, d.name, coalesce(d.category, 0)::int, d.ifopt
from towns t
join db_stations d on d.municipality_code = t.admin_code
where d.closed_at is null and d.eva_no is not null and d.ifopt is not null
  and split_part(d.ifopt, ':', 2) like $3::text || '%'
order by t.population desc, t.admin_code, d.name, d.station_no`, "text[]", "text[]", "text")

// stationsOfDHID are the stations filed under the DHIDs $2, of the families
// $1, in their order: those the loaded timetable has a call at (stationServed)
// alone, for a stop nothing leaves from is never what a name means (#598).
// Each is read by its key, in the first timetable that holds it.
var stationsOfDHID = namedOpaque("api_stations_of_dhid", `
select p.stop_place_id, p.name, st_y(p.location) lat, st_x(p.location) lon, p.national_stop_code, p.region_code,
       coalesce(p.modes, '{}') modes, p.source_ref, null::int dist, p.placement_source_ref, p.eva_no, p.eva_numbers,
       p.register_name, p.register_ref
from unnest($2::text[]) with ordinality k(dhid, o)
cross join lateral (select s.stop_place_id, s.name, s.location, s.national_stop_code, s.region_code, s.modes, s.source_ref,
                           s.placement_source_ref, s.eva_no, s.eva_numbers, s.register_name, s.register_ref
                      from feeds f
                      cross join lateral (select x.stop_place_id, x.name, x.location, x.national_stop_code, x.region_code, x.modes, x.source_ref,
                                                 x.placement_source_ref, x.eva_no, x.eva_numbers, x.register_name, x.register_ref,
                                                 x.withdrawn_at, x.display_class, x.audience
                                            from (`+relStopPlace+`) x
                                           where x.stop_place_id = (f.gtfs_feed_key || ':') || k.dhid limit 1) s
                     where s.withdrawn_at is null and s.location is not null
                       and s.source_ref = any($1::text[])
                       and `+permitted("s")+`
                       and `+stationServed("s.stop_place_id")+`
                     order by f.gtfs_feed_key
                     limit 1) p
order by k.o`, "text[]", "text[]")

// stopsServed are the stop places of $1 the loaded timetable has a call at.
var stopsServed = namedOpaque("api_stops_served", `
select k.id from unnest($1::text[]) k(id) where `+stationServed("k.id"), "text[]")

// withTownLead is found, the stations the text of q finds by their names, with
// the stations it means before them where it is a town's bare name
// (transit.StationsMeant), as the timetable holds them: behind the stops of
// that whole name something leaves from, where it is only the beginning of a
// smaller town's (transit.StopsNamed).
func withTownLead(ctx context.Context, tx pgx.Tx, q transit.Query, families []string, found []transit.Station) ([]transit.Station, error) {
	names, beginnings := transit.TownNames(q.Text)
	rows, _ := run(ctx, tx, stationTowns, names, beginnings, q.Area)
	held, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (v transit.TownStation, err error) {
		return v, r.Scan(&v.Town, &v.TownKey, &v.Population, &v.Name, &v.Rank, &v.Stop)
	})
	meant := transit.StationsMeant(q.Text, held)
	if err != nil || len(meant.Stations) == 0 {
		return found, err
	}
	dhids, towns := make([]string, len(meant.Stations)), map[string]string{}
	for i, s := range meant.Stations {
		dhids[i], towns[s.Stop] = s.Stop, s.Town
	}
	rows, _ = run(ctx, tx, stationsOfDHID, families, dhids)
	lead, err := pgx.CollectRows(rows, stationRow)
	if err != nil {
		return nil, err
	}
	for i := range lead {
		_, dhid, _ := strings.Cut(lead[i].ID, ":") // behind the key of its timetable
		town, by := towns[dhid], townFamily
		lead[i].TownNamed, lead[i].TownBy = &town, &by
	}
	var ahead []string
	if stops := transit.StopsNamed(q.Text, lead, found); !meant.First && len(stops) > 0 {
		rows, _ = run(ctx, tx, stopsServed, stops)
		if ahead, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return nil, err
		}
	}
	return transit.Lead(lead, found, ahead), nil
}
