package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
)

// catalogueExits are the motorway junctions whose exit page is listed, read
// live (no list is kept between reads). THE RULE: a junction is one of the
// location-code list's named junctions of a motorway (class 1, a name; the
// list's family bast_lcl must be permitted, its names name the pages), and
// it is listed when
//
//   - a facility is at it: a parking site of a family the map may draw (the
//     road operator's rest areas and lorry parks, the national lorry-parking
//     table, Bosch, Thiersheim, Christophorus), open, unrestricted, filed
//     under the motorway or within 1 500 m of one of its location points,
//     whose nearest named junction of that motorway (within 15 km) it is; or
//   - its LAST-SEEN DAY is today or yesterday (Europe/Berlin, at $2): a day
//     sees a junction when that day's closing reading of the motorway (the
//     newest sweep of each of the road operator's closure and roadworks
//     lists that day, today's newest so far) holds a closure or roadworks
//     site there that has begun (not announced as future, its stated start
//     not after the sweep), placed at the named junction nearest its point
//     within 15 km.
//
// A jam is never a reason: it comes and goes within minutes. The last-seen
// day replaces a held memory: a page listed for a reason seen in yesterday's
// closing reading stays listed through today, whatever the reason does now,
// so a sitemap cached for hours never lists a page that has turned noindex.
// Each row carries the newest stated start of its begun sites and the
// families of the rows that listed it. $1 the permitted families, $2 now.
//
//nolint:misspell // materialized is the SQL keyword
var catalogueExits = named("api_catalogue_exits", `
with j as materialized (
  select t.road_number as road, t.lcd, coalesce(t.junction_no, '') as no, btrim(t.name) as name
    from tmc_locations t
   where t.cid = 58 and t.tabcd = 1 and t.tcd = 1 and t.road_number ~ '^A[1-9][0-9]{0,2}$' and coalesce(btrim(t.name), '') <> ''
     and 'bast_lcl' = any($1::text[])),
d as (
  select k.n, (date_trunc('day', $2::timestamptz at time zone 'Europe/Berlin') - make_interval(days => k.n)) at time zone 'Europe/Berlin' as lo,
         least($2::timestamptz, (date_trunc('day', $2::timestamptz at time zone 'Europe/Berlin') - make_interval(days => k.n - 1)) at time zone 'Europe/Berlin') as hi
    from (values (0), (1)) k(n)),
s as materialized (
  select r.road, k.kind,
         (select max(e.observed_at) from autobahn_events e
           where e.road = r.road and e.kind = k.kind and e.observed_at >= d.lo and e.observed_at < d.hi) as t
    from (select distinct j.road from j) r
   cross join (values ('closure'), ('roadworks')) k(kind)
   cross join d),
live as materialized (
  select distinct e.road, x.lcd, e.source as family, case when e.derived_starts_at <= e.observed_at then e.derived_starts_at end as since
    from s
    join autobahn_events e on e.road = s.road and e.kind = s.kind and e.observed_at = s.t
   cross join lateral (select t.lcd from tmc_locations t
                        where t.tcd = 1 and t.road_number ~ '^A[1-9][0-9]{0,2}$' and t.cid = 58 and t.tabcd = 1
                          and t.road_number = e.road and coalesce(btrim(t.name), '') <> '' and st_dwithin(t.geom, e.geom, 15000)
                        order by t.geom <-> e.geom limit 1) x
   where e.source = any($1::text[]) and e.geom is not null
     and not coalesce(e.derived_future, false) and coalesce(e.derived_starts_at <= e.observed_at, true)),
fac as materialized (
  select distinct c.road, x.lcd, f.source_feed as family
    from parking_facilities f
   cross join lateral (select f.road where f.road ~ '^A[1-9][0-9]{0,2}$'
                       union
                       select p.road_number from tmc_locations p
                        where p.cid = 58 and p.tabcd = 1 and p.road_number ~ '^A[1-9][0-9]{0,2}$'
                          and st_dwithin(p.geom, st_pointonsurface(f.geom::geometry)::geography, 1500)) c(road)
   cross join lateral (select t.lcd from tmc_locations t
                        where t.tcd = 1 and t.road_number ~ '^A[1-9][0-9]{0,2}$' and t.cid = 58 and t.tabcd = 1
                          and t.road_number = c.road and coalesce(btrim(t.name), '') <> ''
                          and st_dwithin(t.geom, st_pointonsurface(f.geom::geometry)::geography, 15000)
                        order by t.geom <-> st_pointonsurface(f.geom::geometry)::geography limit 1) x
   where f.closed_at is null and f.deleted_at is null and f.source_feed = any($1::text[])
     and coalesce(f.confidentiality, 'noRestriction') = 'noRestriction'
     and f.attribution_id in ('autobahn', 'mobilithek_truckpark_static_geonutzv', 'mobilithek_park_bosch_static', 'mobilithek_park_bosch_dyn',
                              'mobilithek_park_thiersheim_static', 'mobilithek_park_christophorus')),
r as (
  select l.road, l.lcd, l.family, l.since from live l
  union all
  select f.road, f.lcd, f.family, null::timestamptz from fac f)
select j.road, j.no, j.name, max(r.since) as since, array_agg(distinct r.family order by r.family) as families
  from j
  join r on r.road = j.road and r.lcd = j.lcd
 group by j.road, j.lcd, j.no, j.name
 order by j.road, j.lcd`, "text[]", "timestamptz")

// catalogueExitsPage is one page of the listed exit pages; the location-code
// list is credited when any is listed.
func catalogueExitsPage(ctx context.Context, tx pgx.Tx, q catalogue.Query, families []string, now time.Time) (catalogue.Page, error) {
	var (
		rows []catalogue.ExitRow
		r    catalogue.ExitRow
	)
	res, _ := run(ctx, tx, catalogueExits, families, now)
	if _, err := pgx.ForEachRow(res, []any{&r.Road, &r.No, &r.Name, &r.Since, &r.Families}, func() error {
		rows = append(rows, r)
		return nil
	}); err != nil {
		return catalogue.Page{}, err
	}
	all, fams := catalogue.ExitEntries(rows)
	p := catalogue.Page{Total: len(all), Families: fams}
	if len(all) > 0 {
		p.Families = append(p.Families, catalogue.ExitRegisterFamily)
	}
	p.Items = all[min(q.Offset, len(all)):min(q.Offset+q.Limit, len(all))]
	return paged(p, q), nil
}
