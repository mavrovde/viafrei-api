//go:build integration

package store

import (
	"strconv"
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/parking"
)

// The frozen view statements of the parking reads (legacyReads).

const legacyParkingHere = `with here as (select st_setsrid(st_makepoint($2::float8, $1::float8), 4326)::geography g)`

func legacyParkingWhere(q parking.Query) (where, order string) {
	filters := `($7::text is null or f.stored_kind = $7) and ($8::text[] is null or f.amenities @> $8)`
	if q.Road == "" {
		return `$9 = '' and st_dwithin(f.location::geography, here.g, $5) and ` + filters, `8, f.facility_id`
	}
	// Since #562 a road's sites are those of the SID's static offer too, which
	// carry a position and no road: the corridor alone finds them.
	return `$5::float8 >= 0 and (f.facility_id like 'p:%' or f.facility_id like 'sid:%') and (f.road_ref = $9 or exists (
    select 1 from st_dumppoints($10::text::geometry) d
    where st_dwithin(f.location::geography, d.geom::geography, ` + strconv.Itoa(parking.CorridorM) + `))) and ` + filters, `f.name nulls last, f.facility_id`
}

func legacyShiftParams(where string) string {
	return strings.NewReplacer("$10", "$12", "$7", "$8", "$8", "$9", "$9", "$10").Replace(where)
}

func legacyParkingDistance(q parking.Query) string {
	if q.Road != "" {
		return `0`
	}
	return `round(st_distance(f.location::geography, here.g))::int`
}

// legacyParkingKind is a site's kind since a stored car_park is a garage
// (#226 C): the view's kind, else garage where the site's own row (the
// facility table its id names) states car_park.
const legacyParkingKind = `case when (select x.kind from (
    select 'p:' || id facility_id, kind from parking_facilities union all
    select 'bysa:' || id, kind from parking_facilities_bysa union all
    select 'odbl:' || id, kind from parking_facilities_odbl union all
    select 'sid:' || id, kind from parking_facilities_sid) x where x.facility_id = f.facility_id) = 'car_park'
  then 'garage' else f.parking_kind end`

// legacyParkingTwinFacts are what the twin rule and the share-alike split
// read of a site, which the view does not carry: its own row's stored kind
// and publisher's id (the facility table its id names), whether that table
// is a share-alike one, and whether its reading has outlived three of its
// family's cadences (the view's stale bound; 1800 s when it states none).
const legacyParkingTwinFacts = `(select x.kind from (
    select 'p:' || id facility_id, kind, external_id from parking_facilities union all
    select 'bysa:' || id, kind, external_id from parking_facilities_bysa union all
    select 'odbl:' || id, kind, external_id from parking_facilities_odbl union all
    select 'sid:' || id, kind, external_id from parking_facilities_sid) x where x.facility_id = f.facility_id),
       (select x.external_id from (
    select 'p:' || id facility_id, external_id from parking_facilities union all
    select 'bysa:' || id, external_id from parking_facilities_bysa union all
    select 'odbl:' || id, external_id from parking_facilities_odbl union all
    select 'sid:' || id, external_id from parking_facilities_sid) x where x.facility_id = f.facility_id),
       f.facility_id like 'bysa:%' or f.facility_id like 'odbl:%',
       o.observed_at < $7::timestamptz - make_interval(secs => coalesce((select s.stale_after_s from contract.source s where s.source_ref = o.source_ref), 1800)),
       (select x.road from (
    select 'p:' || id facility_id, road from parking_facilities union all
    select 'bysa:' || id, road from parking_facilities_bysa union all
    select 'odbl:' || id, road from parking_facilities_odbl) x where x.facility_id = f.facility_id),
       (select nullif(greatest(x.capacity_truck, 0), 0) from (
    select 'p:' || id facility_id, capacity_truck from parking_facilities union all
    select 'bysa:' || id, capacity_truck from parking_facilities_bysa union all
    select 'odbl:' || id, capacity_truck from parking_facilities_odbl union all
    select 'sid:' || id, capacity_truck from parking_facilities_sid) x where x.facility_id = f.facility_id)`

// legacyParkingStated are the facts the view never had (parkingStated), each
// read from the facility's own row.
func legacyParkingStated() string {
	columns := strings.Split(strings.ReplaceAll(parkingStated, "w.", "x."), ", ")
	for i, c := range columns {
		columns[i] = `(select y.v from (
    select 'p:' || x.id facility_id, ` + c + ` v from parking_facilities x union all
    select 'bysa:' || x.id, ` + c + ` from parking_facilities_bysa x union all
    select 'odbl:' || x.id, ` + c + ` from parking_facilities_odbl x union all
    select 'sid:' || x.id, null from parking_facilities_sid x) y where y.facility_id = f.facility_id)`
	}
	return strings.Join(columns, ",\n       ")
}

// legacyParkingReading keeps a report o of the view as a site's reading
// since the newest-reading rule (#226 D): its own tick row (the tick table
// its id names, at its instant and family) is one of the two days up to
// the request's instant that says something, parkingReading over that row.
var legacyParkingReading = `(exists (select 1 from parking_occupancy t where o.facility_id = 'p:' || t.facility_id
            and t.observed_at = o.observed_at and t.source_feed = o.source_ref and ` + parkingReading("t", "$7::timestamptz") + `)
       or exists (select 1 from parking_occupancy_odbl t where o.facility_id = 'odbl:' || t.facility_id
            and t.observed_at = o.observed_at and t.source_feed = o.source_ref and ` + parkingReading("t", "$7::timestamptz") + `)
       or exists (select 1 from parking_occupancy_sid t where o.facility_id in ('sid:' || t.facility_id, 'p:' || t.facility_id)
            and t.observed_at = o.observed_at and t.source_feed = o.source_ref and ` + parkingReading("t", "$7::timestamptz") + `))`

