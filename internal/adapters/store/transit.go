package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// The public-transport repositories (anti-corruption layer).

// stationByID reads one station: $1 the id, $2 the families. A station
// stored with no position is placed at 0,0 nowhere: the board names it. It
// reads the station's family too, the stops the platform's departure board
// reads (stationFamily).
var stationByID = namedOpaque("api_station_by_id", stationByIDSQL, "text", "text[]")

var stationByIDSQL = `
select s.stop_place_id, s.name, coalesce(st_y(s.location), 0), coalesce(st_x(s.location), 0), s.national_stop_code,
       s.region_code, coalesce(s.modes, '{}'), s.source_ref,
       array(select f.id from (` + stationFamily("s.stop_place_id") + `) f(id) where f.id <> s.stop_place_id order by f.id)
from (` + relStopPlace + `) s
where s.stop_place_id = $1 and s.withdrawn_at is null and s.source_ref = any($2) and ` + permitted("s")

// stationFamily is the family of the station of the id id (an SQL
// expression), as the platform's board
// reads it: the station a stop belongs to is the first three parts of its
// DHID (country, district, station), of its own id or else its parent's,
// else its parent, else itself, so the platforms DELFI files under a
// station's DHID with no parent named (most of them: München Marienplatz's
// platforms, Stuttgart's Stadtbahn platforms) are the station's, and a
// parent of a suffixed id (de:09162:2_G) is the station de:09162:2. Its
// members are the station, the stops naming it as their parent and those
// whose id continues it after a colon or an underscore, each in an arm of
// its own, so each is a range of one index. The stops of the station's feed,
// by id, once each.
func stationFamily(id string) string {
	return `
select (k.feed || ':') || m.id from (
  select r.feed, coalesce(substring(r.own from '` + dhidStation + `'),
                          (select coalesce(substring(x.id from '` + dhidStation + `'), substring(x.parent_id from '` + dhidStation + `'), x.parent_id, x.id)
                             from stops x where x.gtfs_feed_key = r.feed and x.id = r.own and x.deleted_at is null), r.own) root
  from (select case when ` + id + ` ~ '^[0-9]+:' then split_part(` + id + `, ':', 1)::smallint end feed,
               substr(` + id + `, strpos(` + id + `, ':') + 1) own) r) k
cross join lateral (
  select m.id from stops m where m.gtfs_feed_key = k.feed and m.deleted_at is null and m.id = k.root
  union
  select m.id from stops m where m.gtfs_feed_key = k.feed and m.deleted_at is null and m.parent_id = k.root
  union
  select m.id from stops m where m.gtfs_feed_key = k.feed and m.deleted_at is null and m.id ~>=~ (k.root || ':') and m.id ~<~ (k.root || ';')
  union
  select m.id from stops m where m.gtfs_feed_key = k.feed and m.deleted_at is null and m.id ~>=~ (k.root || '_') and m.id ~<~ (k.root || '` + "`" + `')) m
order by m.id`
}

// stationFamilyUnordered is stationFamily with its ids in no order, for a
// read that only joins them.
func stationFamilyUnordered(id string) string {
	return replaceOnce(stationFamily(id), "\norder by m.id", "")
}

// dhidStation is the station part of a DHID: country, district, station;
// it stops at an underscore, so de:09162:2_G is de:09162:2.
const dhidStation = `^([a-z]{2}:[0-9]{5,8}:[^:_]+)`

// Station reads the station with this id (features.Transit).
func (s *Store) Station(ctx context.Context, id string, families []string) (transit.Station, error) {
	out, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (transit.Station, error) {
		v, err := scanStation(runRow(ctx, tx, stationByID, id, families).Scan)
		if errors.Is(err, pgx.ErrNoRows) {
			// No such station is an answer, not a failure of storage.
			return transit.Station{}, nil
		}
		return v, err
	})
	if err == nil && out.ID == "" {
		err = transit.ErrNotFound
	}
	return out, err
}

// scanStation reads a row of stationByIDSQL, after the columns before.
func scanStation(scan func(...any) error, before ...any) (transit.Station, error) {
	var (
		v      transit.Station
		modes  []string
		points []string
	)
	err := scan(append(before, &v.ID, &v.Name, &v.Location.Lat, &v.Location.Lon, &v.NationalCode, &v.RegionCode, &modes, &v.Family, &points)...)
	v.StopIDs, v.Modes = transit.FamilyOf(v.ID, points), transit.MapModes(modes)
	return v, err
}

// stationsPage reads the stations of the given families that answer a
// search: $1 families; $2, $3 the position's latitude and longitude, both
// null for none; $4 the folded text, empty for none; $5 the radius; $6 the
// limit; $7 a station code, empty for none; $8 railway stations only; $9 an
// official region key the district code starts with, empty for any (a
// station with no district then left out); $10 the main-station spellings of
// the text (stationSpellingsOf), empty for none; $11, $12 the operators'
// forms of the text and those spellings (transit.OperatorForms). A station
// stored with no position is left out: an answer places every station it
// lists. The folded
// text holds letters and digits only, so it carries no LIKE wildcard.
//
// Each search shape (which of position, text, code, railway and region it
// asks) is a statement of its own, holding only its own filters, so each
// settles on a generic plan that fits it: one statement with every filter
// optional ran past 15 s on prod under its generic plan, where the asked
// plan took 7 ms. Every shape takes all twelve parameters (the unused ones in
// a CTE the planner drops), so a caller sends the same arguments to each.
//
// Each shape has a twin of the same text over the stops' stored search fold
// (stationsPageFolded, foldedStops), read where the database carries it.
var stationsPage, stationsPageFolded = func() (map[stationShape]stmt, map[stationShape]stmt) {
	out, folded := map[stationShape]stmt{}, map[stationShape]stmt{}
	for m := range stationShape(1 << 5) {
		where := ""
		staged := m&shapeText != 0 && m&shapeNear == 0
		if m&shapeText != 0 && !staged {
			where += "\n  and " + searchWords.holds()
		}
		if m&shapeNear != 0 {
			where += "\n  and st_dwithin(s.location::geography, here.g, $5::double precision)"
		}
		if m&shapeCode != 0 {
			where += "\n  and (s.eva_no = $7::text or s.national_stop_code = $7::text)" + stationsOfCode
		}
		if m&shapeRailway != 0 {
			// The stops an open DB record with an EVA number names are
			// narrowed to first (railwayStops), before each stop's modes
			// and DB record are read: a railway search near a position
			// read them for every stop in its radius (8 993 within 20 km of
			// Berlin, 152 of them railway stations: 287 ms, 72 949 buffers
			// on prod, 2026-12-10). A search no index narrows has it from
			// unnarrowedPage. A code search with no position is narrowed
			// by its code (stationsOfCode) alone: tested on each stop, the
			// list made the generic plan read every stop with no position
			// (code 8000261 as a railway station: 256 ms, 27 045 buffers on
			// prod, 2026-12-17; 9 ms, 1 982 buffers without it), and a text
			// and code read it for nothing (28 ms to 9 ms). Near a
			// position the radius is read first and the list still pays
			// (13 ms with it, 31 ms without).
			if m&(shapeText|shapeNear) != 0 && (m&shapeCode == 0 || m&shapeText == 0) {
				where += railwayStopsFirst
			}
			where += "\n  and s.eva_no is not null"
		}
		// A search over stationKeys (a text, or one no index narrows,
		// unnarrowedPage) tests the district key before it looks the region
		// up: the same stops, the region read only for those in the area.
		overKeys := m&shapeText != 0 || m&(shapeNear|shapeCode) == 0
		if m&shapeArea != 0 && !overKeys {
			where += "\n  and s.region_code like $9::text || '%'"
		}
		// The district key's prefix is sent as the pattern operators' range
		// as well: a LIKE with a parameter is no index range, and the range
		// reads the region's stops from stops_contract_area_key
		// (viafrei-database 0380) where every stop was read (a Kreis with
		// no position: 426-512 ms, 31 694 buffers on prod, 2026-12-17). The
		// LIKE still decides.
		if m&shapeArea != 0 && overKeys {
			where += "\n  and s.area_key ~>=~ $9::text and s.area_key ~<~ ($9::text || chr(1114111)) and s.area_key like $9::text || '%' and s.region_code is not null"
		}
		body := `
select s.stop_place_id, s.name, st_y(s.location) lat, st_x(s.location) lon, s.national_stop_code, s.region_code,
       coalesce(s.modes, '{}') modes, s.source_ref,
       case when here.g is null then null else round(st_distance(s.location::geography, here.g))::int end dist,
       s.placement_source_ref, s.eva_no, s.eva_numbers, s.register_name, s.register_ref
from (` + relStopPlace + `) s, here
where s.withdrawn_at is null
  and s.location is not null
  and s.source_ref = any($1::text[])
  and ` + permitted("s") + where + `
order by dist, s.name, s.stop_place_id
limit $6::bigint`
		if m&shapeNear != 0 {
			// A search near a position reads its page's keys first
			// (keysPage), each station's modes, DB record and placement
			// only for the page: the radius probed them for every stop in
			// it before the sort kept the page (9 643 stops within 20 km
			// of Berlin: 414 ms, 120 ms keyed; 5 km of München: 63 ms,
			// 28 ms; prod, 2026-12-17). A code alone narrows to a few
			// stops, where keying first gains nothing (237-257 ms either
			// way).
			body = `,` + keysPage(where, m&(shapeCode|shapeRailway) != 0, true)
			if m == shapeNear {
				body = `,` + nearestPage(where)
			}
		}
		if m&(shapeText|shapeNear|shapeCode) == 0 {
			body = `,` + unnarrowedPage(where, m&shapeRailway != 0)
		}
		if m&shapeText != 0 {
			// A text search reads its stations by key first (keyed), and
			// the rest of each station only for the page's own rows.
			keysOf := func(match, cols string) string {
				return `
select s.stop_place_id, s.name,
       case when here.g is null then null else round(st_distance(s.location::geography, here.g))::int end dist` + cols + `
from (` + stationKeys(m&(shapeCode|shapeRailway) != 0) + `) s, here
where s.withdrawn_at is null
  and s.location is not null
  and s.source_ref = any($1::text[])
  and ` + permitted("s") + match + where + `
order by dist, s.name, s.stop_place_id`
			}
			if staged {
				body = `,` + namedPage(keysOf, searchWords, "$6")
			} else {
				body = `,` + keyed("page", keysOf("", ""), "$6") + `
` + keyedPage("page", "k.dist, k.name", stationTies("p"), "$6")
			}
		}
		text := `
with args as (select $1::text[], $2::double precision, $3::double precision, $4::text, $5::double precision, $6::bigint, $7::text, $8::boolean, $9::text, $10::text[], $11::text[], $12::text[]),
here as (
  select case when $2::double precision is null then null
              else st_setsrid(st_makepoint($3::double precision, $2::double precision), 4326)::geography end g)` + body
		types := []string{"text[]", "double precision", "double precision", "text", "double precision", "bigint", "text", "boolean", "text", "text[]", "text[]", "text[]"}
		out[m] = namedOpaque(fmt.Sprintf("api_stations_page_%02d", m), text, types...)
		folded[m] = namedOpaque(fmt.Sprintf("api_stations_page_%02d_folded", m), foldedStops(text), types...)
	}
	return out, folded
}()

// unnarrowedPage is the page of a search that no index narrows (no text,
// position or code: every station, or the railway stations, or those of a
// region), the filters where over stationKeys: the page's keys are read
// from the stops and their feeds alone, in the page's own order, and the
// rest of each station (relStopPlace: its modes, DB record, placement) only
// for those keys. Over relStopPlace whole, the transit modes and the DB
// record were probed for every stop before the sort kept the page: about
// 540 000 probes of each on prod. The order is the one pick reads in, so
// the rows are the same.
//
// A railway search (withDB) is narrowed first to the stops an open DB
// record with an EVA number names (railwayStops): the DB record the
// filter then reads is probed for those alone, not for every stop.
func unnarrowedPage(where string, withDB bool) string {
	if withDB {
		where = railwayStops + where
	}
	return keysPage(where, withDB, false)
}

// keysPage is the page of the stations stationKeys holds under the filters
// where (the DB record read where withDB), by distance, name and id: the
// page's keys first, the rest of each station (relStopPlace) only for them.
// stationKeys holds relStopPlace's rows, keyed by stop_place_id, so the
// rows are those relStopPlace filtered and ordered whole would answer.
//
// With no position (near false) every distance is null, so the page is
// ordered by name and key alone, the order stops_contract_name_order
// (viafrei-database 0379) holds: the page is read from the index in order,
// where every stop was read and sorted (every station: 775-1049 ms, 25 096
// buffers on prod, 2026-12-17). The rows are the same.
func keysPage(where string, withDB, near bool) string {
	dist, order := "null::int", "s.name, s.stop_place_id"
	if near {
		dist, order = "case when here.g is null then null else round(st_distance(s.location::geography, here.g))::int end", "dist, "+order
	}
	return `
page as (
select s.stop_place_id, s.name,
       ` + dist + ` dist
from (` + stationKeys(withDB) + `) s, here
where s.withdrawn_at is null
  and s.location is not null
  and s.source_ref = any($1::text[])
  and ` + permitted("s") + where + `
order by ` + order + `
limit $6::bigint)
select p.stop_place_id, p.name, st_y(p.location) lat, st_x(p.location) lon, p.national_stop_code, p.region_code,
       coalesce(p.modes, '{}') modes, p.source_ref, k.dist, p.placement_source_ref, p.eva_no, p.eva_numbers,
       p.register_name, p.register_ref
from page k
cross join lateral (select s.stop_place_id, s.name, s.location, s.national_stop_code, s.region_code, s.modes, s.source_ref,
                           s.placement_source_ref, s.eva_no, s.eva_numbers, s.register_name, s.register_ref
                      from (` + relStopPlace + `) s
                     where s.stop_place_id = k.stop_place_id
                     limit 1) p
order by k.dist, k.name, k.stop_place_id`
}

// nearestPage is keysPage for a search by position alone (where its radius),
// read nearest first: reach is the radius cut to the distance the page's
// last station can have, and the page reads only the stops within it. The
// radius alone read, placed and sorted every stop in it for a page of 21
// (9 592 stops within 20 km of Berlin: 132-155 ms, 21 700 buffers; 4 ms, 460
// buffers with the reach; prod, 2026-12-22).
//
// The nearest limit stops are walked in the location index's order, whose
// distance is the sphere's and at most 0.6 % from the spheroid's the page
// states: every station of the page is within the last one's distance and
// 1 %, and 2 metres for the distances rounded to a metre. Within the reach
// the page's own order and ties decide, so its rows are keysPage's. Where
// the radius holds fewer than the limit the walk has met every one of them,
// so the reach ends at the farthest; where it holds none the reach is 0.
//
// The position is read as a value of its own: joined, it is no order the
// index can walk.
//
//nolint:misspell // materialized is the SQL keyword
func nearestPage(where string) string {
	const at = `(select h.g from here h)`
	page := replaceOnce(keysPage(where, false, true), "$5::double precision", "(select r.m from reach r)")
	return strings.ReplaceAll(`
reach as materialized (
  select least($5::double precision, coalesce((
    select max(n.d) * 1.01 + 2
    from (select s.location::geography <-> here.g d
          from (`+stationKeys(false)+`) s
          where s.withdrawn_at is null
            and s.location is not null
            and s.source_ref = any($1::text[])
            and `+permitted("s")+where+`
          order by s.location::geography <-> here.g
          limit $6::bigint) n), 0)) m),`+page, "here.g", at)
}

// railwayStops narrows a railway search to the stops an open DB record
// with an EVA number names: a stop whose DB record (stationKeys' eva_no)
// carries one is among them. The narrowing may hold more; the filter
// s.eva_no is not null still decides.
const railwayStops = `
  and s.origin_key in (select x.ifopt from db_stations x where x.eva_no is not null and x.closed_at is null)`

// railwayStopsFirst is railwayStops as a test of each stop where it is
// read: the list of the DB records' stops hashed once, each stop looked up
// in it. Left a semi-join, it was planned after each stop's modes and DB
// record (the planner counts one stop where a radius holds thousands).
const railwayStopsFirst = `
  and (s.origin_key in (select x.ifopt from db_stations x where x.eva_no is not null and x.closed_at is null)) is true`

