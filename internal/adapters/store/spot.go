package store

import (
	"context"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/spot"
)

// spotNear is one arm's bound around the position ($1 lon, $2 lat): within
// the kind's read radius (the parameter reach, spot.Rules.ReadM), nearest
// first, at most spot.Rules.PerKind ($8), on the GiST index of the arm's
// table.
func spotNear(geom, reach string) string {
	return `st_dwithin(` + geom + `, ` + atPosition + `, ` + reach + `::float8)
    order by ` + geom + ` <-> ` + atPosition + ` limit $8::int`
}

func spotSubtypes() string {
	out := make([]string, len(spot.RestSubtypes))
	for i, n := range spot.RestSubtypes {
		out[i] = strconv.Itoa(n)
	}
	return strings.Join(out, ", ")
}

// spotCharging is the charging arm of spotCandidates over the sites the
// condition open keeps: the nearest $8 within $6 of a site of the newest
// charging page list, nearest first. The sites still open are read
// nearest-first on the GiST index of the open sites (charging_sites_geom_gist
// is partial: closed_at is null), the closed ones (a site closed since the
// newest list was built is still on it) by their own read; the arm keeps the
// nearest $8 of both, as one read over every site kept them. Each candidate's
// place on the list is read for it alone, one probe of energy_page_keys_item:
// an exists here is planned as a semi-join driven from every key of the
// list (84 816 on prod), each probing its site, before the distance test.
func spotCharging(open string) string {
	return `(select 'charging'::text kind, ` + energy.SiteRefSQL("s.source_feed", "s.site_id") + ` key, st_distance(s.geom, ` + atPosition + `) metres, null::int category,
        s.operator who, s.name, s.street, s.city, s.site_id site,
        (select eps.slug from energy_page_slugs eps where eps.kind = 'charging' and eps.source_feed = s.source_feed and eps.item_id = s.site_id) slug,
        null::text road, s.source_feed family, s.geom <-> ` + atPosition + ` near
   from charging_sites s, fam
  where ` + open + ` and s.deleted_at is null and not s.access_private and s.source_feed = any(fam.f)
    and coalesce((select true from energy_page_keys k, head
                   where k.kind = 'charging' and k.generation = head.generation and k.source_feed = s.source_feed and k.item_id = s.site_id
                   limit 1), false)
    and ` + spotNear("s.geom", "$6") + `)`
}

// spotCandidates is "use my location" at an object: the nearest few
// objects with a page of each kind around ONE precise position ($1 lon,
// $2 lat), of the families $3 under their source rules, each within its
// kind's largest radius ($4 fuel, $5 station, $6 charging, $7 rest area)
// and at most $8 of each kind, as the platform's spot statement gathers them on
// its views: an open fuel station with its stored page slug; an open
// station of the register with its newest page slug; a charging site of
// the newest charging page list (the list the site's charging pages and
// their sitemap are) with its stored page slug; a motorway service or rest
// area of the location code list (type P3, subtypes 3 and 4) with its
// motorway. Every arm is a nearest-neighbour read bounded by st_dwithin and
// a limit on its table's GiST index. The position is a bound parameter: the
// role this runs as logs no bind parameter (log_parameter_max_length 0), so
// a slow read never writes it to the server log.
var spotCandidates = named("api_spot_candidates", `
with fam as (`+ruledFamilies("(select $3::text[])")+`),
head as (select h.generation from energy_page_key_heads h where h.kind = 'charging')
(select 'fuel'::text kind, s.id::text key, st_distance(s.geom, `+atPosition+`) metres, null::int category,
        s.brand who, s.name, s.street, s.city, null::text site,
        (select eps.slug from energy_page_slugs eps where eps.kind = 'fuel' and eps.source_feed = '' and eps.item_id = s.id::text) slug,
        null::text road, coalesce(s.source_feed, s.source) family
   from fuel_stations s, fam
  where s.deleted_at is null and s.geom is not null and coalesce(s.source_feed, s.source) = any(fam.f)
    and `+spotNear("s.geom", "$4")+`)
union all
(select 'station', s.station_no::text, st_distance(s.geom, `+atPosition+`), s.category::int,
        null, s.name, null, null, null, g.slug, null, s.source_id
   from db_stations s
   cross join fam
   join lateral (select g.slug from station_slugs g where g.station_no = s.station_no order by g.assigned_at desc, g.slug limit 1) g on true
  where s.closed_at is null and s.geom is not null and s.source_id = any(fam.f)
    and `+spotNear("s.geom", "$5")+`)
union all
(select c.kind, c.key, c.metres, c.category, c.who, c.name, c.street, c.city, c.site, c.slug, c.road, c.family
   from (`+spotCharging("s.closed_at is null")+`
         union all
         `+spotCharging("s.closed_at is not null")+`) c
  order by c.near
  limit $8::int)
union all
(select 'motorway', m.lcd::text, st_distance(m.geom, `+atPosition+`), null,
        null, m.name, null, null, null, null, m.road_number, 'bast_lcl'
   from tmc_locations m, fam
  where m.cid = 58 and m.tabcd = 1 and m.road_number ~ '^A[1-9][0-9]{0,2}$' and m.geom is not null
    and m.tcd = 3 and m.stcd in (`+spotSubtypes()+`) and 'bast_lcl' = any(fam.f)
    and `+spotNear("m.geom", "$7")+`)`, "float8", "float8", "text[]", "float8", "float8", "float8", "float8", "int")

// SpotCandidates reads the objects with a page around one precise position
// (spot.Rules.Choose decides which, if any, it is at), of the families,
// each kind within its reach of r and at most r.PerKind of it.
func (s *Store) SpotCandidates(ctx context.Context, lat, lon float64, families []string, r spot.Rules) ([]spot.Candidate, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]spot.Candidate, error) {
		rows, _ := run(ctx, tx, spotCandidates, lon, lat, families,
			r.ReadM(spot.Fuel), r.ReadM(spot.Station), r.ReadM(spot.Charging), r.ReadM(spot.Rest), r.PerKind)
		var (
			out  []spot.Candidate
			c    spot.Candidate
			kind string
		)
		_, err := pgx.ForEachRow(rows, []any{&kind, &c.Key, &c.Metres, &c.Category, &c.Who, &c.Name, &c.Street, &c.City, &c.Site, &c.Slug, &c.Road, &c.Family}, func() error {
			c.Kind = spot.Kind(kind)
			out = append(out, c)
			c = spot.Candidate{}
			return nil
		})
		return out, err
	})
}