// legacyOccupancy is the view's reports as the parking read reads them
// since the SID's reports attach to the facility they name
// (viafrei-web#54): the view keys every SID report 'sid:', and the SID's
// reports name a site of the national lorry-parking table as often as one
// of its own static offer (one id sequence, so one site), so each SID
// report is read under the 'p:' id too; a 'p:' site without such a report
// reads none of them.
const legacyOccupancy = `(select o.facility_id, o.observed_at, o.free_spaces, o.total_spaces, o.occupancy_status, o.source_ref,
         o.display_class, o.audience, o.confidentiality, o.terms_gate, o.hold_reason
    from contract.occupancy_observation o
  union all
  select 'p:' || substr(o.facility_id, 5), o.observed_at, o.free_spaces, o.total_spaces, o.occupancy_status, o.source_ref,
         o.display_class, o.audience, o.confidentiality, o.terms_gate, o.hold_reason
    from contract.occupancy_observation o where o.facility_id like 'sid:%')`

// legacyParkingPercent is the percentage of a site's reading o, which the
// view does not carry (api#111 A1): its own tick row's (the tick table its
// id names, at its instant and family), as published. The SID's reports
// are read under the id of the site they name, as legacyOccupancy reads
// them.
const legacyParkingPercent = `(select t.occupancy_pct::float8 from (
    select 'p:' || facility_id facility_id, observed_at, source_feed, occupancy_pct from parking_occupancy union all
    select 'odbl:' || facility_id, observed_at, source_feed, occupancy_pct from parking_occupancy_odbl union all
    select 'sid:' || facility_id, observed_at, source_feed, occupancy_pct from parking_occupancy_sid union all
    select 'p:' || facility_id, observed_at, source_feed, occupancy_pct from parking_occupancy_sid) t
   where t.facility_id = f.facility_id and t.observed_at = o.observed_at and t.source_feed = o.source_ref
   order by t.occupancy_pct nulls last limit 1)`

func legacyParking(road bool) (next, list string) {
	q := parking.Query{}
	if road {
		q.Road = "road"
	}
	where, order := legacyParkingWhere(q)
	// The withheld families, each read's last parameter (after a road
	// read's line): the next report reads none of their reports, and a
	// free-space filter keeps no site whose report is theirs.
	nw, lw := "$10", "$12"
	if road {
		nw, lw = "$11", "$13"
	}
	next = legacyParkingHere + `
select min(nx.next_at)
from contract.parking_facility f
cross join here
cross join lateral (
  select min(o.observed_at) next_at
  from ` + legacyOccupancy + ` o
  where o.facility_id = f.facility_id and o.source_ref = any($4::text[]) and o.observed_at > $6 and o.source_ref <> all(` + nw + `::text[]) and ` + held("o") + `) nx
where f.withdrawn_at is null
  and f.source_ref = any($3::text[])
  and ` + held("f") + `
  and ` + where
	list = legacyParkingHere + `
select f.facility_id, f.source_ref, f.name, f.operator_name, ` + legacyParkingKind + `,
       st_y(f.location), st_x(f.location),
       ` + legacyParkingDistance(q) + `,
       o.free_spaces, o.total_spaces, o.occupancy_status, o.observed_at, o.source_ref,
       f.amenities, f.amenities_absent, ` + legacyParkingTwinFacts + `,
       ` + legacyParkingPercent + `, null::timestamptz, ` + legacyParkingStated() + `
from contract.parking_facility f
cross join here
left join lateral (
  select free_spaces, total_spaces, occupancy_status, observed_at, source_ref
  from ` + legacyOccupancy + ` o
  where o.facility_id = f.facility_id and o.source_ref = any($4::text[]) and o.observed_at <= $7 and ` + held("o") + `
    and ` + legacyParkingReading + `
  order by o.observed_at desc
  limit 1) o on true
where f.withdrawn_at is null
  and f.source_ref = any($3::text[])
  and ` + held("f") + `
  and ` + legacyShiftParams(where) + `
  and ($6::int <= 0 or (o.source_ref <> all(` + lw + `::text[]) and o.free_spaces >= $6 and (
        select s.stale_after_s is null or o.observed_at >= $7::timestamptz - make_interval(secs => s.stale_after_s)
        from contract.source s where s.source_ref = o.source_ref)))
order by ` + order + `
limit $11`
	return next, list
}

func init() {
	legacyReads["api_parking_next_near"], legacyReads["api_parking_near"] = legacyParking(false)
	legacyReads["api_parking_next_road"], legacyReads["api_parking_road"] = legacyParking(true)
	// The position read split by licence: the view's rows of the tables of
	// no share-alike licence, and of the share-alike ones.
	next, list := legacyParking(false)
	split := func(cond string) string {
		i := strings.LastIndex(list, "\norder by ")
		return list[:i] + "\n  and " + cond + list[i:]
	}
	own, shared := `not (f.facility_id like 'bysa:%' or f.facility_id like 'odbl:%')`, `(f.facility_id like 'bysa:%' or f.facility_id like 'odbl:%')`
	legacyReads["api_parking_near_own"] = split(own)
	legacyReads["api_parking_near_share_alike"] = split(shared)
	// The next report's read, split the same way: the condition ends it.
	legacyReads["api_parking_next_near_own"] = next + "\n  and " + own
	legacyReads["api_parking_next_near_share_alike"] = next + "\n  and " + shared
}
