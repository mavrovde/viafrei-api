package store

import (
	"context"
	"strconv"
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
//   - a facility is at it: a parking site of a permitted family whose
//     licence the map may draw (registered, not pending and not
//     share-alike by the register's predicate or its own facts, nor its row's own
//     attribution source when that is registered), open,
//     unrestricted, not one for bicycles or sharing by its name, filed
//     under the motorway or within 1 500 m of one of its location points,
//     whose nearest named junction of that motorway (within 15 km) it is
//     (a city's park and ride or car park counts as a rest area does); or
//   - a sweep within ExitListWindow before $2 (the site's EXIT_LIST_HOURS:
//     its sitemap lists an exit judged indexable at any step of the last
//     two hours) holds one of the road operator's closures or roadworks
//     sites there that has begun (not announced as future, its stated
//     start not after the sweep) and is in force at that sweep by its stated
//     validity (the platform's stored test, as the site's live lists read
//     it: the validity the row was written with while it holds, else the
//     payload's own), placed at the named junction nearest its
//     point within 15 km on each motorway the row is about (exitFiledRoads:
//     the motorways its title opens with, else its list's road, as the
//     site files it). Each site (road and id) is placed once, at its
//     newest such sweep in the window.
//
// A motorway crossing or fork joining two or more motorways (their class 1
// crossing and fork points paired by the same non-empty name within 3 km,
// or within 200 m whatever their names, the pairs' connected sets) is one
// junction:
// listed once, at the point of its lowest-numbered motorway (the lowest
// code on a tie), with or without a reason there, and never at its other
// points, whatever they hold. A point counts so only when it heads its page
// (the site's walk: a page is its first junction of the name and number in
// road order): a point another junction of its page precedes along the
// road's chain (jh; on a cycle of the chain, where each precedes the other,
// the lower code comes first, as the site starts a cycle there) is a
// junction like any other, listed by a reason only (A27
// Bremen-Industriehäfen's fork point comes after its exit point, so the
// page is the exit's).
//
// A jam is never a reason: it comes and goes within minutes. The window
// replaces the site's held memory of its walk's verdicts: a page listed for
// a site seen in it stays listed for the window after the newest sweep that
// saw it, whatever the site does since. Each row carries the newest stated
// start of its begun sites, the families of the rows that listed it, and
// when the clock alone takes it off (until: the window after its newest
// sweep; null when a facility or a crossing's lowest point holds it). $1 the
// permitted families, $2 now.
//
// The facility's licence follows the data steward's ruling of 2026-12-02:
// the open parking families are not share-alike, and the attribution ids
// the source register does not hold (19 on prod that day) are all
// municipal or national-access-point parking publishers, so an attribution
// id absent from the register does not keep a facility off the list; only
// one registered as pending or share-alike does. Both licence sets, the
// permitted facility families and the barred attribution ids, are read once
// per read (fp), and each facility's point once, never once per facility
// (viafrei-api#357: the per-facility checks took the read to its storage cut
// on a cold cache).
//
// exitSweepOutOfForce is the platform's stored test of a road operator's
// row e out of force at its own sweep (autobahnOutsideValidityAtStored at
// e.observed_at): the verdict the row was written with while it holds, else
// the payload's own validity, resolved only then. It reads the payload's
// description to decide; it never answers it.
const exitSweepOutOfForce = `(case when e.states_validity is false then false
      when e.validity_at_write is not null and e.observed_at < e.validity_next_change then not e.validity_at_write
      else coalesce(not autobahn_validity_overlaps(autobahn_raw_resolve(e.raw, e.raw_hash, e.ext_id, e.observed_at)->'description',
                                                   e.observed_at, e.observed_at), false) end)`

// A tie between named junctions of one motorway at the same point is broken
// as the site breaks it (sp): its nearest junction is the LAST of the page's
// road order at the least distance (junctionOf keeps a later one at an
// equal distance), and the road order places a spur's points (a chain of
// at most two points off the road: the A81 Böblingen-Ost, A92 Flughafen
// München, A99 München-Allach connectors) right after the point of the road
// it branches from. So a site placed at a road point with a spur's
// junction of the same name within half a metre is placed at the spur's (a
// pair named apart is not looked for: none at one point on prod). The nearest point
// is found first and swapped after: a tie key in the nearest-point lookup
// costs it its index order (1.1 s against 0.5 s on prod, 2026-12-04). Two
// coincident junctions neither or both on a spur keep the lookup's pick,
// which need not be the site's road order (none on prod that day: the four
// coincident pairs are each a road point and its spur's).

// lclSpur is whether the location-code point x of the motorway co.road is
// on a chain of at most two points: at most one neighbour (lk: the chain
// links of the motorways holding coincident junctions), which has no other.
func lclSpur(x string) string {
	return `((select count(*) from lk l where l.road = co.road and l.lcd = ` + x + `) <= 1
         and not exists (select 1 from lk l join lk m on m.road = l.road and m.lcd = l.nb and m.nb <> ` + x + `
                          where l.road = co.road and l.lcd = ` + x + `))`
}

// exitFiledRoads are the motorways a road operator's row e is about, by its
// title, as the site files it (autobahnRowsAtTicks): a title that opens with
// motorway numbers ("A97, AS Bad Musterau bis AS Testsee", listed under the
// A976) is about each motorway it names, whatever list carries it; a title
// that names none is about the list's road (the site's autobahnFiledUnderSql
// and autobahnTitleNamesSql). The motorways a title names, null when none;
// w0 keeps it null too when the title names only the list's own road.
const exitFiledRoads = `(select case when p is not null then array(select distinct 'A' || m[1] from regexp_matches(p, 'A\s?([0-9]{1,3})', 'g') m) end
           from substring(coalesce(e.title, '') from '` + exitTitleRoads + `') p)`

// exitTitleRoads is the site's TITLE_ROADS_PREFIX: the motorway numbers a
// title opens with.
const exitTitleRoads = `^\s*(A\s?[0-9]{1,3}[a-z]?(?:(?:\s*[-,/_&+]\s*|\s+(?:und\s+)?)A\s?[0-9]{1,3}[a-z]?)*)`

// exitPageSteps bounds the walk along a road's chain from one junction of a
// page to another (jh): the same page's junctions lie one or two location
// codes apart.
const exitPageSteps = "8"

// exitListWindow is catalogue.ExitListWindow as an SQL interval.
var exitListWindow = strconv.Itoa(int(catalogue.ExitListWindow/time.Second)) + " seconds"

// Two named junctions of a road coincide (co) by the points j holds: each
// row of j is its location-code row itself (cid 58, table 1, by its key),
// which was joined again by the key for each side, and one side of that
// join was planned as a hash of every point of the table, a sequential
// scan of tmc_locations at each read (#338).
//
//nolint:misspell // materialized is the SQL keyword
var catalogueExits = named("api_catalogue_exits", `
with recursive j as materialized (
  select t.road_number as road, t.lcd, coalesce(t.junction_no, '') as no, btrim(t.name) as name, t.geom
    from tmc_locations t
   where t.cid = 58 and t.tabcd = 1 and t.tcd = 1 and t.road_number ~ '^A[1-9][0-9]{0,2}$' and coalesce(btrim(t.name), '') <> ''
     and 'bast_lcl' = any((`+ruledFamilies("$1::text[]")+`)::text[])),
co as materialized (
  select a.road, a.lcd as a, b.lcd as b
    from j a
    join j b on b.road = a.road and b.name = a.name and b.lcd <> a.lcd
   where st_dwithin(b.geom, a.geom, 0.5)),
cp as materialized (
  select t.road_number as road, t.lcd, t.pos_off_lcd as po, t.neg_off_lcd as nf
    from tmc_locations t
   where t.cid = 58 and t.tabcd = 1 and t.road_number in (select co.road from co)),
lk as materialized (
  select a.road, a.lcd, b.lcd as nb
    from cp a join cp b on b.road = a.road and b.lcd <> a.lcd and (b.lcd in (a.po, a.nf) or a.lcd in (b.po, b.nf))),
sp as materialized (
  select co.road, co.a as lcd, co.b as spur from co where `+lclSpur("co.b")+` and not `+lclSpur("co.a")+`),
w0 as materialized (
  select e.road, e.ext_id, nullif(`+exitFiledRoads+`, array[e.road]) as roads, e.geom, e.family, e.seen, e.since from (
  select distinct on (e.road collate "C", e.ext_id collate "C") e.road, e.ext_id, e.title, e.geom, e.source as family, e.observed_at as seen,
         case when e.derived_starts_at <= e.observed_at then e.derived_starts_at end as since
    from `+operatorMessages(operatorAsked{now: "$2::timestamptz", window: "interval '" + exitListWindow + "'",
	where: seenWithin("$2::timestamptz", "interval '"+exitListWindow+"'"), state: "true", ended: true})+` e
   where e.kind in ('closure', 'roadworks')
     and e.source = any((`+ruledFamilies("$1::text[]")+`)::text[]) and e.geom is not null
     and not coalesce(e.derived_future, false) and coalesce(e.derived_starts_at <= e.observed_at, true)
     and not `+exitSweepOutOfForce+`
   order by e.road collate "C", e.ext_id collate "C", e.observed_at desc) e),
w as materialized (
  select distinct on (e.filed collate "C", e.ext_id collate "C") e.filed as road, e.geom, e.family, e.seen, e.since
    from (select e.road as filed, e.ext_id, e.geom, e.family, e.seen, e.since from w0 e where e.roads is null
          union all
          select f.road, e.ext_id, e.geom, e.family, e.seen, e.since
            from w0 e join (select distinct j.road from j) f on f.road = any(e.roads) where e.roads is not null) e
   where e.filed in (select j.road from j)
   order by e.filed collate "C", e.ext_id collate "C", e.seen desc),
live as materialized (
  select w.road, x.lcd, w.family, w.since, w.seen
    from w
   cross join lateral (select t.lcd from tmc_locations t
                        where t.tcd = 1 and t.road_number ~ '^A[1-9][0-9]{0,2}$' and t.cid = 58 and t.tabcd = 1
                          and t.road_number = w.road and coalesce(btrim(t.name), '') <> '' and st_dwithin(t.geom, w.geom, 15000)
                        order by t.geom <-> w.geom limit 1) x0
   cross join lateral (select coalesce((select min(k.spur) from sp k where k.road = w.road and k.lcd = x0.lcd), x0.lcd) as lcd) x),
fp as materialized (
  select array(select a.f from unnest((`+ruledFamilies("$1::text[]")+`)::text[]) a(f)
                where exists (select 1 from contract_sources k left join source_register g on g.source_id = k.register_id
                               left join public.source_facts x on x.source_id = k.source_ref
                               where k.source_ref = a.f and coalesce(k.licence_code, '') !~* '^pending' and not (`+shareAlike("k", "g")+` or `+factShareAlike+`)))::text[] as fams,
         array(select k.source_ref from contract_sources k left join source_register g on g.source_id = k.register_id
                left join public.source_facts x on x.source_id = k.source_ref
                where k.source_ref is not null and (coalesce(k.licence_code, '') ~* '^pending' or `+shareAlike("k", "g")+` or `+factShareAlike+`))::text[] as barred),
fac as materialized (
  select distinct c.road, x.lcd, f.source_feed as family
    from fp
    join parking_facilities f on f.source_feed = any(fp.fams)
   cross join lateral (select st_pointonsurface(f.geom::geometry)::geography as g offset 0) pt
   cross join lateral (select f.road where f.road ~ '^A[1-9][0-9]{0,2}$'
                       union
                       select p.road_number from tmc_locations p
                        where p.cid = 58 and p.tabcd = 1 and p.road_number ~ '^A[1-9][0-9]{0,2}$'
                          and st_dwithin(p.geom, pt.g, 1500)) c(road)
   cross join lateral (select t.lcd from tmc_locations t
                        where t.tcd = 1 and t.road_number ~ '^A[1-9][0-9]{0,2}$' and t.cid = 58 and t.tabcd = 1
                          and t.road_number = c.road and coalesce(btrim(t.name), '') <> ''
                          and st_dwithin(t.geom, pt.g, 15000)
                        order by t.geom <-> pt.g limit 1) x0
   cross join lateral (select coalesce((select min(k.spur) from sp k where k.road = c.road and k.lcd = x0.lcd), x0.lcd) as lcd) x
   where f.closed_at is null and f.deleted_at is null
     and coalesce(f.confidentiality, 'noRestriction') = 'noRestriction'
     and coalesce(f.name, '') !~* '(fahrrad|\mrad(park|station|garage|abstell)|\mbike|\mvelo\M|jelbi|sharing)'
     and not coalesce(f.attribution_id = any(fp.barred), false)),
r as (
  select l.road, l.lcd, l.family, l.since, l.seen from live l
  union all
  select f.road, f.lcd, f.family, null::timestamptz, null::timestamptz from fac f),
ixp as materialized (
  select t.road_number || '|' || t.lcd as k, t.road_number as road, t.lcd, t.name as lcl_name, coalesce(btrim(t.name), '') <> '' as named, t.geom
    from tmc_locations t
   where t.cid = 58 and t.tabcd = 1 and t.tcd = 1 and t.stcd in (1, 2) and t.road_number ~ '^A[1-9][0-9]{0,2}$'
     and 'bast_lcl' = any((`+ruledFamilies("$1::text[]")+`)::text[])),
ixe as materialized (
  select a.k as a, b.road_number || '|' || b.lcd as b
    from ixp a
    join tmc_locations b on b.cid = 58 and b.tabcd = 1 and b.tcd = 1 and b.stcd in (1, 2) and b.road_number ~ '^A[1-9][0-9]{0,2}$'
     and b.road_number <> a.road and st_dwithin(b.geom, a.geom, 3000) and ((a.named and btrim(b.name) = btrim(a.lcl_name)) or st_dwithin(b.geom, a.geom, 200))),
ixr as (
  select n.a, n.a as b from (select distinct e.a from ixe e) n
  union
  select x.a, e.b from ixr x join ixe e on e.a = x.b),
ixc as materialized (
  select x.a as k, (array_agg(p.k order by substr(p.road, 2)::int, p.lcd))[1] as canon, count(distinct p.road) as roads
    from ixr x
    join ixp p on p.k = x.b and p.named
   group by x.a),
pq as materialized (
  select a.road, a.lcd as a, b.lcd as b
    from (select distinct x.canon from ixc x where x.roads >= 2) c
    join ixp p on p.k = c.canon
    join j a on a.road = p.road and a.lcd = p.lcd
    join j b on b.road = a.road and b.name = a.name and b.no = a.no and b.lcd <> a.lcd),
pw as (
  select q.road, q.a, q.b, d.fwd, case when d.fwd then q.a else q.b end as cur, 0 as n
    from pq q cross join (values (true), (false)) d(fwd)
  union all
  select w.road, w.a, w.b, w.fwd, t.pos_off_lcd, w.n + 1
    from pw w
    join tmc_locations t on t.cid = 58 and t.tabcd = 1 and t.lcd = w.cur and t.road_number = w.road
   where w.cur <> case when w.fwd then w.b else w.a end and t.pos_off_lcd is not null and w.n < `+exitPageSteps+`),
jh as materialized (
  select distinct w.road, w.a as lcd
    from pw w
   where not w.fwd and w.cur = w.a and w.n > 0
     and (w.b < w.a or not exists (select 1 from pw v where v.road = w.road and v.a = w.a and v.b = w.b and v.fwd and v.cur = w.b and v.n > 0)))
select j.road, j.no, j.name, max(r.since) as since,
       coalesce(array_agg(distinct r.family order by r.family) filter (where r.family is not null), '{}') as families,
       case when x.canon is null and bool_and(r.seen is not null) then max(r.seen) + interval '`+exitListWindow+`' end as until
  from j
  left join r on r.road = j.road and r.lcd = j.lcd
  left join ixc x on x.k = j.road || '|' || j.lcd and x.roads >= 2
                  and not exists (select 1 from jh h where h.road = j.road and h.lcd = j.lcd)
 group by j.road, j.lcd, j.no, j.name, x.canon
having (x.canon is null and count(r.family) > 0) or x.canon = j.road || '|' || j.lcd
 order by j.road, j.lcd`, "text[]", "timestamptz")

// catalogueExitRows reads the exit catalogue's rows of the families at now.
func catalogueExitRows(ctx context.Context, tx pgx.Tx, families []string, now time.Time) ([]catalogue.ExitRow, error) {
	var (
		rows []catalogue.ExitRow
		r    catalogue.ExitRow
	)
	res, _ := run(ctx, tx, catalogueExits, families, now)
	if _, err := pgx.ForEachRow(res, []any{&r.Road, &r.No, &r.Name, &r.Since, &r.Families, &r.Until}, func() error {
		rows = append(rows, r)
		return nil
	}); err != nil {
		return nil, err
	}
	return rows, nil
}

// catalogueExitsPage is one page of the listed exit pages of rows read at
// at; the location-code list is credited when any is listed.
func catalogueExitsPage(rows []catalogue.ExitRow, q catalogue.Query, now time.Time) catalogue.Page {
	listed, changes := catalogue.ExitsAt(rows, now)
	all, fams := catalogue.ExitEntries(listed)
	p := catalogue.Page{Total: len(all), Items: all[min(q.Offset, len(all)):min(q.Offset+q.Limit, len(all))], ChangesAt: changes}
	for _, e := range p.Items {
		p.Families = append(p.Families, fams[e.Slug]...)
	}
	if len(p.Items) > 0 {
		p.Families = append(p.Families, catalogue.ExitRegisterFamily)
	}
	return paged(p, q)
}
