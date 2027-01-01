package store

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/national"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// sourceRules are the families whose rows a reader may see, by the
// platform's source rules (the first pattern a source matches, by priority;
// no pattern = open and public): not excluded, not withheld, public or an
// own key. A charging site or point carries its source's rule, so the rule
// is matched once per source, not once per row as the relations do (most
// of the charging summary's seconds on prod). A site is one row of its
// source and id, and a point's site is its source and site id: the ids the
// relations join, source || ':' || id, are the same pairs, a source name
// holding no colon. The sources are the families ($1): the summary reads
// only their sites, and a point only with its site (listing the sources of
// every site and point took most of a second on prod). The sites and
// points are counted family by family, each family's points grouped by
// site and joined to its sites (one join of every site to every point,
// both hashed, took a second on prod).
const sourceRules = `
select src.feed
from (select distinct f as feed from unnest($1::text[]) f) src
left join lateral (
  select k.excluded, k.display_class, k.audience from contract_source_rules k
  where src.feed ~ k.pattern order by k.priority limit 1) k on true
where not coalesce(k.excluded, false) and coalesce(k.display_class, 'open') <> 'withhold'
  and (coalesce(k.audience, 'public') = 'public' or ` + ownKeyOn + `)`

// The national picture, one statement per domain: $1 the families, $2 the
// instant; the energy statement's $3 is the fuel price window in seconds,
// the roads statement's $3 the families counted on the motorways
// (roads.national_motorway_families).
// Each row is section, key, name, family, n, m, low, mid.
//
//nolint:misspell // materialized is the SQL keyword
var nationalSQL = map[string]stmt{
	"roads": namedOpaque("api_national_roads", `
with e as materialized (
  select e.event_kind, e.state_code, e.source_ref, e.road_class, e.road_ref, `+nationalSite+` site
  from (`+trafficEventsOfFamilies+`) e
  where `+nationalInForce+`)
select 'situations', e.event_kind, null::text, e.source_ref, count(distinct e.site)::int,
       (count(distinct e.site) filter (where `+nationalMotorway+`))::int, null::float8, null::float8
from e
group by 2, 4
union all
select 'states', e.state_code, null, e.source_ref, count(distinct e.site)::int, null, null, null
from e
where e.state_code is not null
group by 2, 4
order by 1, 2, 4`, "text[]", "timestamp with time zone", "text[]"),
	// The stations' families are tested as a hashed semi-join (in (select
	// unnest)), not = any: under the generic plan = any of a parameter
	// array is a linear search per row, about 70 families over every
	// station, which took 103 ms of the read on prod (#235: 6.8 ms hashed,
	// the same 33 rows). The charging counts read charging_sites_open_public
	// (viafrei-database 0378) with the text unchanged. The window's prices
	// are read first (win), on the day partitions' keys, and only their
	// stations then by the stations' key: joined as one, the plan read
	// every station and looked up its prices (on prod 13 242 stations read
	// for 270 prices in a 30-minute window, 125 ms; 26 ms read first).
	"energy": namedOpaque("api_national_energy", `
with rules as materialized (`+sourceRules+`),
win as materialized (
  select o.station_id, o.product_code, o.price, o.source_ref, o.observed_at
  from (`+relFuelPriceObservation+`) o
  where o.price is not null and o.source_ref = any($1) and `+permitted("o")+`
    and o.observed_at > $2::timestamptz - make_interval(secs => $3::int) and o.observed_at <= $2::timestamptz),
latest as (
  select distinct on (o.station_id, o.product_code) o.product_code, o.price, o.source_ref
  from win o
  join (`+relFuelStation+`) s on s.station_id = o.station_id and s.withdrawn_at is null and s.source_ref in (select unnest($1::text[])) and `+permitted("s")+`
  order by o.station_id, o.product_code, o.observed_at desc)
select 'fuel', l.product_code, null::text, l.source_ref, count(*)::int, null::int,
       min(l.price)::float8, (percentile_cont(0.5) within group (order by l.price))::float8
from latest l
group by 2, 4
union all
select 'charging', r.feed, null, r.feed, x.n, x.m, null, null
from rules r
cross join lateral (
  select count(*)::int as n,
         (select count(*) from charging_points p
           where p.source_feed = r.feed and p.deleted_at is null and p.site_id is not null
             and coalesce(p.confidentiality, 'noRestriction') = 'noRestriction'
             and (p.evse_id is not null or p.point_key is not null)
             and p.site_id in (select c.site_id from charging_sites c
                                where c.source_feed = r.feed and `+chargingSiteShown+`))::int as m
  from charging_sites c
  where c.source_feed = r.feed and `+chargingSiteShown+`) x
where x.n > 0 and r.feed = any($1)
order by 1, 2, 4`, "text[]", "timestamp with time zone", "integer"),
	"parking": namedOpaque("api_national_parking", `
with rules as materialized (`+sourceRules+`),
f as (`+parkingCapacities+`)
select 'parking', case f.kind when 'rest_area' then 'rest_area' when 'park_and_ride' then 'park_and_ride'
                              when 'truck' then 'truck_parking' else 'other' end,
       null::text, f.source_feed, count(*)::int,
       sum(case when f.kind = 'truck' then f.capacity_truck else f.capacity_total end)::int, null::float8, null::float8
from f
where $2::timestamptz is not null
group by 2, 4
order by 1, 2, 4`, "text[]", "timestamp with time zone"),
	"transit": namedOpaque("api_national_transit", `
select 'punctuality', p.area_level || ':' || p.area_code, p.area_name, p.source_ref, p.trips_observed, p.trips_late,
       null, p.median_worst_delay_s::float8,
       (select s.slug from place_slugs s where p.area_level = 'city' and s.ags = p.area_code || '000')
from (`+relTransitPunctuality+`) p
where p.source_ref = any($1) and `+permitted("p")+` and $2::timestamptz is not null
order by 1, 2, 4`, "text[]", "timestamp with time zone"),
	// A unit both the DB facilities and the station equipment hold is
	// counted once, from the one that saw it last (facilityHeld,
	// equipmentHeld). A unit of the station equipment with no stop place is
	// at its station's, by the station's number. The stations are joined (a
	// station number is one station), not looked up per unit, and a stop place is looked up
	// once per DHID (stopPlaceOfKey), not per reference: on prod 2 725
	// references name 1 423 DHIDs. The DHID is read once per reference: the
	// pattern costs about 7 µs a call. Each figure names the lists its units
	// and their stations were read from: they are credited beside the source of
	// the units' state.
	"accessibility": namedOpaque("api_national_accessibility", `
with f as (
  select e.kind as facility_kind, coalesce(st.state, 'unknown') as facility_status,
         coalesce(st.source_feed, e.source_feed) as source_ref, coalesce(e.stop_place_id, d.ifopt) as station_ref,
         e.source_feed as unit_list, case when e.stop_place_id is null then d.source_id end as station_list
  from station_equipment e
  left join station_equipment_state st on st.equipment_id = e.equipment_id
  left join db_stations d on d.station_no = e.station_no
  where e.closed_at is null and `+equipmentHeld+`
  union all
  select x.kind, x.state, x.source_feed, d.ifopt, x.source_feed, d.source_id
  from db_facilities x
  left join db_stations d on d.station_no = x.station_no
  where `+facilityHeld+`
), refs as materialized (
  select r.station_ref, `+stationDHID("r.station_ref")+` as dhid
  from (select distinct f.station_ref from f where f.station_ref is not null) r
), places as materialized (
  select r.station_ref, k.stop_place_id
  from refs r
  left join (select q.dhid, sp.stop_place_id
             from (select distinct r.dhid from refs r where r.dhid is not null) q
             left join lateral (`+stopPlaceOfKey("q.dhid")+`) sp on true) k on k.dhid = r.dhid
)
select 'facilities', f.facility_kind || '/' || coalesce(f.facility_status, 'unknown'), null::text, f.source_ref,
       count(*)::int, count(distinct p.stop_place_id)::int, null::float8, null::float8,
       array_remove(array_agg(distinct f.unit_list order by f.unit_list) || array_agg(distinct f.station_list order by f.station_list), null)
from f
left join places p on p.station_ref = f.station_ref
where f.source_ref = any($1) and $2::timestamptz is not null
group by 2, 4
order by 1, 2, 4`, "text[]", "timestamp with time zone"),
	// The warnings are counted per cell first (c: one row per level,
	// family and cell, by hash), then per level and family: the warnings
	// are the sum of the cells' counts and the cells the cells' rows (a
	// warning's cell is never null). The count of distinct cells read every
	// warning in force through one sort on level, family and cell, whose
	// last key compared the cell ids under the database's collation. On
	// prod (6 667 warnings in force in 3 993 cells, median of 30 runs) the
	// read took 52 ms that way and takes 18 ms counted by cell.
	"weather": namedOpaque("api_national_weather", `
select 'warnings', c.warning_level::text, null::text, c.source_ref, sum(c.warnings)::int, count(*)::int, null::float8, null::float8
from (select w.warning_level, w.source_ref, w.warn_cell_id, count(*) as warnings
      from (`+relWeatherWarning("$3")+`) w
      where w.withdrawn_at is null and w.message_status <> 'cancelled' and `+warningOfFamilies("w", "$1", "$3")+` and `+permitted("w")+`
        and w.valid_from <= $2 and (w.valid_to is null or w.valid_to > $2)
      group by 1, 2, 3) c
group by 2, 4
order by 1, 2, 4`, "text[]", "timestamp with time zone", "jsonb"),
}