// spellingsOf are the main-station spellings of a text, none as an empty
// list (a statement parameter is never null).
func spellingsOf(text string) []string {
	if sp := transit.MainStationSpellings(text); sp != nil {
		return sp
	}
	return []string{}
}

// stationSpellingsOf are the spellings a station search reads beside its
// text: the main station's (spellingsOf), and the text's river form with
// its own main-station spellings, where it joins a town to its river
// ("Frankfurt am Main" finds "Frankfurt (Main) Hbf", "Frankfurt am Main
// Hauptbahnhof" finds it too), each without the letters of an operator the
// text starts with as well ("S München Ost" finds "München Ost").
func stationSpellingsOf(text string) []string {
	sp := spellingsOf(text)
	add := func(form string) {
		for _, v := range append([]string{transit.Fold(form)}, spellingsOf(form)...) {
			if !slices.Contains(sp, v) {
				sp = append(sp, v)
			}
		}
	}
	bare := transit.WithoutOperator(text)
	if bare != text {
		add(bare)
	}
	if r := transit.RiverForm(bare); r != "" {
		add(r)
	}
	return sp
}

// keyed is the CTE name: the keys (stop_place_id, name, dist) the ordered
// select sel reads, without the stops of another station, in sel's order,
// limit at most: DELFI files most platforms under the station's DHID with
// no parent named, so each read as a station of its own ("Marienplatz"
// listed each platform of München's and Stuttgart's Marienplatz), where the
// platform's name search answers the station once. A stop is another
// station's when the stop its DHID names is a station (stationFamily), or,
// where that DHID is no stop of its own (de:09161:505, only its platforms
// :0:1 and :0:2 are stops), when a platform under the DHID with a lower id
// stands for it.
//
// That lowest-id platform stands for the station even where it fails the
// search's own filters (another family, outside the area): the family it
// names is the station's either way.
//
// The stops are left out before the limit, so the page is never short, and
// on the keys alone (stationKeys): a station's modes, DB record and
// placement are read for the page's rows only (keyedPage). Reading them for
// every stop that held "strasse" (71 924 on prod) took 8 s, and leaving the
// stops out after a page was read left it short where the page was one
// station's platforms ("hauptbahnhof" at 61 lost six stations, 2026-11-24).
//
// The limit keeps every key that shares its distance and name with one
// within it (rank, not row_number): keyedPage orders the stops of one name
// by what only their full rows say (stationTies), so the one a person
// means reaches the page even where its id sorts it past the limit. Those
// keys are this CTE's alone: keyedPage cuts the page at exactly the limit,
// in a total order (id last). Ordering the keys here by stationTies would
// read the DB record and the calls of every key the text finds, which is
// what keyed is there to avoid.
func keyed(name, sel, limit string) string {
	return `
` + name + ` as (select w.stop_place_id, w.name, w.dist from (
  select k.stop_place_id, k.name, k.dist, rank() over (order by k.dist, k.name) r from (` + sel + `
offset 0) k
  where ` + ownStation("k.stop_place_id") + `) w
where w.r <= ` + limit + `::bigint)`
}

// stationTies orders the stops of one name a text search finds (alias a,
// a row of relStopPlace) as the platform's stop resolver weighs them: the
// one carrying an EVA number first, so DB's station is never outranked by
// a same-named stop of the timetable without one ("Frankfurt (Main)
// Hauptbahnhof" is the stop 000010900302 too, which has none); then one
// whose family has a call (stationServed), as the resolver offers no
// family without stop times ("Leipzig, Hauptbahnhof (Tram/Bus)" is also
// 000001300091, with none, beside the family de:14713:13000 the boards
// read); then one filed under a DHID, the national stop code the resolver
// keys a family by; then by id. Each key sorts false before true.
func stationTies(a string) string {
	return `(` + a + `.eva_no is null), not ` + stationServed(a+".stop_place_id") + `, (` + a + `.national_stop_code is null)`
}

// stationServed is whether a call of a live trip is planned at a stop of
// the family of the station id (stationFamily), as the platform's stop
// resolver's familyHasTimes reads it: one index probe a member, up to the
// first that has one. Each member's calls, and each call's trip, are read on
// their own (the offset): joined, the planner may count thousands of members
// where there are a handful, and read every call of the timetable for them.
func stationServed(id string) string {
	return `exists (
    select 1 from (` + stationFamily(id) + `) sf(id)
      cross join lateral (select 1 from stop_times sst
        where sst.gtfs_feed_key = split_part(sf.id, ':', 1)::smallint and sst.stop_id = substr(sf.id, strpos(sf.id, ':') + 1) and sst.deleted_at is null
          and exists (select 1 from trips stt where stt.gtfs_feed_key = sst.gtfs_feed_key and stt.id = sst.trip_id and stt.deleted_at is null offset 0)
        limit 1) c)`
}

// keyedPage answers the stations of the keys of the CTE name, in the order
// order, then ties (stationTies), then id, limit at most, each read by its key.
func keyedPage(name, order, ties, limit string) string {
	return `select p.stop_place_id, p.name, st_y(p.location) lat, st_x(p.location) lon, p.national_stop_code, p.region_code,
       coalesce(p.modes, '{}') modes, p.source_ref, k.dist, p.placement_source_ref, p.eva_no, p.eva_numbers,
       p.register_name, p.register_ref
from ` + name + ` k
cross join lateral (select s.stop_place_id, s.name, s.location, s.national_stop_code, s.region_code, s.modes, s.source_ref,
                           s.placement_source_ref, s.eva_no, s.eva_numbers, s.register_name, s.register_ref
                      from (` + relStopPlace + `) s
                     where s.stop_place_id = k.stop_place_id
                     limit 1) p
order by ` + order + `, ` + ties + `, k.stop_place_id
limit ` + limit + `::bigint`
}

// stationKeys are the stop places of relStopPlace with only the columns a
// search filters and orders on, read from the stops and their feeds alone
// (the DB record too where the search asks a code or a railway station):
// the same rows, keyed by stop_place_id. Its area_key is the district key
// the region_code is read under, where there is one: a search tests it
// before it looks the region up ("strasse" in 11000 looked up 79 601).
func stationKeys(withDB bool) string {
	eva, db := "null::text", ""
	if withDB {
		eva = "d.eva_no"
		db = `
     LEFT JOIN LATERAL ( SELECT x.eva_no
           FROM db_stations x
          WHERE x.ifopt = s.id AND x.closed_at IS NULL
          ORDER BY (x.source_id = 'db_stada'::text) DESC, x.station_no
         LIMIT 1) d ON true`
	}
	return `
 SELECT (s.gtfs_feed_key || ':'::text) || s.id AS stop_place_id,
    s.id AS origin_key,
    s.name,
    s.geom::geometry(Point,4326) AS location,
        CASE
            WHEN s.id ~ '^[a-z]{2}:[0-9]{5}:'::text THEN (((split_part(s.id, ':'::text, 1) || ':'::text) || split_part(s.id, ':'::text, 2)) || ':'::text) || split_part(s.id, ':'::text, 3)
            ELSE NULL::text
        END AS national_stop_code,
    ( SELECT a.ags
           FROM ags_regions a
          WHERE a.ags = split_part(s.id, ':'::text, 2)) AS region_code,
    split_part(s.id, ':'::text, 2) AS area_key,
    contract_search_fold(s.name) AS search_fold,
    f.source_feed AS source_ref,
    NULL::timestamp with time zone AS withdrawn_at,
    'open'::text AS display_class,
    'public'::text AS audience,
    ` + eva + ` AS eva_no
   FROM stops s
     JOIN feeds f ON f.gtfs_feed_key = s.gtfs_feed_key` + db + `
  WHERE s.deleted_at IS NULL AND s.geom IS NOT NULL AND s.name IS NOT NULL AND (s.location_type = 1 OR COALESCE(s.location_type::integer, 0) = 0 AND s.parent_id IS NULL)`
}

// ownStation is whether the stop place id names a station of its own, no
// stop of another station (collapsed), by the stops' key and id range.
func ownStation(id string) string {
	feed := "(case when " + id + " ~ '^[0-9]+:' then split_part(" + id + ", ':', 1)::smallint end)"
	own := "substr(" + id + ", strpos(" + id + ", ':') + 1)"
	root := "substring(" + own + " from '" + dhidStation + "')"
	return `not exists (
    select 1 from stops r
     where r.gtfs_feed_key = ` + feed + ` and r.id = ` + root + ` and r.id <> ` + own + `
       and r.deleted_at is null and r.geom is not null and r.name is not null
       and (r.location_type = 1 or coalesce(r.location_type::integer, 0) = 0 and r.parent_id is null)
    union all
    select 1 from stops r
     where r.gtfs_feed_key = ` + feed + ` and r.id ~>=~ (` + root + ` || ':') and r.id ~<~ (` + root + ` || ';') and r.id ~<~ ` + own + `
       and r.deleted_at is null and r.geom is not null and r.name is not null
       and coalesce(r.location_type::integer, 0) = 0 and r.parent_id is null)`
}

// stationsOfCode narrows a code search to the stops that can carry the
// code $7 before the station relation is built: the stops whose id starts
// with it (one range of the feed's id index: the stop of that id, and those
// below it, whose national stop code is the id's first three parts), and
// the stop a DB station of that EVA number names. The narrowing may hold
// more; the filter above still decides. The stop's own id (origin_key) is
// narrowed first, over the feeds so the stops' (key, id) index answers it:
// the stop place id is an expression of key and id, which no index reads, so
// that filter alone read every stop (production, 2026-11-24: 270-1,020 ms a
// lookup, 503 at the deadline under load; with the id narrowed 10-44 ms, the
// same rows for eight codes).
const stationsOfCode = `
  and s.origin_key in (
    select s2.id from feeds f2 join stops s2 on s2.gtfs_feed_key = f2.gtfs_feed_key
     where s2.deleted_at is null and s2.id ~>=~ $7::text and s2.id ~<~ ($7::text || ';')
    union all
    select x.ifopt from db_stations x where x.eva_no = $7::text and x.closed_at is null)
  and s.stop_place_id in (
    select (f2.gtfs_feed_key || ':') || s2.id from feeds f2 join stops s2 on s2.gtfs_feed_key = f2.gtfs_feed_key
     where s2.deleted_at is null and s2.id ~>=~ $7::text and s2.id ~<~ ($7::text || ';')
    union all
    select (f3.gtfs_feed_key || ':') || s3.id from db_stations x join feeds f3 on true
      join stops s3 on s3.gtfs_feed_key = f3.gtfs_feed_key and s3.id = x.ifopt
     where x.eva_no = $7::text and x.closed_at is null and s3.deleted_at is null)`

// stationShape is which filters a station search asks.
type stationShape uint8

const (
	shapeNear stationShape = 1 << iota
	shapeText
	shapeCode
	shapeRailway
	shapeArea
)

// shapeOf is the shape of the station search q, whose folded text is text.
func shapeOf(q transit.Query, text string) stationShape {
	var m stationShape
	for bit, on := range map[stationShape]bool{shapeNear: q.At != nil, shapeText: text != "", shapeCode: q.Code != "", shapeRailway: q.Railway, shapeArea: q.Area != ""} {
		if on {
			m |= bit
		}
	}
	return m
}

// Stations reads the stations that answer q (features.Transit), one more
// than the limit, to tell whether more answer.
func (s *Store) Stations(ctx context.Context, q transit.Query, families []string) ([]transit.Station, bool, error) {
	var lat, lon *float64
	if q.At != nil {
		lat, lon = &q.At.Lat, &q.At.Lon
	}
	out, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]transit.Station, error) {
		text := transit.Fold(q.Text)
		shape := shapeOf(q, text)
		page, err := s.pick(ctx, tx, stationsPage[shape], stationsPageFolded[shape])
		if err != nil {
			return nil, err
		}
		spelled := stationSpellingsOf(q.Text)
		forms, prefixes := transit.OperatorForms(append([]string{text}, spelled...))
		rows, _ := run(ctx, tx, page, families, lat, lon, text, q.RadiusM, q.Limit+1, q.Code, q.Railway, q.Area, spelled, forms, prefixes)
		found, err := pgx.CollectRows(rows, stationRow)
		if err == nil && shape&(shapeText|shapeNear|shapeCode) == shapeText {
			// A town's bare name means its main station.
			return withTownLead(ctx, tx, q, families, found)
		}
		return found, err
	})
	if err == nil && len(out) == 0 && q.Code == "" && q.Area == "" {
		out, err = s.stationsInTown(ctx, q, families)
	}
	if err != nil {
		return nil, false, err
	}
	if len(out) > q.Limit {
		return out[:q.Limit], true, nil
	}
	return out, false, nil
}

// stationTownKreise are the districts (Kreise and kreisfreie Städte) a
// station text's town names, as the platform's TOWN_KREISE_SQL reads them,
// in one statement: a district by its name, or a Gemeinde by its name, in
// the district its key starts with, for every run $1 of the text
// (transit.TownRuns); and, flagged not exact, a Gemeinde whose name starts
// with a prefix $2 and a space (transit.TownPrefixes): "Frankfurt" for
// "Frankfurt am Main". Exact rows first; sixty at most. Each row names the
// family whose places named it: the gazetteer's for a Gemeinde, none for a
// district's own name.
var stationTownKreise = namedOpaque("api_station_town_kreise", `
select distinct k.ags, k.run, k.exact, k.via from (
  select a.ags, r.run, true exact, null::text via
    from unnest($1::text[]) r(run)
    join ags_regions a on a.level = 'kreis' and (a.name_norm = r.run or a.name_en_norm = r.run)
  union all
  select left(g.admin_code, 5), g.name_norm, true, g.source_id from gazetteer_places g
   where g.closed_at is null and g.source_id = 'bkg_gvisys' and g.kind = 'city' and g.admin_code ~ '^[0-9]{8}$'
     and g.name_norm = any($1::text[])
  union all
  select left(g.admin_code, 5), p.w, false, g.source_id
    from unnest($2::text[]) p(w)
    join gazetteer_places g on left(g.name_norm, length(p.w) + 1) = p.w || ' '
   where g.closed_at is null and g.source_id = 'bkg_gvisys' and g.kind = 'city' and g.admin_code ~ '^[0-9]{8}$') k
order by k.exact desc, k.ags, k.run, k.via nulls first
limit 60`, "text[]", "text[]")

// stationsInTowns are the stations of the districts $4 whose name holds the
// stop name $2 or a spelling $3 of it (or an operator's form of them, $6 and
// $7), the best fit first (namedPage), the other stations' stops left out
// (collapsed), $5 at most: one statement over every district
// the town named; railwayInTowns the same of the DB stations only, kept
// before the limit so the stops that are none cannot fill it.
var (
	stationsInTowns = stationsInTownsOf("api_stations_in_towns", false)
	railwayInTowns  = stationsInTownsOf("api_stations_in_towns_railway", true)
)

func stationsInTownsOf(name string, railway bool) stmt {
	db := ""
	if railway {
		db = "\n  and s.eva_no is not null"
	}
	keysOf := func(match, cols string) string {
		return `
select s.stop_place_id, s.name, null::integer dist` + cols + `
from (` + stationKeys(railway) + `) s
where s.withdrawn_at is null
  and s.location is not null
  and s.source_ref = any($1::text[])
  and ` + permitted("s") + `
  and left(s.area_key, 5) = any($4::text[]) and s.region_code is not null` + match + db + `
order by s.name, s.stop_place_id`
	}
	return namedOpaque(name, `
with`+namedPage(keysOf, townWords, "$5"), "text[]", "text", "text[]", "text[]", "bigint", "text[]", "text[]")
}

// stationsInTown reads a text no station's name holds as a town and a stop
// in it, as the platform's stop resolver reads "town, stop": the districts
// its town names (stationTownKreise: the exact names where there are any,
// else the Gemeinden its prefix starts), and the stations of those districts
// whose name holds the rest of the text (transit.TownRest). Two statements,
// whatever the text. A station found where a Gemeinde of the gazetteer
// named the town is credited to the gazetteer (TownBy), as today's resolver
// credits BKG's map when it took part.
func (s *Store) stationsInTown(ctx context.Context, q transit.Query, families []string) ([]transit.Station, error) {
	q.Text = transit.WithoutOperator(q.Text)
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]transit.Station, error) {
		rows, _ := run(ctx, tx, stationTownKreise, transit.TownRuns(q.Text), transit.TownPrefixes(q.Text))
		towns, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (townRow, error) {
			var v townRow
			return v, r.Scan(&v.ags, &v.run, &v.exact, &v.via)
		})
		if err != nil || len(towns) == 0 {
			return nil, err
		}
		var kreise, runs []string
		var via *string
		for _, tw := range towns {
			if tw.exact == towns[0].exact {
				if !slices.Contains(kreise, tw.ags) {
					kreise = append(kreise, tw.ags)
				}
				runs = append(runs, tw.run)
				if tw.via != nil {
					via = tw.via
				}
			}
		}
		rest := transit.TownRest(q.Text, runs)
		if rest == "" {
			return nil, nil
		}
		read := stationsInTowns
		if q.Railway {
			read = railwayInTowns
		}
		fold, spelled := transit.Fold(rest), townSpellings(rest)
		forms, prefixes := transit.OperatorForms(append([]string{fold}, spelled...))
		rows, _ = run(ctx, tx, read, families, fold, spelled, kreise, q.Limit+1, forms, prefixes)
		out, err := pgx.CollectRows(rows, inTown)
		for i := range out {
			out[i].TownBy = via
		}
		return out, err
	})
}

// townRow is one district a town names, and the family whose places named
// it (nil for a district's own name).
type townRow struct {
	ags, run string
	exact    bool
	via      *string
}

// townSpellings are the spellings a town reading's stop name is searched
// under: the main station's where it names only the main station
// ("Stuttgart Hbf" finds the town's "Hauptbahnhof").
func townSpellings(rest string) []string {
	if sp := transit.StopSpellings(rest); sp != nil {
		return sp
	}
	return spellingsOf(rest)
}

// inTown is one station a town and a stop name found.
func inTown(r pgx.CollectableRow) (transit.Station, error) {
	v, err := stationRow(r)
	v.InTown = true
	return v, err
}

// stationRow is one station of a station search.
func stationRow(r pgx.CollectableRow) (transit.Station, error) {
	var (
		v     transit.Station
		modes []string
	)
	err := r.Scan(&v.ID, &v.Name, &v.Location.Lat, &v.Location.Lon, &v.NationalCode, &v.RegionCode,
		&modes, &v.Family, &v.DistanceM, &v.PlacedBy, &v.EVA, &v.EVANumbers, &v.RegisterName, &v.RegisterBy)
	v.Modes = transit.MapModes(modes)
	return v, err
}

// boardCalls reads the departing calls of a station in a window: $1 the
// station (a stop place), whose family (stationFamily, the stops
// Station.StopIDs states) it reads, as the platform's board reads the calls
// of each of the station's stops; $2 and $3 the window's first and end instant
// (planned departure), $4 the families: every family a call carries (its
// timetable's and each live figure's, source_refs) is one of them, so the
// licence gate's post-check never meets one it refuses. A key whose plan
// does not hold the Trip Updates' family loses the calls carrying a Trip
// Updates figure from its board, not just their delay: chosen on purpose,
// since a call row stamped with that family is a row the key may not read,
// and dropping the figure alone would state a scheduled time as the
// answer where a live one exists. A call is one a passenger can board
// (the platform's boarding flag) of a trip that calls at a stop outside the
// family after it: a trip's last call at the station is an arrival. The
// destination is the trip's headsign, else the name of its last stop. The
// delay is read in seconds and stated in minutes by transit.DelayMinOf.
//
//nolint:misspell // materialized is the SQL keyword
var boardCalls = namedOpaque("api_board_calls", `
with fam as materialized (select array(`+stationFamily("$1::text")+`) ids)
select d.journey_id, d.stop_point_id, d.call_order, d.line_name, d.transport_mode, d.route_type,
       d.train_number, d.train_category, nullif(btrim(d.board_headsign), ''),
       coalesce(nullif(btrim(d.board_headsign), ''),
                (select nullif(btrim(ls.name), '') from stop_times lc
                   join stops ls on ls.gtfs_feed_key = lc.gtfs_feed_key and ls.id = lc.stop_id
                  where lc.gtfs_feed_key = d.board_feed and lc.trip_id = d.board_trip and lc.deleted_at is null
                    and ls.deleted_at is null and coalesce(ls.location_type::integer, 0) = 0
                  order by lc.stop_sequence desc limit 1)),
       d.planned_departure_at, d.platform, d.planned_platform, d.platform_changed, d.realtime, d.realtime_source,
       d.cancelled, d.delay_s, d.expected_departure_at, d.no_forecast, d.source_ref, d.source_refs
from (`+departuresOfWindow("$2::timestamp with time zone", "$3::timestamp with time zone")+`) d
where d.board_stop_feed = any(array(select split_part(x, ':', 1)::smallint from unnest((select f.ids from fam f)) x))
  and d.board_stop = any(array(select substr(x, strpos(x, ':') + 1) from unnest((select f.ids from fam f)) x))
  and d.stop_point_id = any((select f.ids from fam f)::text[])
  and d.planned_departure_at >= $2::timestamp with time zone and d.planned_departure_at < $3::timestamp with time zone
  and d.boarding
  and d.source_ref = any($4::text[])
  and d.source_refs <@ $4::text[]
  and `+permitted("d")+`
  and exists (select 1 from stop_times nx
                join stops np on np.gtfs_feed_key = nx.gtfs_feed_key and np.id = nx.stop_id
               where nx.gtfs_feed_key = d.board_feed and nx.trip_id = d.board_trip and nx.stop_sequence > d.call_order
                 and nx.deleted_at is null and np.deleted_at is null and coalesce(np.location_type::integer, 0) = 0
                 and (np.gtfs_feed_key || ':') || np.id <> all((select f.ids from fam f)::text[]))
order by d.planned_departure_at, d.journey_id, d.call_order`, "text", "timestamp with time zone", "timestamp with time zone", "text[]")

// departuresOfTrips is the platform's departure relation with the trip's
// feed, id and headsign beside it (board_feed, board_trip,
// board_headsign), so the board reads the trip's other calls on the stop
// times' trip key, not on a journey id no index holds: on prod the view
// statement hashed every scheduled call of the network for each board and
// ran past 60 s.
var departuresOfTrips = "\n SELECT t.gtfs_feed_key AS board_feed, t.id AS board_trip, t.headsign AS board_headsign, s.gtfs_feed_key AS board_stop_feed, s.id AS board_stop," +
	strings.TrimPrefix(relDeparture, "\n SELECT")

// stopTimesOfStop is the departure relation's join of a stop's stop
// times, siriFresh its check, for each real-time call it weighs, that the
// call's feed is fresh, and stopTimeOfDay a stop time's time of day (the
// key of stop_times_stop_tod).
const (
	stopTimesOfStop = `JOIN stop_times st ON st.gtfs_feed_key = s.gtfs_feed_key AND st.stop_id = s.id AND st.deleted_at IS NULL`
	siriFresh       = `(EXISTS ( SELECT 1
                   FROM feed_checks k_1
                  WHERE k_1.feed_key = c.source_feed AND k_1.checked_at IS NOT NULL AND (k_1.paused OR k_1.checked_at >= (now() - 3::double precision * make_interval(secs => COALESCE(NULLIF(k_1.cadence_s, 0), 600)::double precision)))))`
	stopTimeOfDay = `mod(date_part('epoch', st.departure)::bigint, 86400::bigint)`
)

// freshFeedsOnce is siriFresh with the fresh feeds read once for the
// statement (an init plan), not once for each real-time call weighed. The
// clock test stands before paused: OR answers the same in either order,
// and paused is the feed status view's subquery, which a feed checked
// within its cadence (most of them) then never asks (on prod the list took
// 10 ms with paused first, 4 ms with it second, the same feeds).
const freshFeedsOnce = `(c.source_feed = ANY (ARRAY( SELECT k_1.feed_key
                   FROM feed_checks k_1
                  WHERE k_1.checked_at IS NOT NULL AND (k_1.checked_at >= (now() - 3::double precision * make_interval(secs => COALESCE(NULLIF(k_1.cadence_s, 0), 600)::double precision)) OR k_1.paused))))`

// departuresOfWindow is departuresOfTrips for the calls planned in [from,
// to), the same rows: a stop's stop times are read in the window's times
// of day (timesOfDay, on stop_times_stop_tod), which hold every call
// planned in the window, not each stop time of the stop for its planned
// instant to be weighed after; and the fresh feeds are read once for the
// statement, not once for each real-time call weighed.
func departuresOfWindow(from, to string) string {
	return strings.NewReplacer(
		stopTimesOfStop, `CROSS JOIN (`+timesOfDay(from, to)+`) tod
     `+stopTimesOfStop+` AND `+stopTimeOfDay+` >= tod.lo AND `+stopTimeOfDay+` < tod.hi`,
		siriFresh, freshFeedsOnce,
	).Replace(departuresOfTrips)
}

// boardArrivals reads the arriving calls of a station in a window, the
// arrivals board as today's site reads it, with boardCalls' parameters and
// family: a call a passenger can leave the train at (an arrival time, drop
// off not refused) of a trip that called at a stop outside the family
// before it (a trip that starts here is no arrival), planned to arrive in
// [$2, $3). Its figures are the Trip Updates' alone, matched by trip and
// stop, as the estimated timetable as held carries a call's departure and
// cannot speak for an arrival; a call the Trip Updates do not carry is the
// timetable's time, never "on time". Its platform is the same call's
// departure platform (the estimated timetable's, else planned), so a
// train that ends here keeps the plan's. The origin is the name of the
// trip's first stop. The stop's stop times are read on the arrival's time
// of day (stop_times_stop_arr_tod).
//
//nolint:misspell // materialized is the SQL keyword
var boardArrivals = namedOpaque("api_board_arrivals", `
with fam as materialized (select array(`+stationFamily("$1::text")+`) ids)
select d.journey_id, d.stop_point_id, d.call_order, d.line_name, d.transport_mode, d.route_type,
       d.train_number, d.train_category, nullif(btrim(d.board_headsign), ''),
       coalesce(nullif(btrim(d.board_headsign), ''),
                (select nullif(btrim(ls.name), '') from stop_times lc
                   join stops ls on ls.gtfs_feed_key = lc.gtfs_feed_key and ls.id = lc.stop_id
                  where lc.gtfs_feed_key = d.board_feed and lc.trip_id = d.board_trip and lc.deleted_at is null
                    and ls.deleted_at is null and coalesce(ls.location_type::integer, 0) = 0
                  order by lc.stop_sequence desc limit 1)),
       (select nullif(btrim(fs.name), '') from stop_times fc
          join stops fs on fs.gtfs_feed_key = fc.gtfs_feed_key and fs.id = fc.stop_id
         where fc.gtfs_feed_key = d.board_feed and fc.trip_id = d.board_trip and fc.deleted_at is null
           and fs.deleted_at is null and coalesce(fs.location_type::integer, 0) = 0
         order by fc.stop_sequence limit 1),
       d.planned_arrival_at, d.platform, d.planned_platform, d.platform_changed, d.realtime, d.realtime_source,
       d.cancelled, d.delay_s, d.expected_arrival_at, d.no_forecast, d.source_ref, d.source_refs
from (`+arrivalsOfWindow("$2::timestamp with time zone", "$3::timestamp with time zone")+`) d
where d.board_stop_feed = any(array(select split_part(x, ':', 1)::smallint from unnest((select f.ids from fam f)) x))
  and d.board_stop = any(array(select substr(x, strpos(x, ':') + 1) from unnest((select f.ids from fam f)) x))
  and d.stop_point_id = any((select f.ids from fam f)::text[])
  and d.planned_arrival_at >= $2::timestamp with time zone and d.planned_arrival_at < $3::timestamp with time zone
  and d.board_drop_off <> 1
  and d.source_ref = any($4::text[])
  and d.source_refs <@ $4::text[]
  and `+permitted("d")+`
  and exists (select 1 from stop_times pv
                join stops pp on pp.gtfs_feed_key = pv.gtfs_feed_key and pp.id = pv.stop_id
               where pv.gtfs_feed_key = d.board_feed and pv.trip_id = d.board_trip and pv.stop_sequence < d.call_order
                 and pv.deleted_at is null and pp.deleted_at is null and coalesce(pp.location_type::integer, 0) = 0
                 and (pp.gtfs_feed_key || ':') || pp.id <> all((select f.ids from fam f)::text[]))
order by d.planned_arrival_at, d.journey_id, d.call_order`, "text", "timestamp with time zone", "timestamp with time zone", "text[]")

// arrivalsOfWindow is departuresOfWindow on the arrival side: the stop's
// stop times with an arrival in the window's times of day (the key of
// stop_times_stop_arr_tod, whose rows all have an arrival), each with its
// drop off (board_drop_off); the figure the Trip Updates' alone, their
// event weighed against the arrival; no forecast only where a figure was
// refused.
func arrivalsOfWindow(from, to string) string {
	const (
		noForecast = `fig.refused OR fig.feed IS NULL AND sc.call_at IS NOT NULL AS no_forecast`
		siriOver   = `sc.delay_s IS NOT NULL AND abs(sc.delay_s) > 21600 OR tu.delay_s`
		weighed    = `COALESCE(pl.dep, pl.arr)`
	)
	arrivalOfDay := `mod(date_part('epoch', st.arrival)::bigint, 86400::bigint)`
	return rewriteExactly("\n SELECT st.drop_off_type AS board_drop_off,"+strings.TrimPrefix(departuresOfTrips, "\n SELECT"),
		rewrite{stopTimesOfStop, 1, `CROSS JOIN (` + timesOfDay(from, to) + `) tod
     ` + stopTimesOfStop + ` AND st.arrival IS NOT NULL AND ` + arrivalOfDay + ` >= tod.lo AND ` + arrivalOfDay + ` < tod.hi`},
		rewrite{siriFresh, 1, freshFeedsOnce},
		rewrite{siriPick, 1, ``},
		rewrite{noForecast, 1, `fig.refused AS no_forecast`},
		rewrite{siriOver, 1, `tu.delay_s`},
		// the Trip Updates' window, their event's bound and its delay, each weighed against the arrival
		rewrite{weighed, 3, `COALESCE(pl.arr, pl.dep)`},
	)
}

// Departures reads the departing calls of q's station in q's window, or on
// q.Arrivals its arriving calls (features.Transit); the board's rules are
// transit.Board's.
func (s *Store) Departures(ctx context.Context, q transit.DepartureQuery, families []string) ([]transit.Departure, error) {
	read := boardCalls
	if q.Arrivals {
		read = boardArrivals
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]transit.Departure, error) {
		rows, _ := run(ctx, tx, read, q.StationID, q.From, q.From.Add(q.Window), families)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (transit.Departure, error) {
			var (
				v      transit.Departure
				mode   string
				delayS *int
			)
			dest := []any{&v.Destination}
			if q.Arrivals {
				dest = append(dest, &v.Origin)
			}
			err := r.Scan(slices.Concat([]any{&v.JourneyID, &v.StopPointID, &v.CallOrder, &v.Line, &mode, &v.RouteType, &v.TrainNumber,
				&v.Category, &v.Headsign}, dest, []any{&v.PlannedAt, &v.Platform, &v.PlannedPlatform,
				&v.PlatformChanged, &v.Live, &v.Source, &v.Cancelled, &delayS, &v.ExpectedAt, &v.NoForecast,
				&v.Family, &v.Families})...)
			v.DelayMin = transit.DelayMinOf(delayS)
			v.Mode = transit.MapMode(mode)
			return v, err
		})
	})
}

// stationFacilities reads the facilities of a station: $1 the station, $2
// the families, $3 now. A state last observed (last restated by its feed)
// longer ago than its family's stale_after_s, or never observed, is
// unknown: a state is current while its feed restates it, whenever it
// began. A unit whose state comes from one family (OpenStation's status)
// and its listing, kind and position from another (OpenStation's inventory)
// names both, the listing's when the key may read it, as today's credit
// line credits both. Judged on when the state began, every lift in service for more
// than three of its feed's cadences read as unknown (Hamburg Hbf: 49 of 49,
// prod 2026-11-24, where the platform states 26 with 1 out of service).
// Each family the units name is read for that family alone (a lateral read
// of the source relation, kept a lateral by offset 0, so the family is a
// filter inside it, not a hash join over every family): joined whole, every
// family's staleness was worked out for the two or three a station's units
// name, half the read's time on prod (2026-12-10). It is read once per
// family, not once per unit: a lateral per unit read the same family again
// for each of a station's units, 18 of Berlin Hbf's 55 ms for 66 units on
// prod (2026-12-15). The units are kept first (materialized), so both the
// families and the answer read them from one read.
//
//nolint:misspell // materialized is the SQL keyword
var stationFacilities = namedOpaque("api_station_facilities", stationFacilitiesSQL, "text", "text[]", "timestamp with time zone")