// parkingCapacities are the parking sites the national picture counts, of
// the families the rules permit, with their capacities: the open sites of
// the platform's own parking table, less a site whose source restricts it
// (confidentiality), read on the table itself, the rules matched once per
// source. A site's spaces are its lorry spaces when it is lorry parking,
// else its spaces in all.
//
// No other parking table is read here: the licence register keeps the
// share-alike databases (Trucklounge, ODbL; P+R NRW, CC BY-SA) out of every
// home tile, status figure and aggregate, and a Toll Collect SID-only site
// leaves the server only after its terms are accepted, which an aggregate
// read for every key never is.
const parkingCapacities = `select p.kind, p.source_feed, p.capacity_total, p.capacity_truck
  from ` + nationalParkingTable + ` p
  where p.deleted_at is null and p.closed_at is null and p.geom is not null
    and coalesce(p.confidentiality, 'noRestriction') = 'noRestriction'
    and p.source_feed in (select r.feed from rules r)`

// nationalParkingTable is the one parking table the national picture reads.
const nationalParkingTable = "parking_facilities"

// nationalSite is a situation's identity in the national counts: an
// Autobahn GmbH situation published once per motorway section (its key
// ending .de1, .de2, ...) is one site, its site key (autobahnSiteKey);
// every other situation is its own.
const nationalSite = `coalesce(e.site_key, e.event_id)`

// nationalMotorway is a situation the national motorway count counts: on a
// motorway with its road stated, of the families the motorway reports are
// read from, $3 (roads.national_motorway_families). Leaving the Länder's own motorway
// messages out is a deliberate change: it is the old digest's national
// read, which counted the motorway reports' families alone.
const nationalMotorway = `e.road_class = 'motorway' and e.road_ref is not null and e.source_ref = any($3)`

// chargingSiteShown is a charging site the national picture counts. A
// site's points are counted by a semi-join on the sites shown (a site is
// one row per feed and id, so the count is the same as summing per-site
// counts), not by grouping every point per site and joining the groups
// back: on prod that cut the energy summary from 590 to about 500 ms.
const chargingSiteShown = "c.deleted_at is null and c.geom is not null and c.closed_at is null" +
	" and coalesce(c.confidentiality, 'noRestriction') = 'noRestriction' and not coalesce(c.access_private, false)"

// trafficEventsOfFamilies is the platform's traffic event relation with
// the source rules matched once per family of $1, not once per event: the
// matches are read once into an object by family (only the families a rule
// matches: a family no rule matches reads as one with no rule), and each
// event looks its source up there. A statement that reads it keeps only the events of $1
// (an event of another source finds no rule here and is left out by that
// filter). On prod the rule match per event was a fifth of the national
// road summary; a join to the matches was planned as a loop over them for
// each event.
//
// Each event's Land is the one stored at write time (database 0338,
// land_code: the relation's own expression, kept by a trigger on geom),
// not a nearest-municipality search per event, which was most of what the
// summary cost on prod; an Autobahn row written before 0338 has none
// stored and is looked up as the relation does.
//
// It holds what is in force at $2: an Autobahn message announced for later or
// outside its validity windows is left out, and a traffic message outside its
// own, as the lists of situations leave them out.
//
// Each Autobahn row also carries its site key (site_key, autobahnSiteKey);
// a traffic message carries none.
var trafficEventsOfFamilies = strings.NewReplacer(
	rulesPerRow("b.source_ref"), rulesOfFamilies("b.source_ref"),
	autobahnCarriesLand, autobahnCarriesLand+"            e.land_code,\n            "+autobahnWritten+",\n            "+autobahnSiteKey+" AS site_key,\n",
	autobahnBranchEnd, "            NULL::text AS confidentiality,\n"+
		"            COALESCE(a.land_code, contract_junction_land(st_pointonsurface(a.geom::geometry)::geometry(Point,4326)::geography)) AS land_code,\n"+
		"            a.site_key\n"+
		"           FROM autobahn a\n"+
		"          WHERE NOT "+autobahnOutOfForce("a.p ->> 'future'", autobahnStarts("a", "a.p ->> 'startTimestamp'", "(a.p -> 'description')"), autobahnPeriodHolds("a", "a.p -> 'description'", "$2::timestamptz"), "$2::timestamptz")+"\n",
	datexBranchEnd, "            e.confidentiality,\n            e.land_code,\n            NULL::text AS site_key\n"+
		"           FROM road_events e\n          WHERE (e.valid_windows IS NULL OR e.valid_windows @> $2) AND e.deleted_at IS NULL AND "+notOperators("e")+"\n",
	landPerEvent, "LEFT JOIN LATERAL ( SELECT b.land_code AS code) land ON true",
	eventSourceRefs, "    b.site_key,\n"+eventSourceRefs,
	messageWorksKind, "                    WHEN "+recommended+" THEN 'recommendation'::text\n"+messageWorksKind,
).Replace(withOperatorSites(relTrafficEvent))