//nolint:misspell // materialized is the SQL keyword
var stationFacilitiesSQL = `
with fac as materialized (
  select f.facility_id, f.facility_kind, f.position_text, f.facility_status, f.status_observed_at, f.source_ref,
         f.equipment_no, f.listed_ref, f.state_explanation
  from (` + stationFacilityOf + `) f
  where f.source_ref = any($2) and ` + permitted("f") + `),
stale as materialized (
  select r.ref, s.stale_after_s
  from (select distinct f.source_ref ref from fac f) r
  cross join lateral (select s.stale_after_s from (` + relSource + `) s where s.source_ref = r.ref offset 0) s)
select f.facility_id, f.facility_kind, f.position_text,
       case when f.status_observed_at is null then 'unknown'
            when s.stale_after_s is not null and f.status_observed_at < $3::timestamptz - make_interval(secs => s.stale_after_s) then 'unknown'
            else f.facility_status end,
       f.status_observed_at, f.source_ref, f.equipment_no,
       case when f.listed_ref <> f.source_ref and f.listed_ref = any($2) then f.listed_ref else '' end,
       case when lower(btrim(f.state_explanation)) in ('', 'available', 'not available') then null else btrim(f.state_explanation) end
from fac f
join stale s on s.ref = f.source_ref
order by f.facility_id`

// stationFacilityOf is the station facility relation of the station $1
// only: of the DHIDs of its stop family and of the stops the family's
// stops name as their parent, as DB files a station under the DHID its
// platforms name (S+U Berlin Hauptbahnhof is de:11000:900003200 in the
// timetable, its platforms' parent de:11000:900003201 at DB). A facility's stop place is contract_stop_place_of its ref, the
// timetable's station whose id is the ref's DHID or starts with it and a
// colon: so the DHID of that station's id is the ref's DHID, and only refs
// of that DHID are mapped (on prod mapping every ref took 850 ms a station).
// The station's units are found first (offset 0 keeps them a subquery):
// the planner counted half of all units for the DHID test and joined
// every open unit's state and the other list before it (130 ms on prod,
// 2026-12-10).
//
// A unit both DB's FaSta list and OpenStation list (one DB equipment
// number) is FaSta's alone when the key may read FaSta's family, as the
// platform's station facilities check joins the two lists: FaSta's row wins
// on every field, OpenStation adds the units FaSta does not list. Listed
// twice, each unit of Hamburg Hbf read as two (prod 2026-11-24).
//
// The station equipment may hold the units a station lists under its own
// number (station_no) too, the same units and ids as the DB facilities: each
// is told once, from the table that saw its state last (equipmentHeld,
// facilityHeld), and stands before OpenStation's as the DB facility does.
//
//nolint:misspell // materialized is the SQL keyword
var stationFacilityOf = `
with fam as (select substr(f.id, 3) id from (` + stationFamily("$1::text") + `) f(id) where left($1::text, 2) = '1:'),
k as (select distinct substring(y.id, '` + dhidOf + `') d from (
        select f.id from fam f
        union all
        select p.parent_id from stops p join fam f on p.gtfs_feed_key = 1 and p.id = f.id where p.parent_id is not null) y),
n as (select d.station_no, d.ifopt from db_stations d where ` + dhidAmong("d.ifopt") + `),
own as materialized (
  select e.equipment_id, n.ifopt, e.kind, e.description, st.state, coalesce(st.last_seen_at, e.last_seen_at) seen,
         coalesce(st.source_feed, e.source_feed) state_feed, e.equipment_no, e.source_feed, st.status_description
  from n join station_equipment e on e.station_no = n.station_no and e.closed_at is null
  left join station_equipment_state st on st.equipment_id = e.equipment_id
  where ` + equipmentHeld + `)
select 'equipment:' || e.equipment_id facility_id, contract_stop_place_of(e.stop_place_id) stop_place_id, e.kind facility_kind,
       e.description position_text, coalesce(st.state, 'unknown') facility_status,
       coalesce(st.last_seen_at, e.last_seen_at) status_observed_at, coalesce(st.source_feed, e.source_feed) source_ref,
       'open' display_class, 'public' audience, e.equipment_no, e.source_feed listed_ref, st.status_description state_explanation
from (select e.equipment_id, e.stop_place_id, e.kind, e.description, e.last_seen_at, e.source_feed, e.equipment_no from station_equipment e
      where e.closed_at is null and e.station_no is null and ` + dhidAmong("e.stop_place_id") + ` offset 0) e
left join station_equipment_state st on st.equipment_id = e.equipment_id
where not exists (select 1 from db_facilities x where x.equipment_no = e.equipment_no and x.station_no in (select n.station_no from n)
                   and x.source_feed = any($2) and ` + facilityHeld + `)
  and not exists (select 1 from own o where o.equipment_no = e.equipment_no and o.source_feed = any($2))
union all
select o.equipment_id, contract_stop_place_of(o.ifopt), o.kind, o.description, coalesce(o.state, 'unknown'), o.seen, o.state_feed,
       'open', 'public', o.equipment_no, o.source_feed, o.status_description
from own o
union all
select 'fasta:' || f.equipment_no, (select contract_stop_place_of(d.ifopt) from db_stations d where d.station_no = f.station_no),
       f.kind, f.description, f.state, f.last_seen_at, f.source_feed, 'open', 'public', f.equipment_no, f.source_feed, f.state_explanation
from (select x.equipment_no, x.station_no, x.kind, x.description, x.state, x.last_seen_at, x.source_feed, x.state_explanation from db_facilities x where x.station_no in (select n.station_no from n) and ` + facilityHeld + `) f`

// A unit the DB facilities (x) and the station equipment (e, its state st)
// both hold, under one source and one number, is told from the table that
// saw its state last: while its feed moves from the one table to the other
// both have it, and the one no longer read grows old. facilityHeld keeps the
// DB facility unless the station equipment saw the unit, or closed it, as
// lately; equipmentHeld keeps the station equipment unless the DB facility
// is newer. Each looks the other table up by its primary key.
const (
	facilityHeld = `not exists (select 1 from station_equipment g left join station_equipment_state gs on gs.equipment_id = g.equipment_id
                     where g.equipment_id = 'fasta:' || x.equipment_no and g.source_feed = x.source_feed
                       and coalesce(g.closed_at, gs.last_seen_at) >= x.last_seen_at)`
	equipmentHeld = `not exists (select 1 from db_facilities x where x.equipment_no = e.equipment_no and x.source_feed = e.source_feed
                     and x.last_seen_at > coalesce(st.last_seen_at, '-infinity'))`
)

// dhidOf is the DHID a ref names, as contract_stop_place_of reads it.
const dhidOf = `^(?:dhid:)?([a-z]{2}:[0-9]{5}:[0-9]+)`

// dhidAmong is whether the DHID the ref ref names (dhidOf) is one of the
// station's (k.d): an equality of the expression alone, which the
// database's expression B-trees of it answer (db_stations_dhid on
// db_stations.ifopt, station_equipment_dhid_open on the open units'
// stop_place_id, viafrei-database 0.17.0); an index serves only the
// identical expression, so the text here must stay that of the indexes. A
// ref that names no DHID (null) equals none; a longer DHID that holds one
// of k (de:05111:1200 holds de:05111:120) names itself and equals none of
// k. Without the indexes this form matches the pattern on every row,
// slower than the prefiltered form it replaced (like any, then a strpos
// guard): it ships once the database release that builds them applies.
func dhidAmong(ref string) string {
	return `substring(` + ref + `, '` + dhidOf + `') = any(array(select k.d from k))`
}

// Facilities reads the facilities of a station (features.Transit), one row
// per unit (transit.OnePerUnit), each with the operator's explanation of its
// state where it adds one (not "available" or "not available", which repeat
// the state).
func (s *Store) Facilities(ctx context.Context, station string, families []string, now time.Time) ([]transit.Facility, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]transit.Facility, error) {
		rows, _ := runLast(ctx, tx, stationFacilities, station, families, now)
		fs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (transit.Facility, error) {
			return scanFacility(r.Scan)
		})
		return transit.OnePerUnit(fs), err
	})
}

// scanFacility reads a row of stationFacilitiesSQL, after the columns before.
func scanFacility(scan func(...any) error, before ...any) (transit.Facility, error) {
	var v transit.Facility
	return v, scan(append(before, &v.ID, &v.Kind, &v.Position, &v.State, &v.ObservedAt, &v.Family, &v.EquipmentNo, &v.Listing, &v.StateExplanation)...)
}

// eachStop is the statement sql, which reads one stop place id ($1) and
// answers columns columns, for every stop of $1 (text[]): each stop's rows
// after its place among the stops (from 1), ordered by it and then by sql's
// first column, as sql orders them.
func eachStop(sql string, columns int) string {
	list := make([]string, columns)
	for i := range list {
		list[i] = "c" + strconv.Itoa(i+1)
	}
	return `
select a.ord::int, q.` + strings.Join(list, ", q.") + `
from unnest($1::text[]) with ordinality a(id, ord)
cross join lateral (` + strings.ReplaceAll(sql, "$1", "a.id") + `) q(` + strings.Join(list, ", ") + `)
order by a.ord, q.c1`
}

// stopStationsByID and stopFacilities are stationByID and stationFacilities
// for a list of stops: the same rows, stop by stop, in one statement.
var (
	stopStationsByID = namedOpaque("api_stations_by_ids", eachStop(stationByIDSQL, 9), "text[]", "text[]")
	stopFacilities   = namedOpaque("api_stops_facilities", eachStop(stationFacilitiesSQL, 9), "text[]", "text[]", "timestamp with time zone")
)

// StopFacilities reads, for each stop of ids, its station of the families
// stations, as Station does, and its facilities of the families permitted
// at now, as Facilities does: both in one read of one snapshot, so a list of
// stops takes one admission permit once, not two a stop. A stop no station
// answers for is nil.
func (s *Store) StopFacilities(ctx context.Context, ids, stations, permitted []string, now time.Time) ([]*transit.StopFacilities, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]*transit.StopFacilities, error) {
		out := make([]*transit.StopFacilities, len(ids))
		var ord int
		rows, _ := run(ctx, tx, stopStationsByID, ids, stations)
		sts, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (*transit.StopFacilities, error) {
			st, err := scanStation(r.Scan, &ord)
			v := &transit.StopFacilities{Station: st}
			if err == nil {
				out[ord-1] = v
			}
			return v, err
		})
		if err != nil || len(sts) == 0 {
			return out, err
		}
		rows, _ = run(ctx, tx, stopFacilities, ids, permitted, now)
		_, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (struct{}, error) {
			f, err := scanFacility(r.Scan, &ord)
			if err == nil && out[ord-1] != nil {
				out[ord-1].Facilities = append(out[ord-1].Facilities, f)
			}
			return struct{}{}, err
		})
		for _, v := range sts {
			v.Facilities = transit.OnePerUnit(v.Facilities)
		}
		return out, err
	})
}

// The affected-stations board reads each licence boundary in a statement of
// its own and puts the answers side by side, as the platform's board does:
// the departures of the next hour cancelled or late, the service alerts in
// force and the lifts out of service name the stations (by stop place id or
// IFOPT); then the stations themselves.

// affectedAlerts are the refs the alerts in force at $2 of the families ($1)
// name, with the alert and its family; only of a live publication, as the
// platform's station card asks only the alert sources alive (alertLive).
var affectedAlerts = namedOpaque("api_affected_alerts", `
select distinct a.alert_id, a.source_ref, u.sid
from (`+relServiceAlert+`) a, unnest(a.stop_ids) u(sid)
where a.source_ref = any($1) and `+"a.display_class <> 'withhold' and (a.audience = 'public' or "+ownKeyOn+")"+`
  and (a.active_from is null or a.active_from <= $2) and (a.active_to is null or a.active_to > $2)
  and `+alertLive("a", "$2"), "text[]", "timestamp with time zone")

// affectedLifts are the stations' lifts and escalators out of service, of
// the families ($1): the platform's station facilities (the open station
// equipment with its state, and the DB facilities) out of service, read on
// the tables themselves. A lift of the open station equipment is out of service only by a state row
// that says so, so the state rows out of service are read first, on their
// own index (viafrei-database 0393), not every lift's state row; a DB
// facility by its own state (db_facilities_not_active). A unit is counted
// once, as the station's list tells it: from the table that saw it last
// (facilityHeld, equipmentHeld), and a unit the DB facilities or their rows
// in the station equipment list is theirs, whatever another list says of it
// (on prod 99 units out of service stood in both, 2026-12-25). The facilities are
// all open to the public, so no display class or audience is tested. The
// out-of-service rows are kept first, in a subquery the filter on the stop
// place id is not pushed into (offset 0): the stop place id is a lookup per
// row, which that filter would otherwise run for every facility.
var affectedLifts = namedOpaque("api_affected_lifts", `
select f.stop_place_id, count(*)::int, array_agg(distinct f.source_ref order by f.source_ref)
from (
  select contract_stop_place_of(coalesce(e.stop_place_id, (select d.ifopt from db_stations d where d.station_no = e.station_no))) as stop_place_id,
         st.source_feed as source_ref
  from station_equipment_state st
  join station_equipment e on e.equipment_id = st.equipment_id and e.closed_at is null
  where st.state = 'inactive' and st.source_feed = any($1) and `+equipmentHeld+`
    and (e.station_no is not null
         or not exists (select 1 from db_facilities x where x.equipment_no = e.equipment_no and x.source_feed = any($1) and `+facilityHeld+`)
            and not exists (select 1 from station_equipment o where o.equipment_id = 'fasta:' || e.equipment_no and o.closed_at is null and o.source_feed = any($1)))
  union all
  select (select contract_stop_place_of(d.ifopt) from db_stations d where d.station_no = x.station_no), x.source_feed
  from db_facilities x
  where x.state = 'inactive' and x.source_feed = any($1) and `+facilityHeld+`
  offset 0
) f
where f.stop_place_id is not null
group by 1`, "text[]")

// affectedCalls are the stations (by IFOPT) with departures of the next hour
// cancelled or late, of the families ($1), as the platform's board counts
// them: per station, minute and line the sources are folded (the most
// cancelled, and as late the most cancelled or late less the most
// cancelled), then summed per station; with the sources read. One more
// row, its station null, names the families of every call counted, the
// stations listed or not: the realtime families the board's counts read.
// The sums and the sources are read in one aggregate per station: a join of
// two aggregates of d was planned as a loop over one for each row of the
// other.
var affectedCalls = namedOpaque("api_affected_calls", `
with d as (
  select d.station_ifopt, d.aimed_minute, d.line_key, d.cancelled, d.late, d.source_ref
  from (`+stationDisruptionOfHour+`) d
  where d.source_ref = any($1) and `+"d.display_class <> 'withhold' and (d.audience = 'public' or "+ownKeyOn+")"+`
), f as (
  select station_ifopt, aimed_minute, line_key, max(cancelled) as c, greatest(max(cancelled + late) - max(cancelled), 0) as l
  from d group by 1, 2, 3
), u as (
  select station_ifopt, c, l, null::text as src from f
  union all
  select station_ifopt, 0, 0, source_ref from d
)
select station_ifopt, sum(c)::int, sum(l)::int, array_agg(distinct src order by src) filter (where src is not null)
from u group by 1 having sum(c) + sum(l) > 0
union all
select null, 0, 0, coalesce((select array_agg(distinct d.source_ref order by d.source_ref) from d), '{}')`, "text[]")