// The fragments of relTrafficEvent the stored Land and the site key
// replace, each once.
const (
	autobahnCarriesLand = "            e.raw_hash,\n"
	autobahnBranchEnd   = "            NULL::text AS confidentiality\n           FROM autobahn a\n"
	datexBranchEnd      = "            e.confidentiality\n           FROM road_events e\n          WHERE e.deleted_at IS NULL AND e.feed_key <> '" + autobahnFamily + "'\n"
	landPerEvent        = "LEFT JOIN LATERAL ( SELECT contract_junction_land(b.location::geography) AS code) land ON true"
	eventSourceRefs     = "    ARRAY[b.source_ref] AS source_refs,\n"
	messageWorksKind    = "                    WHEN e.event_type ~* '(maintenance|roadworks|construction)'::text THEN 'roadworks'::text\n"
)

// rulesPerRow is a relation's match of the source rules for each of its
// rows, by the source in col.
func rulesPerRow(col string) string {
	return `LEFT JOIN LATERAL ( SELECT k_1.priority,
            k_1.pattern,
            k_1.excluded,
            k_1.audience,
            k_1.display_class,
            k_1.terms_gate,
            k_1.hold_reason,
            k_1.origin_restriction
           FROM contract_source_rules k_1
          WHERE ` + col + ` ~ k_1.pattern
          ORDER BY k_1.priority
         LIMIT 1) k ON true`
}

// rulesOfFamilies is the same match read once for the families of $1, one
// row per family a rule matches, joined to each row by the source in col (a
// family no rule matches finds no row and reads as one with no rule). It is
// one relation joined once, not a lookup per row: read as one object of the
// families' rules and looked up per row, each branch of a union under it
// (each partition of a motorway's sweep, the city works) read the families'
// rules again for itself, and each row looked its source up in that object,
// a quarter of a list of the situations near a point (prod, 2026-12-15).
func rulesOfFamilies(col string) string {
	return `LEFT JOIN ( SELECT u.f, k_1.excluded, k_1.audience, k_1.display_class, k_1.origin_restriction
           FROM ( SELECT DISTINCT f FROM unnest($1::text[]) f WHERE ` + matchedOr("f") + `) u
           JOIN LATERAL ( SELECT k_2.excluded, k_2.audience, k_2.display_class, k_2.origin_restriction
                 FROM contract_source_rules k_2
                WHERE u.f ~ k_2.pattern
                ORDER BY k_2.priority
               LIMIT 1) k_1 ON true) k ON k.f = ` + col
}

// nationalInForce are the road situations of the families in force at $2.
const nationalInForce = `e.source_ref = any($1) and ` + eventPermitted + `
  and e.withdrawn_at is null and e.valid_from <= $2 and (e.valid_to is null or e.valid_to > $2)`

// National reads one domain's part of the national picture from the given
// families at now (features.National); fuelWindow is how young a price must
// be to count. A domain with no part reads nothing.
//
// With WithKeeper, the rows come from the domain's kept read for the
// families and the window while it holds one, as of its own read (ReadAt).
func (s *Store) National(ctx context.Context, domain string, families []string, now time.Time, fuelWindow time.Duration) (national.Read, error) {
	sql, ok := nationalSQL[domain]
	if !ok {
		return national.Read{}, nil
	}
	read := func(ctx context.Context, now time.Time) ([]national.Row, error) {
		return s.nationalAt(ctx, domain, sql, families, now, fuelWindow)
	}
	if r, ok := s.keptNational(ctx, domain, families, fuelWindow, read); ok {
		return r, nil
	}
	rows, err := liveOnce(ctx, s, "national", []any{domain, int(fuelWindow.Seconds()), familiesKey(families)}, func(ctx context.Context) ([]national.Row, error) { return read(ctx, now) })
	return national.Read{Rows: slices.Clone(rows)}, err
}

// nationalAt reads one domain's rows (its statement sql) at now.
func (s *Store) nationalAt(ctx context.Context, domain string, sql stmt, families []string, now time.Time, fuelWindow time.Duration) ([]national.Row, error) {
	args := []any{families, now}
	switch domain {
	case "energy":
		args = append(args, int(fuelWindow.Seconds()))
	case "roads":
		args = append(args, answers.Current().Reading(answers.ReadNational))
	case "weather":
		args = append(args, s.sourceNames())
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]national.Row, error) {
		rows, _ := run(ctx, tx, sql, args...)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (national.Row, error) {
			var v national.Row
			dest := []any{&v.Section, &v.Key, &v.Name, &v.Family, &v.N, &v.M, &v.Low, &v.Mid}
			if domain == "transit" {
				// the transit rows carry a city's place slug (nationalSQL)
				dest = append(dest, &v.Slug)
			}
			if domain == "accessibility" {
				dest = append(dest, &v.Lists)
			}
			err := r.Scan(dest...)
			if domain == "accessibility" && v.M != nil && *v.M > 0 {
				// the stations are counted as the timetable's stops
				v.Lists = append(v.Lists, transit.InterchangeFamily)
			}
			return v, err
		})
	})
}