// stationDisruptionOfHour is the platform's station disruption relation
// with the calls of the hour read by one probe of the refs' index per ref,
// kept a probe by OFFSET 0 so the planner cannot turn it into a join: as a
// join it estimated a few hundred of the hour's calls where prod holds
// 800 000, and read them all in one range hashed to the refs (6.0 to 6.6 s
// on prod, against 1.1 to 1.2 s per ref). The relation's limit of 500
// calls per ref is left out, which the join never had: the most a ref
// holds in an hour on prod is under a hundred. The recently checked feeds and the source rules (per family
// of $1) are read once, not per call or per group, and the stations are the
// open register rows with an ifopt and a slug, tested for the slug, not
// sorted for the current one (the view's lateral, 90 to 380 ms on prod; the
// semi join 12 ms). The calls are those of the families ($1): a statement
// reading it keeps only those. The hour's calls (about 30 000 on prod) are
// sorted for the newest observation of each call and grouped per station,
// minute and line by byte order (callsDistinctBytes and the two after it), not by the database's
// en_US collation: its string comparisons made those sorts about 0.15 s of
// a 0.85 s read on prod, and 0.5 s of 1.6 s under load (2026-11-26). The
// groups are the same: the collation is deterministic, so two strings are
// equal under it only when their bytes are.
var stationDisruptionOfHour = strings.NewReplacer(
	stationsOfIndex, stationsWithSlug,
	callsPerRef, callsOfHour,
	callsDistinct, callsDistinctBytes,
	callsNewestFirst, callsNewestFirstBytes,
	callsLineKey, callsLineKeyBytes,
	"\n                 LIMIT 500) c_1\n", "\n                 OFFSET 0) c_1\n",
	freshPerCall, freshOnce,
	rulesPerRow("c.source_feed"), rulesOfFamilies("c.source_feed"),
).Replace(relStationDisruption)

// stationsOfIndex is the relation's read of the stations' ifopts through
// the station index view, whose lateral picks each station's current slug;
// stationsWithSlug keeps the same stations (the view's open register rows
// with a slug) without picking it.
const (
	stationsOfIndex = `SELECT DISTINCT s.ifopt
           FROM station_index_live s
          WHERE s.ifopt IS NOT NULL`
	stationsWithSlug = `SELECT DISTINCT s.ifopt
           FROM db_stations s
          WHERE s.ifopt IS NOT NULL AND s.closed_at IS NULL AND (EXISTS ( SELECT 1 FROM station_slugs g WHERE g.station_no = s.station_no))`
)

// freshPerCall is the relation's test of a call's feed against the recently
// checked ones, a scan of them per call; freshOnce reads them once.
const (
	freshPerCall = " AND x.source_feed IN ( SELECT fr.feed_key FROM fresh fr)"
	freshOnce    = " AND x.source_feed = ANY (ARRAY( SELECT fr.feed_key FROM fresh fr))"
)

// The relation's one-per-call pick of the newest observation
// (callsDistinct, callsNewestFirst) and the station and line key its groups
// are formed by (callsLineKey), each compared by byte order ("C"): the
// station's ifopt and the line key carry it into the groups; the family
// keeps the database's order, which the sources' list of a station is
// sorted by.
const (
	callsDistinct         = `SELECT DISTINCT ON (r.station_ifopt, c_1.source_feed, c_1.journey_ref, c_1.aimed_dep) r.station_ifopt,`
	callsDistinctBytes    = `SELECT DISTINCT ON (r.station_ifopt COLLATE "C", c_1.source_feed COLLATE "C", c_1.journey_ref COLLATE "C", c_1.aimed_dep) r.station_ifopt COLLATE "C" AS station_ifopt,`
	callsNewestFirst      = `ORDER BY r.station_ifopt, c_1.source_feed, c_1.journey_ref, c_1.aimed_dep, c_1.observed_at DESC`
	callsNewestFirstBytes = `ORDER BY r.station_ifopt COLLATE "C", c_1.source_feed COLLATE "C", c_1.journey_ref COLLATE "C", c_1.aimed_dep, c_1.observed_at DESC`
	callsLineKey          = `c_1.journey_ref) AS line_key,`
	callsLineKeyBytes     = `c_1.journey_ref) COLLATE "C" AS line_key,`
)

// callsPerRef is the station disruption relation's read of the calls, one
// probe per ref.
const callsPerRef = `FROM refs r
             CROSS JOIN LATERAL ( SELECT x.aimed_dep,
                    x.journey_ref,
                    x.line,
                    x.cancelled,
                    x.journey_cancelled,
                    x.delay_s,
                    x.source_feed,
                    x.observed_at
                   FROM delfi_siri_et_calls_latest x
                  WHERE x.stop_ref = r.ref AND `

// callsOfHour reads the same calls, one probe per ref, of the families
// ($1) only; the relation's own conditions follow it unchanged.
const callsOfHour = `FROM refs r
             CROSS JOIN LATERAL ( SELECT x.stop_ref,
                    x.aimed_dep,
                    x.journey_ref,
                    x.line,
                    x.cancelled,
                    x.journey_cancelled,
                    x.delay_s,
                    x.source_feed,
                    x.observed_at
                   FROM delfi_siri_et_calls_latest x
                  WHERE x.stop_ref = r.ref AND x.source_feed = any($1::text[]) AND `

// affectedPlaces are the stations of the families ($1) with these ids or
// IFOPTs ($2), each with the ref it was named by.
// The stop is joined on its own id (origin_key) as well as the computed
// stop place id: the planner then reads each stop and its modes by index,
// where the computed id alone made it expect 32 rows a hit and scan every
// row of transit_stop_modes (prod 2026-11-26: 250-400 ms, now 53-78 ms,
// the same rows; the request was cut at 2 s).
var affectedPlaces = namedOpaque("api_affected_places", `
with hits as (
  select distinct q.ref, s.gtfs_feed_key, s.id
  from (select distinct ref from unnest($2::text[]) u(ref)) q
  cross join lateral (
    select s.gtfs_feed_key, s.id from stops s
    where (s.gtfs_feed_key::text || ':') || s.id = q.ref and s.deleted_at is null
    union all
    select s.gtfs_feed_key, s.id from feeds f join stops s on s.gtfs_feed_key = f.gtfs_feed_key and s.id = q.ref
    where s.deleted_at is null
      and (s.id ~ '^[a-z]{2}:[0-9]{5}:[0-9]+$' or exists (select 1 from db_stations x where x.ifopt = s.id and x.closed_at is null))) s)
select r.ref, s.stop_place_id, s.name, st_y(s.location), st_x(s.location), s.national_stop_code, s.region_code, coalesce(s.modes, '{}'), s.source_ref
from unnest($2::text[]) r(ref)
join hits h on h.ref = r.ref
join (`+relStopPlace+`) s on s.origin_key = h.id and s.stop_place_id = (h.gtfs_feed_key::text || ':') || h.id
where s.withdrawn_at is null and s.location is not null and s.source_ref = any($1)
  and `+"s.display_class <> 'withhold' and (s.audience = 'public' or "+ownKeyOn+")", "text[]", "text[]")

// affectedRecords are DB's register rows of the stations $1 (stop place ids)
// name, of the families $2, as the platform's station board names its
// stations (the station index): an open row with a page slug whose IFOPT is
// the DHID of the stop place id, the StaDa row first, then by register
// number; each with its current slug (the newest assigned), its name and its
// family. A stop place without one is no row.
var affectedRecords = named("api_affected_records", `
select q.id, g.slug, s.name, s.source_id
from unnest((select $1::text[])) q(id)
cross join lateral (
  select s.station_no, s.name, s.source_id
  from db_stations s
  where s.ifopt = substring(regexp_replace(q.id, '^[0-9]+:', ''), '`+dhidOf+`') and s.closed_at is null
    and s.source_id = any((`+ruledFamilies("(select $2::text[])")+`)::text[])
    and exists (select 1 from station_slugs x where x.station_no = s.station_no)
  order by (s.source_id = 'db_stada') desc, s.station_no
  limit 1) s
cross join lateral (select g.slug from station_slugs g where g.station_no = s.station_no order by g.assigned_at desc, g.slug limit 1) g`, "text[]", "text[]")

// nameAffected sets the register slug and name of each station of out
// that DB's register holds (affectedRecords), crediting its family.
func nameAffected(ctx context.Context, tx pgx.Tx, families []string, out []transit.Affected) error {
	if len(out) == 0 {
		return nil
	}
	ids := make([]string, len(out))
	at := make(map[string]int, len(out))
	for i, a := range out {
		ids[i], at[a.Station.ID] = a.Station.ID, i
	}
	var id, slug, name, family string
	rows, _ := run(ctx, tx, affectedRecords, ids, families)
	_, err := pgx.ForEachRow(rows, []any{&id, &slug, &name, &family}, func() error {
		a := &out[at[id]]
		sl, nm := slug, name
		a.Slug, a.DisplayName = &sl, &nm
		if !slices.Contains(a.Families, family) {
			a.Families = append(a.Families, family)
		}
		return nil
	})
	return err
}

// stationsNearNamed are the register stations with a page within $3
// metres of each point ($1 latitudes, $2 longitudes, by ordinality), of the
// families $4: open, with a current slug (the newest assigned), nearest
// first, each with its name and its family, as the site's second slug rule
// reads its station index around a stop. Each parameter is read through a
// subquery, so the plan cache keeps the generic plan.
var stationsNearNamed = named("api_stations_near_named", `
select q.i::int, s.name, g.slug, s.source_id, st_distance(s.geom, q.g)
from (select p.i, st_setsrid(st_makepoint(p.lon, p.lat), 4326)::geography g
      from unnest((select $1::float8[]), (select $2::float8[])) with ordinality p(lat, lon, i)) q
join db_stations s on s.closed_at is null and st_dwithin(s.geom, q.g, (select $3::float8))
  and s.source_id = any((`+ruledFamilies("(select $4::text[])")+`)::text[])
cross join lateral (select g.slug from station_slugs g where g.station_no = s.station_no order by g.assigned_at desc, g.slug limit 1) g
order by q.i, st_distance(s.geom, q.g), s.station_no`, "float8[]", "float8[]", "float8", "text[]")

// StationSlugs reads the station page slug of each stop of stops, with the
// register family it was read from, by the site's two rules: the register
// station whose IFOPT is the stop's DHID (affectedRecords); else the nearest
// register station within transit.StationLinkRadiusM whose name the stop's
// name names (stationsNearNamed, transit.NearestNamed). A stop with neither
// is no row (features.Transit).
func (s *Store) StationSlugs(ctx context.Context, stops []transit.SlugAsk, families []string) ([]transit.StationSlug, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]transit.StationSlug, error) {
		var (
			out []transit.StationSlug
			v   transit.StationSlug
		)
		ids := make([]string, len(stops))
		for i, st := range stops {
			ids[i] = st.ID
		}
		linked := map[string]bool{}
		rows, _ := run(ctx, tx, affectedRecords, ids, families)
		if _, err := pgx.ForEachRow(rows, []any{&v.ID, &v.Slug, &v.Name, &v.Family}, func() error {
			out, linked[v.ID] = append(out, v), true
			return nil
		}); err != nil {
			return nil, err
		}
		var (
			rest     []transit.SlugAsk
			lat, lon []float64
		)
		for _, st := range stops {
			if !linked[st.ID] && st.At != nil && strings.TrimSpace(st.Name) != "" {
				rest, lat, lon = append(rest, st), append(lat, st.At.Lat), append(lon, st.At.Lon)
			}
		}
		if len(rest) == 0 {
			return out, nil
		}
		near := make([][]transit.StationNear, len(rest))
		var (
			i int
			n transit.StationNear
		)
		rows, _ = run(ctx, tx, stationsNearNamed, lat, lon, float64(transit.StationLinkRadiusM), families)
		if _, err := pgx.ForEachRow(rows, []any{&i, &n.Name, &n.Slug, &n.Family, &n.DistanceM}, func() error {
			near[i-1] = append(near[i-1], n)
			return nil
		}); err != nil {
			return nil, err
		}
		for k, st := range rest {
			if n, ok := transit.NearestNamed(st.Name, near[k]); ok {
				out = append(out, transit.StationSlug{ID: st.ID, Slug: n.Slug, Family: n.Family, Name: n.Name})
			}
		}
		return out, nil
	})
}

// stationOfSlug is the register number of the station whose page slug is
// $1: its current slug or one it had before a rename, as today's station
// page resolves a slug (an old one answers its station's current page).
var stationOfSlug = named("api_station_of_slug", `
select g.station_no from station_slugs g where g.slug = (select $1::text)`, "text")

// StationOfSlug reads the register number of the station slug names, now
// or before a rename; transit.ErrNotFound when none (features.Transit).
func (s *Store) StationOfSlug(ctx context.Context, slug string) (string, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (string, error) {
		var no string
		err := runRow(ctx, tx, stationOfSlug, slug).Scan(&no)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", transit.ErrNotFound
		}
		return no, err
	})
}

// affectedRealtime is the key of affectedRefs' entry that holds the
// realtime families the counts read (the calls' row with no station).
const affectedRealtime = ""

// affectedRef is what one ref (a stop place id or an IFOPT) is named by.
type affectedRef struct {
	alerts          map[string]bool
	lifts           int
	cancelled, late int
	fams            []string
}

// AffectedStations ranks the stations of the families by what affects them
// at now (features.Affected): cancelled departures of the next hour first,
// then late ones, then alerts in force, then lifts out of service; ties by
// name, then id. A station is listed when it has a departure of the next
// hour cancelled or late, or an alert in force or a lift out of service
// names it. The departures are counted by the read contract at the instant
// of the read. Beside the stations it answers the realtime families the
// counts read, every family a call of the hour came from, whether or not
// a listed station is affected.
//
// A state (two digits, a Land's official key) keeps the stations whose
// district lies in that Land, ranked among themselves (viafrei-web#100: the
// Land page ranks the Land's own stations, not a cut of the national list);
// empty keeps every station.
//
// With WithKeeper, a limit up to affectedKeptLimit is answered from the kept
// read of the families while it holds one, as of its own read (ReadAt).
func (s *Store) AffectedStations(ctx context.Context, families []string, now time.Time, limit int, state string) (transit.AffectedBoard, error) {
	if b, ok := s.keptAffected(ctx, families, limit, state, func(ctx context.Context, now time.Time, limit int) (transit.AffectedBoard, error) {
		return s.affectedAt(ctx, families, now, limit)
	}); ok {
		return b, nil
	}
	b, err := liveOnce(ctx, s, "affected_stations", []any{limit, familiesKey(families)}, func(ctx context.Context) (transit.AffectedBoard, error) {
		return s.affectedAt(ctx, families, now, limit)
	})
	b.Stations, b.Realtime = affectedCut(b.Stations, state, limit), slices.Clone(b.Realtime)
	return b, err
}

// affectedLand is the Land a station of the board lies in: the first two
// digits of its district's official key; empty when it has none.
func affectedLand(a transit.Affected) string {
	if a.Station.RegionCode == nil || len(*a.Station.RegionCode) < 2 {
		return ""
	}
	return (*a.Station.RegionCode)[:2]
}

// affectedTop keeps, of the ranked board, the stations among the first limit
// of the whole board or among the first limit of their own Land, in the
// board's order. The first limit stations it keeps are the board's own first
// limit (a Land's extra ranks below them), so one read answers the national
// question and every Land's. It keeps at most limit × 17 stations (the
// national top and sixteen Länder's), each named by nameAffected: 850 at
// the kept read's 50.
func affectedTop(ranked []transit.Affected, limit int) []transit.Affected {
	perLand := map[string]int{}
	out := make([]transit.Affected, 0, min(limit, len(ranked)))
	for i, a := range ranked {
		land := affectedLand(a)
		perLand[land]++
		if i < limit || (land != "" && perLand[land] <= limit) {
			out = append(out, a)
		}
	}
	return out
}

// affectedCut answers, of a board affectedTop kept, the first limit stations
// of the state (every station when state is empty), each with its own copy
// of its families.
func affectedCut(kept []transit.Affected, state string, limit int) []transit.Affected {
	out := make([]transit.Affected, 0, min(limit, len(kept)))
	for _, a := range kept {
		if len(out) == limit {
			break
		}
		if state == "" || affectedLand(a) == state {
			a.Families = slices.Clone(a.Families)
			out = append(out, a)
		}
	}
	return out
}

// affectedAt reads the affected stations of the families at now: the first
// limit of the board and the first limit of each Land (affectedTop).
func (s *Store) affectedAt(ctx context.Context, families []string, now time.Time, limit int) (transit.AffectedBoard, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (transit.AffectedBoard, error) {
		by, err := affectedRefs(ctx, tx, families, now)
		if err != nil {
			return transit.AffectedBoard{}, err
		}
		var realtime []string
		if r := by[affectedRealtime]; r != nil {
			realtime = r.fams
			delete(by, affectedRealtime)
		}
		stations, err := affectedPlacesOf(ctx, tx, families, by)
		if err != nil {
			return transit.AffectedBoard{}, err
		}
		out := make([]transit.Affected, 0, len(stations))
		for _, a := range stations {
			fs := slices.Clone(a.Families)
			slices.Sort(fs)
			own := a.Station.Family
			a.Families = append([]string{own}, slices.DeleteFunc(slices.Compact(fs), func(f string) bool { return f == own })...)
			out = append(out, *a)
		}
		slices.SortFunc(out, func(x, y transit.Affected) int {
			return cmp.Or(cmp.Compare(y.Cancelled, x.Cancelled), cmp.Compare(y.Late, x.Late), cmp.Compare(y.Alerts, x.Alerts),
				cmp.Compare(y.LiftsOut, x.LiftsOut), cmp.Compare(x.Station.Name, y.Station.Name), cmp.Compare(x.Station.ID, y.Station.ID))
		})
		out = affectedTop(out, limit)
		return transit.AffectedBoard{Stations: out, Realtime: realtime}, nameAffected(ctx, tx, families, out)
	})
}

// affectedRefs reads what the alerts in force and the lifts out of service
// name, by ref.
func affectedRefs(ctx context.Context, tx pgx.Tx, families []string, now time.Time) (map[string]*affectedRef, error) {
	by := map[string]*affectedRef{}
	at := func(ref string) *affectedRef {
		if by[ref] == nil {
			by[ref] = &affectedRef{alerts: map[string]bool{}}
		}
		return by[ref]
	}
	var (
		id, fam, ref string
		lifts        int
		fams         []string
	)
	rows, _ := run(ctx, tx, affectedAlerts, families, now)
	if _, err := pgx.ForEachRow(rows, []any{&id, &fam, &ref}, func() error {
		n := at(ref)
		n.alerts[fam+":"+id], n.fams = true, append(n.fams, fam)
		return nil
	}); err != nil {
		return nil, err
	}
	rows, _ = run(ctx, tx, affectedLifts, families)
	if _, err := pgx.ForEachRow(rows, []any{&ref, &lifts, &fams}, func() error {
		n := at(ref)
		n.lifts, n.fams = lifts, append(n.fams, fams...)
		return nil
	}); err != nil {
		return nil, err
	}
	var (
		cancelled, late int
		station         *string
	)
	rows, _ = run(ctx, tx, affectedCalls, families)
	_, err := pgx.ForEachRow(rows, []any{&station, &cancelled, &late, &fams}, func() error {
		if station == nil {
			at(affectedRealtime).fams = slices.Clone(fams)
			return nil
		}
		n := at(*station)
		n.cancelled, n.late, n.fams = cancelled, late, append(n.fams, fams...)
		return nil
	})
	return by, err
}

// affectedPlacesOf reads the stations the refs name, each with the alerts and
// lifts its refs carry.
func affectedPlacesOf(ctx context.Context, tx pgx.Tx, families []string, by map[string]*affectedRef) (map[string]*transit.Affected, error) {
	refs := make([]string, 0, len(by))
	for r := range by {
		refs = append(refs, r)
	}
	slices.Sort(refs)
	stations := map[string]*transit.Affected{}
	alerts := map[string]map[string]bool{}
	var (
		ref   string
		st    transit.Station
		modes []string
	)
	rows, _ := run(ctx, tx, affectedPlaces, families, refs)
	_, err := pgx.ForEachRow(rows, []any{&ref, &st.ID, &st.Name, &st.Location.Lat, &st.Location.Lon, &st.NationalCode, &st.RegionCode, &modes, &st.Family}, func() error {
		a := stations[st.ID]
		if a == nil {
			st.Modes = transit.MapModes(modes)
			a = &transit.Affected{Station: st}
			stations[st.ID], alerts[st.ID] = a, map[string]bool{}
		}
		n := by[ref]
		a.LiftsOut += n.lifts
		a.Cancelled += n.cancelled
		a.Late += n.late
		for k := range n.alerts {
			alerts[st.ID][k] = true
		}
		a.Alerts = len(alerts[st.ID])
		a.Families = append(a.Families, n.fams...)
		return nil
	})
	return stations, err
}

// stopsNear is today's stops-near probe (STOPS_NEAR_SQL): for each mode of
// $4 in order, the $5 nearest stop families serving it within $3 metres of
// the point ($1 lon, $2 lat), of the feeds of the families $6, each with
// the lines calling at it and its stops' ids.
//
// Each mode of stopModeBranches is read in a branch of its own, the mode a
// literal, and any other mode in the last branch, as the probe read it; a
// mode's row of $4 runs only its own branch (a one-time filter). A literal
// mode lets the planner read the families of rail, S-Bahn, underground and
// tram from their own partial index (viafrei-database 0384,
// transit_stop_modes_geom_<mode>): on the one index over every family the
// nearest-first walk read every bus stop nearer than the mode's n-th
// station and dropped it (#338; 96 % of the families are bus stops). The
// bus branch reads that one index as before, nearest first. Families at
// the same distance are taken by their key (gtfs_feed_key, root_id), in
// each branch's limit and in the rows' order: the same stop in two feeds
// lies at exactly the same distance, and without the key which of the two
// filled the last place hung on the index's page order and the plan.
var stopsNear = named("api_stops_near", stopsNearSQL(stopModeBranches), "float8", "float8", "float8", "text[]", "int", "text[]")

// stopModeBranches are the modes stopsNear reads in a branch of their own:
// the four with a partial index of their own (0384), then the bus, whose
// literal keeps the nearest-first walk of the index over every family.
var stopModeBranches = []string{"rail", "sbahn", "subway", "tram", "bus"}

// stopsNearSQL is stopsNear's statement with a branch for each mode of
// modes and one for every other mode.
func stopsNearSQL(modes []string) string {
	// Each branch reads its mode's n nearest families nearest first from
	// the index (k), only for the n-th distance (c.d), then the families
	// at most that far, a few more than n where families tie at it, and
	// takes n by the distance and the family's key. A key after the
	// distance in the nearest-first read itself ends the index's order on
	// PostgreSQL 16: every family within the radius is sorted instead. The
	// second read finds its families by the n-th distance from the index;
	// the radius is checked on them (is true: the same test, which the
	// planner does not turn into the index's condition in its place).
	const at = `st_point((select $1::float8), (select $2::float8))::geography`
	branch := func(where string) string {
		near := `
     and st_dwithin(t.geom, ` + at + `, (select $3::float8))
     and f.source_feed = any((select $6::text[])::text[])`
		return `
  (select t.gtfs_feed_key, t.root_id, t.name, t.modes, t.lines, t.stop_ids, t.geom, f.source_feed,
          st_distance(t.geom, ` + at + `) metres
   from (select max(k.d) d
         from (select t.geom <-> ` + at + ` d
               from transit_stop_modes t
               join feeds f on f.gtfs_feed_key = t.gtfs_feed_key
               where ` + where + near + `
               order by t.geom <-> ` + at + `
               limit (select $5::int)) k) c
   join transit_stop_modes t on st_dwithin(t.geom, ` + at + `, c.d * 1.01 + 1, false) and t.geom <-> ` + at + ` <= c.d
   join feeds f on f.gtfs_feed_key = t.gtfs_feed_key
   where ` + where + `
     and st_dwithin(t.geom, ` + at + `, (select $3::float8)) is true
     and f.source_feed = any((select $6::text[])::text[])
   order by t.geom <-> ` + at + `, t.gtfs_feed_key, t.root_id
   limit (select $5::int))`
	}
	branches := make([]string, 0, len(modes)+1)
	for _, m := range modes {
		branches = append(branches, branch(`m.mode = '`+m+`' and t.modes @> '{`+m+`}'::text[]`))
	}
	branches = append(branches, branch(`m.mode <> all('{`+strings.Join(modes, ",")+`}'::text[]) and t.modes @> array[m.mode]`))
	return `
select (n.gtfs_feed_key || ':') || n.root_id, n.name, coalesce(n.modes, '{}'), n.metres,
       st_y(n.geom::geometry), st_x(n.geom::geometry), n.source_feed, coalesce(n.lines, '{}'), coalesce(n.stop_ids, '{}')
from unnest((select $4::text[])) with ordinality m(mode, ord)
cross join lateral (` + strings.Join(branches, `
  union all`) + `) n
order by m.ord, n.metres, n.gtfs_feed_key, n.root_id`
}

// stopBoardsCalls reads the departing calls of several stops in one
// statement, as boardCalls reads one station's: $1 the stops' roots, $2
// the listed stop each root belongs to (its index), $3 and $4 the window,
// $5 the families. Each call is its stop's (the first listed whose
// station family holds its stop point); a trip must call somewhere outside
// that stop after it.
//
// The family's stop points are rows (fam: feed, stop, first listed stop),
// not arrays (#338): a call's stop is matched to its row by a hash join on
// (feed, stop), which also gives the call its listed stop. With arrays,
// every call's stop point was looked up in the family's array twice (an
// = ANY filter and array_position, each a scan of the array: 1 263 stop
// points at Alexanderplatz), and the arrays were copied into each joined
// row. The stops are still read by the index from the family's feeds and
// stop ids (keys), one probe each. A root's family is read unordered
// (stationFamilyUnordered): the order of its ids was sorted for nothing.
// A real-time call's feed is checked fresh for that call
// (stopBoardsDepartures), not by listing every fresh feed for each statement.
//
//nolint:misspell // materialized is the SQL keyword
var stopBoardsCalls = named("api_stop_boards_calls", stopBoardsStops+`
select p.ord, d.journey_id, d.stop_point_id, d.call_order, d.line_name, d.transport_mode, d.route_type,
       d.train_number, d.train_category, nullif(btrim(d.board_headsign), ''),
       coalesce(nullif(btrim(d.board_headsign), ''),
                `+stopBoardsLastStop+`),
       d.planned_departure_at, d.platform, d.planned_platform, d.platform_changed, d.realtime, d.realtime_source,
       d.cancelled, d.delay_s, d.expected_departure_at, d.no_forecast, d.source_ref, d.source_refs
from (`+stopBoardsDepartures("(select $3::timestamptz)", "(select $4::timestamptz)")+`) d
join fam p on p.feed = d.board_stop_feed and p.id = d.board_stop
where d.board_stop_feed = any((select y.feeds from keys y)::smallint[])
  and d.board_stop = any((select y.ids from keys y)::text[])
  and d.planned_departure_at >= (select $3::timestamptz) and d.planned_departure_at < (select $4::timestamptz)
  and d.boarding
  and d.source_ref = any((select $5::text[])::text[])
  and d.source_refs <@ (select $5::text[])
  and `+permitted("d")+`
  and exists (`+stopBoardsGoesOn("d.board_feed", "d.board_trip", "d.call_order")+`)
order by d.planned_departure_at, d.journey_id, d.call_order`, "text[]", "int[]", "timestamptz", "timestamptz", "text[]")

// stopBoardsStops are the stop points of the listed stops: $1 their roots, $2
// the stop each belongs to.
//
//nolint:misspell // materialized is the SQL keyword
var stopBoardsStops = `
with grp as materialized (
  select g.ord, m.id member
  from unnest((select $1::text[]), (select $2::int[])) g(root, ord)
  cross join lateral (` + stationFamilyUnordered("g.root") + `) m(id)),
fam as materialized (
  select split_part(g.member, ':', 1)::smallint feed, substr(g.member, strpos(g.member, ':') + 1) id, min(g.ord) ord
  from grp g group by g.member),
keys as materialized (
  select array(select distinct f.feed from fam f) feeds, array(select f.id from fam f) ids)`

// stopBoardsLastStop is the name of the last stop of the call d's trip.
const stopBoardsLastStop = `(select nullif(btrim(ls.name), '') from stop_times lc
                   join stops ls on ls.gtfs_feed_key = lc.gtfs_feed_key and ls.id = lc.stop_id
                  where lc.gtfs_feed_key = d.board_feed and lc.trip_id = d.board_trip and lc.deleted_at is null
                    and ls.deleted_at is null and coalesce(ls.location_type::integer, 0) = 0
                  order by lc.stop_sequence desc limit 1)`

// stopBoardsGoesOn is a call of the trip after its call seq, outside the
// listed stop p.
func stopBoardsGoesOn(feed, trip, seq string) string {
	return `select 1 from stop_times nx
                join stops np on np.gtfs_feed_key = nx.gtfs_feed_key and np.id = nx.stop_id
               where nx.gtfs_feed_key = ` + feed + ` and nx.trip_id = ` + trip + ` and nx.stop_sequence > ` + seq + `
                 and nx.deleted_at is null and np.deleted_at is null and coalesce(np.location_type::integer, 0) = 0
                 and (p.ord, (np.gtfs_feed_key || ':') || np.id) not in (select g.ord, g.member from grp g)`
}

// stopBoardsNext is stopBoardsCalls for a list that shows the first $6
// departures of a stop: the timetable's part of every call of the window is
// read as there (planned), and the real-time figures, which cost as much as
// all the rest, of the calls of a stop's first $6 instants alone (head), a
// superset of the ones shown: an instant gives a board one departure at
// least, whatever rows of it are folded (transit.Board), and their order is
// the timetable's. Of the later calls a stop's lines are told by (their mode:
// transit.StopLines), so the first of each line and mode alone is a row
// there, without its figures. The last column is null for such a row, and for
// one of the head whether its sources may be told, which stopBoardsCalls asks
// of every call: where one may not, the head no longer says what a board
// shows first, and the caller reads that statement instead.
//
// A stop here is a stop place of a listed one (stopPlaceIn): the finest part
// transit.CallStops gives a call to.
//
//nolint:misspell // materialized is the SQL keyword
var stopBoardsNext = named("api_stop_boards_next", stopBoardsStops+`,
points as materialized (
  select f.ord, f.feed, f.id, `+stopPlaceIn("f.id")+` place from fam f),
timed as materialized (
  select p.ord, p.place, s.gtfs_feed_key feed, s.id stop, st.trip_id trip, st.stop_sequence seq, t.route_id route, d.service_date service_day, pl.dep, src.feed source_ref
`+stopBoardsPlanned+`     JOIN points p ON p.feed = s.gtfs_feed_key AND p.id = s.id
  where s.deleted_at is null
    and s.gtfs_feed_key = any((select y.feeds from keys y)::smallint[])
    and s.id = any((select y.ids from keys y)::text[])
    and pl.dep >= (select $3::timestamptz) and pl.dep < (select $4::timestamptz)
    and st.departure is not null and st.pickup_type <> 1
    and src.feed = any((select $5::text[])::text[])),
ways as materialized (
  select r.gtfs_feed_key feed, r.id, COALESCE(NULLIF(btrim(r.short_name), ''), NULLIF(btrim(r.long_name), ''), r.id) line_name,
         contract_transport_mode(r.route_type) transport_mode, r.route_type
  from (select distinct p.feed, p.route from timed p) w
  join routes r on r.gtfs_feed_key = w.feed and r.id = w.route and r.deleted_at is null),
planned as materialized (
  select p.ord, p.feed, p.stop, p.trip, p.seq, p.service_day, p.dep, (((p.feed::text || ':') || p.trip) || ':') || to_char(p.service_day::timestamp with time zone, 'YYYYMMDD') journey_id,
         r.line_name, r.transport_mode, r.route_type, p.source_ref, p.place
  from timed p
  join ways r on r.feed = p.feed and r.id = p.route
  where exists (`+stopBoardsGoesOn("p.feed", "p.trip", "p.seq")+`)),
ranked as materialized (
  select k.ord, k.feed, k.stop, k.trip, k.seq, k.service_day, k.dep, k.journey_id, k.line_name, k.transport_mode, k.route_type, k.source_ref,
         dense_rank() over (partition by k.ord, k.place order by k.dep) <= (select $6::bigint) head,
         row_number() over (partition by k.ord, k.place, k.line_name, k.transport_mode order by k.dep, k.journey_id, k.seq) = 1 opens
  from planned k),
head as materialized (
  select k.ord, k.feed, k.stop, k.trip, k.seq, k.service_day from ranked k where k.head)
select d.ord, d.journey_id, d.stop_point_id, d.call_order, d.line_name, d.transport_mode, d.route_type,
       d.train_number, d.train_category, nullif(btrim(d.board_headsign), ''),
       coalesce(nullif(btrim(d.board_headsign), ''),
                `+stopBoardsLastStop+`),
       d.planned_departure_at, d.platform, d.planned_platform, d.platform_changed, d.realtime, d.realtime_source,
       d.cancelled, d.delay_s, d.expected_departure_at, d.no_forecast, d.source_ref, d.source_refs,
       d.source_refs <@ (select $5::text[]) and `+permitted("d")+`
from (`+stopBoardsHead+`) d
union all
select k.ord, k.journey_id, (k.feed::text || ':') || k.stop, k.seq, k.line_name, k.transport_mode, k.route_type,
       null, null, null, null, k.dep, null, null, false, false, null, false, null, null, false, k.source_ref, array[k.source_ref], null
from ranked k where k.opens and not k.head
order by 12, 2, 4`, "text[]", "int[]", "timestamptz", "timestamptz", "text[]", "bigint")

// stopPlaceIn is transit.StopPlaceOf of the stop id expr, null for none.
func stopPlaceIn(expr string) string {
	return `substring(` + expr + ` from '^([a-z]{2}:[0-9]{5}:[A-Za-z0-9_.-]{1,60})(?:$|[[:space:]:])')`
}

// stopBoardsPlanned is the part of the departure relation the timetable alone
// tells, of the stops s in the window ($3, $4): its stop times, trips and
// service days with the planned instants (pl), its routes left out (ways).
// stopBoardsHead is the whole relation of the calls head names.
var stopBoardsPlanned, stopBoardsHead = func() (string, string) {
	planned := departuresOfWindow("(select $3::timestamptz)", "(select $4::timestamptz)")
	planned = "  " + sliceBetween(planned, stopsOfDeparture, "     LEFT JOIN LATERAL ( WITH run AS (")
	planned = replaceOnce(planned, "     JOIN routes r ON r.gtfs_feed_key = t.gtfs_feed_key AND r.id = t.route_id AND r.deleted_at IS NULL\n", "")
	q := siriRefsOfStop(replaceOnce(departuresOfTrips, siriFresh, freshFeedOfCall))
	for _, r := range [][2]string{
		{" SELECT t.gtfs_feed_key AS board_feed", " SELECT h.ord, t.gtfs_feed_key AS board_feed"},
		{stopsOfDeparture, "   FROM head h\n     JOIN stops s ON s.gtfs_feed_key = h.feed AND s.id = h.stop\n"},
		{stopTimesOfStop, stopTimesOfStop + " AND st.trip_id = h.trip AND st.stop_sequence = h.seq"},
		{serviceDaysOfTrip, serviceDaysOfTrip + " AND d.service_date = h.service_day"},
	} {
		q = replaceOnce(q, r[0], r[1])
	}
	return planned, q
}()

// serviceDaysOfTrip is the departure relation's join of a trip's service days.
const serviceDaysOfTrip = `JOIN gtfs_service_dates d ON d.gtfs_feed_key = t.gtfs_feed_key AND d.service_id = t.service_id`

// stopBoardsDepartures is departuresOfWindow with each real-time call's
// feed checked fresh for that call (freshFeedOfCall), the clock test
// first, as siriFresh read it: listing every fresh feed once (freshFeedsOnce)
// weighs each of the catalogue's feeds (264 on prod, about 7 ms) for each
// statement, where a board's real-time calls come from a few feeds. The
// same calls pass either test.
//
// The stop refs a stop point's estimated timetable is read under (its id,
// its parent, its station's EVA numbers and its bridged pairs: siriRefs) are
// read once per stop point (sref, beside the stop), not once per call (#338):
// the call's lateral unnests them. At Alexanderplatz a 240-minute board has
// 294 stop points and about 1 500 calls, and the refs' four lookups were
// made for each call. A stop of another feed reads none, as the call's
// lateral weighs none of them (s.gtfs_feed_key = 1).
func stopBoardsDepartures(from, to string) string {
	q := replaceOnce(departuresOfWindow(from, to), freshFeedsOnce, freshFeedOfCall)
	return siriRefsOfStop(q)
}

// siriRefsOfStop has the relation q read a stop's stop refs once (sref).
func siriRefsOfStop(q string) string {
	q = replaceOnce(q, "FROM ("+siriRefs+") refs\n", "FROM unnest(sref.refs, sref.bridged) refs(ref, bridged)\n")
	return replaceOnce(q, stopsOfDeparture, stopsOfDeparture+
		"     CROSS JOIN LATERAL ( SELECT array_agg(u.ref) AS refs, array_agg(u.bridged) AS bridged FROM ("+
		siriRefs+") u WHERE s.gtfs_feed_key = 1) sref\n")
}

// stopsOfDeparture is the departure relation's first table, the stop.
const stopsOfDeparture = "   FROM stops s\n"

// siriRefs is the departure relation's union of a stop point's stop refs
// (ref, bridged), as its estimated-timetable lateral reads them.
var siriRefs = sliceBetween(relDeparture, "( SELECT s.id AS ref,", ") refs\n")

// freshFeedOfCall is freshFeedsOnce for the call c's feed alone.
const freshFeedOfCall = `(EXISTS ( SELECT 1
                   FROM feed_checks k_1
                  WHERE k_1.feed_key = c.source_feed AND k_1.checked_at IS NOT NULL AND (k_1.checked_at >= (now() - 3::double precision * make_interval(secs => COALESCE(NULLIF(k_1.cadence_s, 0), 600)::double precision)) OR k_1.paused)))`

// StopCandidates is how many stop families of each mode a read of the stops
// around a point takes before they are folded (transit.stop_candidates).
func (s *Store) StopCandidates() int { return s.stopCandidates }

// StopBoards reads the stops around q.At with their departures
// (features.Transit): the stop pick (transit.PickStops over stopsNear, the
// platforms of a stop read up to transit.StopFoldM beyond the radius), then
// the listed stops' departing calls in one statement (stopBoardsNext, and
// stopBoardsCalls where the question names modes or a source may not be told),
// each stop's board by transit.Board: of the calls that statement read, so its
// rows are the board's, its counts not the window's. A stop cut by the pick
// has no call read. With q.Key the one stop that holds the key is read in
// place of the pick (transit.StopOfKey). A call of a station of two stop
// places is the one's its stop point names (transit.CallStops).
func (s *Store) StopBoards(ctx context.Context, q transit.StopBoardsQuery, families []string) ([]transit.StopBoard, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]transit.StopBoard, error) {
		rows, _ := run(ctx, tx, stopsNear, q.At.Lon, q.At.Lat, float64(q.RadiusM+transit.StopFoldM), transit.StopModes, s.stopCandidates, families)
		near, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (transit.StopNear, error) {
			var v transit.StopNear
			err := r.Scan(&v.Root, &v.Name, &v.Modes, &v.Metres, &v.At.Lat, &v.At.Lon, &v.Family, &v.Lines, &v.StopIDs)
			return v, err
		})
		var stops []transit.NearStop
		if q.Key != "" {
			stops = transit.StopOfKey(near, float64(q.RadiusM), q.Key)
		} else {
			stops = transit.PickStops(near, float64(q.RadiusM), q.Limit)
		}
		if err != nil || len(stops) == 0 {
			return []transit.StopBoard{}, err
		}
		var roots []string
		var ords []int32
		for i, st := range stops {
			for _, r := range transit.StationRoots(st) {
				roots, ords = append(roots, r), append(ords, int32(i))
			}
		}
		stopOf := transit.CallStops(stops, near, float64(q.RadiusM))
		args := []any{roots, ords, q.From, q.From.Add(q.Window), families}
		var calls [][]transit.Departure
		// The first calls of a mode are not the first ones, and where the
		// Trip Updates may not be told, whose figures are nearly every call's,
		// the read of the first ones would be refused and paid for besides. A
		// source of one region's figures is judged by the calls read:
		// elsewhere the first ones do.
		whole := len(q.Modes) > 0 || q.NoTripUpdates
		if !whole {
			calls, whole, err = readBoards(ctx, tx, stopBoardsNext, append(slices.Clone(args), q.PerStop), len(stops), stopOf)
		}
		if whole && err == nil {
			calls, _, err = readBoards(ctx, tx, stopBoardsCalls, args, len(stops), stopOf)
		}
		out := make([]transit.StopBoard, len(stops))
		for i, st := range stops {
			out[i] = transit.StopBoard{Stop: st, Lines: transit.StopLines(st, calls[i]), Board: transit.Board(calls[i], transit.DepartureQuery{From: q.From, Window: q.Window, Modes: q.Modes, Limit: q.PerStop})}
		}
		return out, err
	})
}

// readBoards reads the calls of n listed stops by st (stopBoardsCalls or
// stopBoardsNext), each its stop's by stopOf; refused tells that one of the
// first calls stopBoardsNext reads is of a source that may not be told.
func readBoards(ctx context.Context, tx pgx.Tx, st stmt, args []any, n int, stopOf func(string, int) int) (calls [][]transit.Departure, refused bool, err error) {
	var (
		ord    int32
		v      transit.Departure
		mode   string
		delayS *int
		told   *bool
	)
	into := []any{&ord, &v.JourneyID, &v.StopPointID, &v.CallOrder, &v.Line, &mode, &v.RouteType, &v.TrainNumber,
		&v.Category, &v.Headsign, &v.Destination, &v.PlannedAt, &v.Platform, &v.PlannedPlatform,
		&v.PlatformChanged, &v.Live, &v.Source, &v.Cancelled, &delayS, &v.ExpectedAt, &v.NoForecast,
		&v.Family, &v.Families}
	if st.Name == stopBoardsNext.Name {
		into = append(into, &told)
	}
	calls = make([][]transit.Departure, n)
	rows, _ := run(ctx, tx, st, args...)
	_, err = pgx.ForEachRow(rows, into, func() error {
		refused = refused || told != nil && !*told
		d := v
		d.DelayMin, d.Mode = transit.DelayMinOf(delayS), transit.MapMode(mode)
		if i := stopOf(d.StopPointID, int(ord)); i >= 0 {
			calls[i] = append(calls[i], d)
		}
		// Each row scans into fresh pointers and slices.
		v, delayS, told = transit.Departure{}, nil, nil
		return nil
	})
	return calls, refused, err
}

// platformAccess reads the inventory of the platforms of stations, of the
// EVA numbers $1, of the families $2, as today's PLATFORM_ACCESS_AT_EVAS
// (its open rows, the live view's rule, on the table).
var platformAccess = named("api_platform_access", `
select a.element_id, a.element_kind = 'stop_place', a.stop_place_id, a.station_name, a.quay_name, a.plate_code,
       a.parent_quay_id, a.platform_height_cm::int, a.has_assessment, a.step_free_access, a.wheelchair_access,
       a.tactile_guidance, a.level_access_into_vehicle, a.provider_updated_at, a.source_feed
from station_accessibility a
where a.closed_at is null and a.source_feed = any((select $2::text[])::text[])
  and a.eva_nos && (select $1::text[])::text[]
order by a.stop_place_id, a.element_kind desc, a.element_id
limit 2000`, "text[]", "text[]")

// Platforms reads the platforms of the station numbered evas
// (features.Transit), as DB's station inventory states them.
func (s *Store) Platforms(ctx context.Context, evas, families []string) ([]transit.PlatformRow, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]transit.PlatformRow, error) {
		rows, _ := runLast(ctx, tx, platformAccess, evas, families)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (transit.PlatformRow, error) {
			var v transit.PlatformRow
			err := r.Scan(&v.ElementID, &v.StopPlace, &v.StopPlaceID, &v.StationName, &v.QuayName, &v.PlateCode, &v.ParentQuayID,
				&v.HeightCm, &v.HasAssessment, &v.StepFree, &v.Wheelchair, &v.Tactile, &v.LevelBoarding, &v.UpdatedAt, &v.Family)
			return v, err
		})
	})
}

// stationColumns are the columns of a station's record, of a station s and its
// newest slug g (stationRecordInto reads them).
//
//nolint:misspell // has_travel_center is the column
var stationColumns = func() string {
	columns := []string{"has_parking", "has_bicycle_parking", "has_local_public_transport", "has_public_facilities", "has_locker_system", "has_taxi_rank",
		"has_travel_necessities", "has_wifi", "has_travel_center", "has_railway_mission", "has_db_lounge", "has_lost_and_found", "has_car_rental"}
	flags := func(when string) string {
		cases := make([]string, len(columns))
		for i, c := range columns {
			cases[i] = `case when ` + when + ` s.` + c + ` then '` + transit.FacilityFlags[i] + `' end`
		}
		return `array_remove(array[` + strings.Join(cases, ", ") + `], null)`
	}
	return `s.station_no, s.name, s.eva_no, s.eva_nos, s.ds100, s.ifopt, g.slug, s.street, s.zipcode, s.city, s.federal_state, s.municipality_code,
       s.category::int, s.stepless_access, contract_stop_place_of(s.ifopt), st_y(s.geom::geometry), st_x(s.geom::geometry),
       s.last_seen_at, s.source_id,
       (s.source_id = 'delfi_static' and s.ifopt is not null
        and exists (select 1 from station_metro_osm m where m.dhid = s.ifopt and m.decisive)) osm,
       ` + flags("") + `,
       ` + flags("not") + `,
       s.service_phone, s.mobility_service, s.mobility_staff, s.db_information, s.local_service_staff`
}()

// stationRecord is DB's register row (today's STATION_RECORD_SQL over
// station_index_live, on its tables) of the station $1 names: by register
// number, by EVA number or by the DHID of a stop place id; $2 the families.
// Each test is an index's (the main EVA number is one of eva_nos, an IFOPT
// is a bare DHID: both hold for every open row on prod, 2026-11-25); a
// regular expression over every row took 150 ms.
// A row with no page slug is not on the index, as the live view joins it.
// A timetable station whose page exists only because an underground
// OpenStreetMap station decided it (the catalogue's rule) is answered only
// when $2 holds that match's family, and is marked so (osm).
//
//nolint:misspell // has_travel_center is the column
var stationRecord = named("api_station_record", `
with k as (select substring(regexp_replace((select $1::text), '^[0-9]+:', ''), '`+dhidOf+`') d)
select `+stationColumns+`
from db_stations s
join lateral (select g.slug from station_slugs g where g.station_no = s.station_no order by g.assigned_at desc, g.slug limit 1) g on true
where s.closed_at is null and s.source_id = any((select $2::text[])::text[])
  and (s.station_no = (select $1::text) or s.eva_nos @> array[(select $1::text)] or s.ifopt = (select k.d from k))
  and ('`+transit.OSMStationsFamily+`' = any((select $2::text[])::text[])
       or not (s.source_id = 'delfi_static' and s.ifopt is not null
               and exists (select 1 from station_metro_osm m where m.dhid = s.ifopt and m.decisive)))
order by (s.station_no = (select $1::text)) desc, (s.eva_no = (select $1::text)) desc, (s.source_id = 'db_stada') desc, s.station_no
limit 1`, "text", "text[]")

// closedStation is the record of the station numbered $1 that the register
// lists no more, one primary-key read, and when it closed, told to who would
// have read it open ($2 the families). A closed station's OpenStreetMap match
// may be gone with it, so whether the match alone decided a timetable station
// (stationRecord) can not be told any more: every closed one is told only to
// the match's family.
var closedStation = named("api_closed_station", `
select `+stationColumns+`, s.closed_at
from db_stations s
join lateral (select g.slug from station_slugs g where g.station_no = s.station_no order by g.assigned_at desc, g.slug limit 1) g on true
where s.station_no = (select $1::text) and s.closed_at is not null and s.source_id = any((select $2::text[])::text[])
  and (s.source_id <> 'delfi_static' or '`+transit.OSMStationsFamily+`' = any((select $2::text[])::text[]))`, "text", "text[]")

// ClosedStation reads the last record of the station numbered no and when it
// was closed (features.Transit); nil when it is open or no family of families
// holds it.
func (s *Store) ClosedStation(ctx context.Context, no string, families []string) (rec transit.StationRecord, closed *time.Time, err error) {
	rec, err = ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (transit.StationRecord, error) {
		v, err := stationRecordInto(runRow(ctx, tx, closedStation, no, families), &closed)
		if errors.Is(err, pgx.ErrNoRows) {
			err = nil // open, or not held by these families: an answer
		}
		v.LastReported = &v.SeenAt
		return v, err
	})
	return rec, closed, err
}

// stationRecordInto scans one row of stationColumns, and more after them.
func stationRecordInto(row pgx.Row, more ...any) (transit.StationRecord, error) {
	var (
		v        transit.StationRecord
		lat, lon *float64

		phone, mobility              *string
		mobilityStaff, desk, onLocal []byte
	)
	err := row.Scan(append([]any{&v.StationNo, &v.Name, &v.EVANo, &v.EVANumbers, &v.DS100, &v.IFOPT, &v.Slug, &v.Street, &v.Zipcode,
		&v.City, &v.Land, &v.Municipality, &v.Category, &v.SteplessAccess, &v.StopPlaceID, &lat, &lon, &v.SeenAt, &v.Family, &v.OSMDecided, &v.Flags,
		&v.Lacks, &phone, &mobility, &mobilityStaff, &desk, &onLocal}, more...)...)
	v.ReadService(phone, mobility, mobilityStaff, desk, onLocal)
	if lat != nil && lon != nil {
		v.At = &geo.Point{Lat: *lat, Lon: *lon}
	}
	return v, err
}

// StationRecord reads DB's register row of the station id names
// (features.Transit); transit.ErrNotFound when none.
func (s *Store) StationRecord(ctx context.Context, id string, families []string) (transit.StationRecord, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (transit.StationRecord, error) {
		v, err := stationRecordInto(runRow(ctx, tx, stationRecord, id, families))
		if errors.Is(err, pgx.ErrNoRows) {
			return v, transit.ErrNotFound
		}
		return v, err
	})
}

// stopStations are the register's stations with a page whose stops around
// them may list the stop $1 (a stop place id, "<feed>:<stop id>"): every
// open station with a slug within $2 metres of the stop's family, nearest
// first, each with its point, its own DHID (the page's own stop, never
// listed around it) and, for each mode of $3 in order, the $4 nearest families serving it within $2 metres of its point, of which
// transit.StationStops makes the page's stops. It is the
// platform's read of the stops around a station page (STOPS_NEAR_SQL at the
// station's point, with the board's DHID pairing), asked of each station
// near the stop. Only the stations and the stop families of the
// families $5 are read, by the stop catalogue's rule (catalogueStopStations:
// a station whose page an underground OpenStreetMap match decided only with
// that family), so a stop page is listed under the station the catalogue
// lists it under. The $4 of a mode are ranked as the catalogue ranks them:
// nearest first, then the family's key (gtfs_feed_key, root_id), the stops
// near's rule (#338).
//
//nolint:misspell // materialized is the SQL keyword
var stopStations = named("api_stop_stations", `
with fam as materialized (
  select t.geom
  from stops x
  join transit_stop_modes t on t.gtfs_feed_key = x.gtfs_feed_key and t.root_id = coalesce(x.parent_id, x.id)
  where x.gtfs_feed_key = (select split_part($1::text, ':', 1)::smallint) and x.id = (select substr($1::text, strpos($1::text, ':') + 1))
    and x.deleted_at is null),
fs as materialized (select (`+ruledFamilies("$5::text[]")+`)::text[] f),
fk as materialized (select array(select d.gtfs_feed_key from feeds d cross join fs where d.source_feed = any(fs.f)) k),
near as materialized (
  select s.station_no, g.slug, s.name, s.geom, s.ifopt,
         row_number() over (order by st_distance(s.geom, f.geom), s.station_no) ord
  from fam f
  cross join fs
  join db_stations s on s.closed_at is null and s.geom is not null and st_dwithin(s.geom, f.geom, (select $2::float8))
   and s.source_id = any(fs.f)
   and (not (s.source_id = 'delfi_static' and s.ifopt is not null
             and exists (select 1 from station_metro_osm m where m.dhid = s.ifopt and m.decisive))
        or 'osm_underground_stations' = any(fs.f))
  join lateral (select g.slug from station_slugs g where g.station_no = s.station_no order by g.assigned_at desc, g.slug limit 1) g on true)
select n.ord, n.slug, n.name, st_y(n.geom::geometry), st_x(n.geom::geometry),
       case when n.ifopt is not null then array[n.ifopt] else '{}' end,
       t.root_id, t.name, coalesce(t.modes, '{}'), coalesce(t.stop_ids, '{}'), t.metres, st_y(t.geom::geometry), st_x(t.geom::geometry)
from near n
join (select n.ord, m.mord, t.root_id, t.name, t.modes, t.stop_ids, t.geom, t.gtfs_feed_key, st_distance(t.geom, n.geom) metres,
             row_number() over (partition by n.ord, m.mord order by t.geom <-> n.geom, t.gtfs_feed_key, t.root_id) rn
      from near n
      cross join fk
      join transit_stop_modes t on st_dwithin(t.geom, n.geom, (select $2::float8)) and t.gtfs_feed_key = any(fk.k)
      join unnest((select $3::text[])) with ordinality m(mode, mord) on t.modes @> array[m.mode]) t
  on t.ord = n.ord and t.rn <= (select $4::int)
order by n.ord, t.mord, t.metres, t.gtfs_feed_key, t.root_id`, "text", "float8", "text[]", "int", "text[]")

// StopStation reads the page of the stop id names under the nearest
// station page of the families that lists it among the stops around it of
// the families (features.Transit); nil when none does.
func (s *Store) StopStation(ctx context.Context, id string, families []string) (*transit.StopLink, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (*transit.StopLink, error) {
		type row struct {
			ord  int64
			slug string
			name string
			at   geo.Point
			own  []string
			near transit.StopNear
		}
		rows, _ := run(ctx, tx, stopStations, id, float64(transit.StationAroundM), transit.StopModes, s.stopCandidates, families)
		got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
			var v row
			err := r.Scan(&v.ord, &v.slug, &v.name, &v.at.Lat, &v.at.Lon, &v.own, &v.near.Root, &v.near.Name, &v.near.Modes, &v.near.StopIDs, &v.near.Metres, &v.near.At.Lat, &v.near.At.Lon)
			return v, err
		})
		if err != nil {
			return nil, err
		}
		var stations []transit.StationAround
		for i, r := range got {
			if i == 0 || got[i-1].ord != r.ord {
				stations = append(stations, transit.StationAround{Slug: r.slug, Name: r.name, At: r.at, Own: r.own})
			}
			st := &stations[len(stations)-1]
			st.Near = append(st.Near, r.near)
		}
		_, stop, _ := strings.Cut(id, ":")
		return transit.ListedStop(stations, stop), nil
	})
}

// stationAlerts are the alerts in force at $1 of the families $2 naming a
// stop of $3, or a line of $4 within a Kreis of $5, at most $6, those
// naming a stop first: today's STATION_ALERTS_NEAR_SQL on its table (the
// live view's rule: open, unrestricted), an alert of any feed but the
// primary one only when seen within a day. Each row says the Kreise the alert is placed in
// and how many messages ($7, $8: line and Kreis pairs) are told before the
// limit: those naming a stop of $3 or naming a pair's line placed in its
// Kreis (a message several feeds carry counted once).
//
//nolint:misspell // materialized is the SQL keyword
var stationAlerts = namedOpaque("api_station_alerts", `
with in_force as materialized (
  select a.source_id, a.source_feed, a.alert_id, a.header, a.active_from, a.active_to, a.line_names, a.stop_ids, a.kreise, a.dedupe_key, a.message_ref
  from delfi_service_alerts a
  where a.closed_at is null and coalesce(a.confidentiality, 'noRestriction') = 'noRestriction'
    and a.source_feed = any((select $2::text[])::text[])
    and (a.source_id = 'delfi_rt_sa' or a.last_seen_at > (select $1::timestamptz) - interval '1 day')
    and (jsonb_array_length(a.active_periods) = 0
         or exists (select 1 from jsonb_array_elements(a.active_periods) p
                    where (p->>'start' is null or (p->>'start')::timestamptz <= (select $1::timestamptz))
                      and (p->>'end' is null or (p->>'end')::timestamptz > (select $1::timestamptz))))),
matched as materialized (
  select o.source_id, o.source_feed, o.alert_id, o.header, o.active_from, o.active_to, o.line_names, o.stop_ids, o.kreise, o.dedupe_key, o.message_ref,
         (select g.source_id || ':' || g.alert_id from in_force g
           where g.dedupe_key = o.dedupe_key or (o.message_ref is not null and g.message_ref = o.message_ref)
           order by (g.source_id <> 'delfi_rt_sa'), g.source_id, g.alert_id limit 1) message_key
  from in_force o
  where o.stop_ids && (select $3::text[])::text[] or (o.line_names && (select $4::text[])::text[] and o.kreise && (select $5::text[])::text[]))
select o.source_id || ':' || o.alert_id, o.header, o.active_to, o.line_names, o.stop_ids, o.message_key,
       (select array_agg(distinct g.source_feed order by g.source_feed) from in_force g
         where g.dedupe_key = o.dedupe_key or (o.message_ref is not null and g.message_ref = o.message_ref)),
       o.source_feed, o.kreise,
       (select count(distinct m.message_key) from matched m
         where m.stop_ids && (select $3::text[])::text[]
            or exists (select 1 from unnest((select $7::text[])::text[], (select $8::text[])::text[]) p(kreis, line)
                        where p.kreis = any(m.kreise) and p.line = any(m.line_names)))::int
from matched o
order by (case when o.stop_ids && (select $3::text[])::text[] then 0 else 1 end), o.active_from desc nulls last, o.source_id, o.alert_id
limit (select $6::int)`, "timestamptz", "text[]", "text[]", "text[]", "text[]", "int", "text[]", "text[]")

// StationAlerts reads the alerts in force near a station (features.Transit).
// Nothing is read where the kept names of the alerts in force (WithNearLists) say
// that none of them names a stop of q or a line of q in its Kreis.
func (s *Store) StationAlerts(ctx context.Context, q transit.StationAlertsQuery, families []string) ([]transit.StationAlertRow, error) {
	if names, ok := nearListOf(ctx, s, s.alertNamesKept, families, s.readAlertNames); ok && s.nearAskedNow(q.Now) && names.none(q) {
		return []transit.StationAlertRow{}, nil
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]transit.StationAlertRow, error) {
		kreise, lines := make([]string, len(q.Told)), make([]string, len(q.Told))
		for i, p := range q.Told {
			kreise[i], lines[i] = p.Kreis, p.Line
		}
		rows, _ := run(ctx, tx, stationAlerts, q.Now, families, q.IDs, q.Lines, q.Kreis, q.Limit, kreise, lines)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (transit.StationAlertRow, error) {
			var v transit.StationAlertRow
			err := r.Scan(&v.ID, &v.Header, &v.Until, &v.Lines, &v.StopIDs, &v.MessageKey, &v.CarriedBy, &v.Family, &v.Kreise, &v.Messages)
			return v, err
		})
	})
}

// stopSurveys are the step-free survey rows of the families $2 filed under
// a stop DHID of $1, as the platform's stations card reads them
// (BFRK_AT_STOPS_SQL, on its table: the open rows), each with what it
// counted, by DHID, then family.
var stopSurveys = named("api_stop_surveys", `
select b.source_feed, b.dhid, b.validated, b.lifts, b.ramps, b.platforms_guidance,
       b.platforms_level_boarding, b.platforms_ramp_boarding, b.platforms_limited_boarding, b.platforms_no_step_free, b.step_free
from bfrk_stops b
where b.closed_at is null and b.dhid = any((select $1::text[])::text[])
  and b.source_feed = any((select $2::text[])::text[])
order by b.dhid, b.source_feed`, "text[]", "text[]")

// StopSurveys reads the step-free survey rows filed under dhids
// (features.Transit).
func (s *Store) StopSurveys(ctx context.Context, dhids, families []string) ([]transit.SurveyRow, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]transit.SurveyRow, error) {
		rows, _ := runLast(ctx, tx, stopSurveys, dhids, families)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (transit.SurveyRow, error) {
			var v transit.SurveyRow
			err := r.Scan(&v.Family, &v.DHID, &v.Validated, &v.Lifts, &v.Ramps, &v.Guidance, &v.Level, &v.RampBoarding, &v.Limited, &v.NoBoard, &v.StepFree)
			return v, err
		})
	})
}

// stopPlaceOfKey is the platform's stop place of the station whose DHID is
// key (contract_stop_place_of: the timetable's station, or the stop with no
// parent, whose id is the DHID or starts with it), as a subquery of one
// column, stop_place_id, and at most one row: the same lookup on the same
// index, without a call per station of the function, which runs as its
// owner under its own search path (on prod a tenth of the national
// accessibility summary). A null key finds none.
func stopPlaceOfKey(key string) string {
	return `select '1:' || s.id as stop_place_id
    from stops s
    where s.gtfs_feed_key = 1 and s.deleted_at is null
      and (s.id = ` + key + ` or (s.id ~>=~ (` + key + ` || ':') and s.id ~<~ (` + key + ` || ';')))
      and (s.location_type = 1 or (s.location_type = 0 and s.parent_id is null))
    order by (s.id = ` + key + `) desc, s.id
    limit 1`
}

// stationDHID is the DHID of the station reference in ref (its dhid: prefix
// dropped, then country, district and number): null when it names none.
func stationDHID(ref string) string {
	return `substring(` + ref + `, '^(?:dhid:)?([a-z]{2}:[0-9]{5}:[0-9]+)')`
}

// lineColours reads the line colours of trips ($1 their feeds, $2 their
// ids, in step): each trip's route's colour and text colour as the
// timetable states them (the loader keeps a routes file column the table
// has none for in extras), on the trips' and routes' keys. A trip
// the timetable no longer holds answers no row.
var lineColours = named("api_line_colours", `
select j.feed, j.trip, nullif(btrim(r.extras->>'route_color'), ''), nullif(btrim(r.extras->>'route_text_color'), '')
  from unnest($1::smallint[], $2::text[]) j(feed, trip)
  join trips t on t.gtfs_feed_key = j.feed and t.id = j.trip and t.deleted_at is null
  join routes r on r.gtfs_feed_key = t.gtfs_feed_key and r.id = t.route_id and r.deleted_at is null`, "smallint[]", "text[]")

// tripKey is a trip of the timetable: its feed and its id.
type tripKey struct {
	feed int16
	trip string
}

// lineColoursOf are a trip's line colours, as transit.LineColour states
// them.
type lineColoursOf struct{ line, text *string }

// LineColours sets the line colours of each departure of boards
// (lineColours, as transit.LineColour states them), in one read of every
// trip they name; nothing is read when they name none.
func (s *Store) LineColours(ctx context.Context, boards ...[]transit.Departure) error {
	seen := map[tripKey]bool{}
	var (
		feeds []int16
		trips []string
	)
	for _, b := range boards {
		for _, d := range b {
			if k, ok := tripOf(d.JourneyID); ok && !seen[k] {
				seen[k] = true
				feeds, trips = append(feeds, k.feed), append(trips, k.trip)
			}
		}
	}
	if len(trips) == 0 {
		return nil
	}
	of, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[tripKey]lineColoursOf, error) {
		of := map[tripKey]lineColoursOf{}
		rows, _ := run(ctx, tx, lineColours, feeds, trips)
		var (
			k          tripKey
			line, text *string
		)
		_, err := pgx.ForEachRow(rows, []any{&k.feed, &k.trip, &line, &text}, func() error {
			of[k] = lineColoursOf{transit.LineColour(line), transit.LineColour(text)}
			return nil
		})
		return of, err
	})
	if err != nil {
		return err
	}
	for _, b := range boards {
		for i := range b {
			if k, ok := tripOf(b[i].JourneyID); ok {
				b[i].LineColor, b[i].LineTextColor = of[k].line, of[k].text
			}
		}
	}
	return nil
}

// tripOf is the trip a journey id names (transit.TripOfJourney), its set
// as the timetable keys it.
func tripOf(journey string) (tripKey, bool) {
	feed, trip, ok := transit.TripOfJourney(journey)
	if !ok {
		return tripKey{}, false
	}
	f, err := strconv.ParseInt(feed, 10, 16)
	if err != nil {
		return tripKey{}, false
	}
	return tripKey{int16(f), trip}, true
}
