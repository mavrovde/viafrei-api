//go:build integration

package store_test

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// platformlessFamilies are every family the register holds.
const platformlessFamilies = `(select array_agg(source_ref order by source_ref) from public.contract_sources)`

// facilityStops are a stop none knows and the fixture's stops the stations'
// equipment is filed under.
const facilityStops = `(select array_agg(gtfs_feed_key::text || ':' || id order by gtfs_feed_key, id) || '{1:none}'::text[] from public.stops where deleted_at is null and location_type = 1
      and (id in (select ifopt from public.db_stations) or id in (select stop_place_id from public.station_equipment)))`

// platformlessCases are the argument sets of each named statement that has
// no platform statement to compare with (store.NoPlatformRead): every one
// has its cases, so none escapes the plan checks the parity gives the rest.
var platformlessCases = map[string]func(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any{
	// The planted board's instant and a month on, under the cache window of
	// 30 minutes and of a month.
	"api_fuel_summary": func(*testing.T, context.Context, *pgx.Conn) [][]any {
		return [][]any{{fuelBoardAt, int64(1800)}, {fuelBoardAt, int64(86400 * 30)}, {fuelBoardAt.Add(720 * time.Hour), int64(1800)}}
	},
	"api_schema_facts": casesOf(`select`),
	// Points near the planted centre, one far from all, and none.
	"api_municipality_near_each": casesOf(`select '{planten,keiner,nirgends}'::text[], '{-41.1,-41.2,0}'::float8[], '{79.1,79.15,0}'::float8[], 25000::float8, 20000::float8, '{bkg_gvisys}'::text[]
	                             union all select '{}'::text[], '{}'::float8[], '{}'::float8[], 25000, 20000, '{bkg_gvisys}'::text[]`),
	"api_town_near_each": casesOf(`select array_agg(x.lon), array_agg(x.lat), 5000::float8, ` + platformlessFamilies + ` from (select st_x(geom::geometry) lon, st_y(geom::geometry) lat from public.osm_addresses where closed_at is null order by id limit 5) x
	                             union all select '{0}'::float8[], '{30}'::float8[], 5000, ` + platformlessFamilies),
	"api_parking_site_points": casesOf(`select array_agg(distinct source_feed) from public.parking_facilities union all select '{}'::text[]`),
	// The towns of a whole name and of a beginning, in an area, and none.
	"api_station_towns": casesOf(`select '{planten}'::text[], '{}'::text[], '' union all select '{}'::text[], '{planten}'::text[], '99999'
	                             union all select '{}'::text[], '{}'::text[], ''`),
	"api_stations_of_dhid": casesOf(`select ` + platformlessFamilies + `, array_agg(x.id) from (select id from public.stops where gtfs_feed_key = 1 and deleted_at is null order by id limit 5) x
	                             union all select ` + platformlessFamilies + `, '{}'::text[]`),
	"api_stops_served": casesOf(`select array_agg(x.id) from (select '1:' || id id from public.stops where gtfs_feed_key = 1 and deleted_at is null order by id limit 5) x union all select '{}'::text[]`),
	// Names of which one is borne, and none that is.
	"api_place_junction_of_names": casesOf(`select '{"planter kreuz","kreuz planten"}'::text[], ` + platformlessFamilies + ` union all select '{}'::text[], ` + platformlessFamilies),
	"api_place_stop_of_names":     casesOf(`select '{"markt planten","planten markt"}'::text[], ` + platformlessFamilies + ` union all select '{}'::text[], ` + platformlessFamilies),
	"api_train_kinds":             casesOf(`select '{279,2011}'::text[], '{db_timetables}'::text[] union all select '{}'::text[], '{db_timetables}'::text[]`),
	// The reads near a point with every road of the sweeps, and with none.
	"api_area_situations_sweeps": sweptCases(areaSituationCases),
	"api_area_messages_sweeps":   sweptCases(areaMessageCases),
	"api_sweep_places":           casesOf(`select max(observed_at), 90::float8 from public.autobahn_sweeps`),
	"api_open_alert_names":       casesOf(`select now(), w.s from (values (90::float8), (900)) w(s)`),
	"api_family_rulings":         casesOf(`select`),
	// The first twenty trips of the timetable, and trips it holds none of.
	"api_line_colours": casesOf(`select array_agg(t.gtfs_feed_key::int order by t.gtfs_feed_key, t.id), array_agg(t.id order by t.gtfs_feed_key, t.id)
	                               from (select gtfs_feed_key, id from public.trips where deleted_at is null order by gtfs_feed_key, id limit 20) t
	                             union all select array[0, 1], array['no-such-trip', 'x']`),
	"api_bound_value_log": casesOf(`select`),
	// Keys with a slug, one without and none at all.
	"api_town_slugs": casesOf(`select array(select ags from place_slugs order by ags limit 3) || '00000000'::text
	                           union all select '{}'::text[]`),
	// A stretch of a road: the road's statements' cases, with its junctions.
	"api_road_situations_stretch":    roadSituationStretchCases,
	"api_road_messages_stretch":      roadMessageStretchCases,
	"api_lamp_warnings_road_stretch": lampRoadStretchCases,
	"api_states_road_stretch":        statesRoadStretchCases,
	// The three stops with the most departures of an hour, from its start: a
	// board of one departure a stop, and one of as many as a page shows.
	"api_stop_boards_next": casesOf(`select array_agg(x.stop order by x.stop), array_agg(x.n::int order by x.stop), x.at, x.at + w.w, ` + platformlessFamilies + `, p.n
  from (select v.at, v.stop, row_number() over (partition by v.at order by v.calls desc, v.stop) n, sum(v.calls) over (partition by v.at) all_calls
          from (select date_trunc('hour', ((d.service_date + time '12:00') at time zone 'Europe/Berlin') - interval '12 hours' + st.departure) at,
                       sp.gtfs_feed_key::text || ':' || coalesce(sp.parent_id, sp.id) stop, count(*) calls
                  from public.stop_times st
                  join public.stops sp on sp.gtfs_feed_key = st.gtfs_feed_key and sp.id = st.stop_id and sp.deleted_at is null
                  join public.trips t on t.gtfs_feed_key = st.gtfs_feed_key and t.id = st.trip_id and t.deleted_at is null
                  join public.gtfs_service_dates d on d.gtfs_feed_key = t.gtfs_feed_key and d.service_id = t.service_id
                 where st.departure is not null and st.deleted_at is null
                 group by 1, 2) v
         order by all_calls desc, v.at, n limit 3) x
 cross join (values (interval '1 hour'), (interval '6 hours')) w(w) cross join (values (1::bigint), (15::bigint)) p(n)
 group by x.at, w.w, p.n`),
	"api_board_arrivals": casesOf(`select x.stop_place_id, x.at, x.at + w.w, ` + platformlessFamilies + `
  from (select p.gtfs_feed_key::text || ':' || p.id stop_place_id,
               ((d.service_date + time '12:00') at time zone 'Europe/Berlin') - interval '12 hours' + st.arrival as at
          from public.stop_times st
          join public.stops sp on sp.gtfs_feed_key = st.gtfs_feed_key and sp.id = st.stop_id
          join public.stops p on p.gtfs_feed_key = sp.gtfs_feed_key and p.id = coalesce(sp.parent_id, sp.id)
          join public.trips t on t.gtfs_feed_key = st.gtfs_feed_key and t.id = st.trip_id
          join public.gtfs_service_dates d on d.gtfs_feed_key = t.gtfs_feed_key and d.service_id = t.service_id
         where st.arrival is not null and st.stop_sequence > 1 and st.deleted_at is null
         order by 2, 1 limit 3) x
  cross join (values (interval '1 minute'), (interval '3 hours')) w(w)
  union all select '0:none', now(), now() + interval '1 hour', ` + platformlessFamilies),
	"api_register_probe":       casesOf(`select`),
	"api_register_differences": casesOf(`select`),
	"api_register_rows":        casesOf(`select`),
	"api_source_answers":       casesOf(`select`),
	// The API's own checks of the places' sources, and the recommendations
	// of every family and of none.
	"api_register_unlisted":       casesOf(`select`),
	"api_location_address_source": casesOf(`select`),
	"api_recommendation_ids":      casesOf(`select ` + platformlessFamilies + ` union all select '{}'::text[]`),
	// Every family, a few and none.
	"api_source_legal": casesOf(`select f from (select array_agg(source_ref) f from public.contract_sources union all select '{}'::text[]
	       union all select array_agg(source_ref) from (select source_ref from public.contract_sources order by source_ref limit 3) x) x`),
	"api_provenance_static_probe": casesOf(`select`),
	// Every language the API answers, and one without notes.
	"api_provenance_static": casesOf(`select l from (values ('de'), ('en'), ('fr')) l(l)`),
	// Every family, a few, one no status names and none.
	"api_provenance_fresh": casesOf(`select f from (select array_agg(source_ref) f from public.contract_sources union all select '{}'::text[]
       union all select array_agg(source_ref) from (select source_ref from public.contract_sources order by source_ref limit 3) x
       union all select '{nope}'::text[]) v`),
	"api_charging_feed_register": casesOf(`select ` + platformlessFamilies + ` union all select '{}'::text[]`),
	// The planted stops' DHIDs with one no survey lists, and none; every
	// survey family, and one.
	// The planted sites' point, one 2 km off and one far from all; the
	// radius of the default and a small one; the family and none.
	"api_parking_nearest_charging": casesOf(`select lo, la, r, f from (values ('{-19.7,-19.7,-19.7}'::float8[], '{74.7,74.719,74.8}'::float8[]), ('{}'::float8[], '{}'::float8[])) p(lo, la)
  cross join (values (500::float8), (50::float8)) r(r)
  cross join (values ('{charge_alpha}'::text[]), ('{charge_alpha,charge_beta}'::text[])) f(f)`),
	// The fixture's stations with facilities and one stop none knows, that
	// stop alone, and none.
	"api_stations_by_ids": casesOf(`select s.s, ` + platformlessFamilies + ` from (values (` + facilityStops + `), ('{1:none}'::text[]), ('{}'::text[])) s(s)`),
	"api_stops_facilities": casesOf(`select s.s, ` + platformlessFamilies + `, a.a from (values (` + facilityStops + `), ('{1:none}'::text[]), ('{}'::text[])) s(s)
  cross join (values (now()), (now() + interval '10 days')) a(a)`),
	"api_stop_surveys": casesOf(`select d, f from (values ('{de:99998:1,de:99998:2,de:99998:9}'::text[]), ('{}'::text[])) d(d)
  cross join (values ('{bfrk_spnv,bfrk_oepnv,dresden_bf_haltestellen,muenster_bf_haltestellen,vbb_haltestellenzugaenge}'::text[]),
                     ('{vbb_haltestellenzugaenge}'::text[])) f(f)`),
	"api_stop_stations": func(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
		t.Helper()
		var ids []string
		if err := c.QueryRow(ctx, `select coalesce(array_agg(k order by k), '{}') from (
  select gtfs_feed_key::text || ':' || id k from public.stops where deleted_at is null order by 1 limit 12) x`).Scan(&ids); err != nil {
			t.Fatal(err)
		}
		out := [][]any{}
		fams := platformlessFamilyList(t, ctx, c)
		for _, id := range append(ids, "0:none") {
			for _, f := range [][]string{fams, {}} {
				out = append(out, []any{id, float64(transit.StationAroundM), transit.StopModes, 48, f})
			}
		}
		return out
	},
	"api_state_events_english": casesOf(`select ` + platformlessFamilies + `, now(), l.l from (values ('de'), ('08'), ('09'), ('11')) l(l)`),
	"api_address_objects": func(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
		fams := platformlessFamilyList(t, ctx, c)
		out := [][]any{}
		for _, at := range [][2]float64{{13.405, 52.52}, {-25, 72}} {
			for _, n := range []string{"1", "1a"} {
				out = append(out, []any{[]float64{at[0]}, []float64{at[1]}, n, fams})
			}
		}
		return out
	},
	"api_address_nearest_door": func(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
		return [][]any{{[]float64{13.405, -25, -24.9995}, []float64{52.52, 72, 72}, platformlessFamilyList(t, ctx, c)}}
	},
	"api_postcode_centre": func(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
		fams := platformlessFamilyList(t, ctx, c)
		return [][]any{{fams, "99971"}, {fams, "99970"}, {fams, "10115"}}
	},
	// Three open places of interest of the fixture and a key of none.
	"api_poi_by_key": func(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
		fams := platformlessFamilyList(t, ctx, c)
		rows, _ := c.Query(ctx, `(select p.id from public.osm_pois p where p.closed_at is null order by p.id limit 3) union all select 0::int8`)
		keys, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			t.Fatal(err)
		}
		out := make([][]any, len(keys))
		for i, k := range keys {
			out[i] = []any{[]int64{k}, fams}
		}
		return out
	},
	// The planted places by a text of one letter and of two that some hold and
	// one none does, near them and anywhere.
	"api_place_poi_near_one":     shortTextCases(true, "k", "ж"),
	"api_place_poi_near_two":     shortTextCases(true, "a1", "жж"),
	"api_place_poi_anywhere_one": shortTextCases(false, "k", "ж"),
	"api_place_poi_anywhere_two": shortTextCases(false, "a1", "жж"),
	// The planted places and a key of none; a point near a planted address and
	// one near none; the planted charging sites and one of none.
	"api_place_facts": casesOf(`select array_agg(p.id) from public.osm_pois p union all select '{0}'::int8[]`),
	"api_near_streets": func(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
		fams := platformlessFamilyList(t, ctx, c)
		return [][]any{{[]float64{factsAt.Lon, 0}, []float64{factsAt.Lat, 0}, fams}, {[]float64{0}, []float64{0}, fams}}
	},
	"api_postcode_town": func(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
		fams := platformlessFamilyList(t, ctx, c)
		return [][]any{{-26.1, 72.6, fams}, {-28.0, 74.0, fams}}
	},
	"api_district_by_geoname": func(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
		fams := platformlessFamilyList(t, ctx, c)
		return [][]any{{fams, "2950001"}, {fams, "2950003"}, {fams, "2950010"}, {fams, "999999999"}}
	},
	"api_feeding_holdings": casesOf(`select now() union all select now() - interval '1 day'`),
	// Every map station's IFOPT and none, of every family, of the
	// register's alone and of none.
	"api_map_rail_delays": casesOf(`select f.f, i.i from (values (` + platformlessFamilies + `), ('{db_stada}'::text[]), ('{}'::text[])) f(f),
		(values ((select coalesce(array_agg(ifopt order by ifopt), '{}') from public.db_stations where ifopt is not null)), ('{}'::text[])) i(i)`),
	"api_area_punctuality_snapshot": casesOf(`select a.a, ` + platformlessFamilies + ` from (values ('de'), ('08'), ('09'), ('11'), ('09162'), ('08111'), ('11000'), ('none0')) a(a)`),
	"api_punctuality_snapshot_age":  casesOf(`select`),
	"api_location_land_area": casesOf(`select p.lat, p.lon, ` + platformlessFamilies + `
from (values (52.52::float8, 13.405::float8), (74.5, -19.5), (74.7, -19.7), (47.0, 6.0)) p(lat, lon)`),
	// The reader's own statements in this database, one run first so there
	// is one, and an identifier no statement has.
	"api_ops_statement_counters": func(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
		t.Helper()
		var ids []int64
		if _, err := c.Exec(ctx, `select 1`); err != nil {
			t.Fatal(err)
		}
		if err := c.QueryRow(ctx, `select coalesce(array_agg(s.queryid order by s.queryid), '{}') from public.pg_stat_statements(false) s
 where s.userid = (select oid from pg_catalog.pg_roles where rolname = current_user)
   and s.dbid = (select oid from pg_catalog.pg_database where datname = current_database())`).Scan(&ids); err != nil {
			t.Fatal(err)
		}
		return [][]any{{ids}, {[]int64{0}}}
	},
	"api_ops_relation_sizes": casesOf(`select array['public.stops', 'pg_catalog.pg_class', 'public.none']::text[] union all select '{}'::text[]`),
	// The road's parking scope over the road list's own arguments, the
	// gated families ($11) in the limit's place. The (road, line) rows are
	// one per branch of the road's where, not every road of the fixture: a
	// road that holds sites (the one holding the most, so the variants find
	// rows) and one that holds none (A0), each with the road's line (the
	// corridor's branch) and without it. Every road the fixture holds takes
	// the same branch, so more of them prove nothing more, and each one cost
	// its six variants under both audiences a custom plan each (~10 ms of
	// planning against ~1 ms of execution on the fixture): the leaf grew
	// with the fixture's roads to TST-012's bound (60 cases, 2.01 s on CI).
	// Each row runs every variant, the clocks taken in turn rather than
	// multiplied with them: a row's ordinal plus a variant's picks the
	// clock, so each variant runs under each clock over the rows (one clock
	// on one row, the other on the next) and both clocks run under both
	// plans. The ordinals follow an explicit order.
	"api_parking_road_scope": casesOf(`with fam as (select array_agg(distinct f) f from (select source_feed f from public.parking_facilities union select source_feed from public.parking_facilities_bysa
       union select source_feed from public.parking_facilities_odbl union select source_feed from public.parking_facilities_sid) x),
occ as (select array_agg(distinct f) f from (select source_feed f from public.parking_occupancy union select source_feed from public.parking_occupancy_odbl
       union select source_feed from public.parking_occupancy_sid) x),
am as (select coalesce((select facilities[1:1] from public.parking_facilities where cardinality(facilities) > 0 limit 1), '{x}') a),
pt as (select r.road, l.line, row_number() over (order by r.road, l.line nulls last) rn
         from (select road from (select road from public.parking_facilities where road is not null group by road order by count(*) desc, road limit 1) x
               union select 'A0') r(road),
              (select encode(st_asewkb(st_makeline(st_pointonsurface(geom::geometry) order by id)), 'hex') line from public.parking_facilities where geom is not null union all select null) l),
t as (select row_number() over (order by t) - 1 i, count(*) over () n, t from (select now() t union select max(observed_at) - interval '1 second' from public.parking_occupancy) x)
select 0::float8, 0::float8, fam.f, v.occ, 0::float8, v.free, t.t, v.k, v.am, pt.road, pt.line, v.w, '{}'::text[], '{}'::bigint[], '{}'::bigint[]
from pt, fam, occ, am, lateral (values (1, occ.f, 0, null::text, null::text[], occ.f[1:1]), (2, occ.f, 1, null, null, occ.f), (3, occ.f, 0, 'truck', null, '{}'),
  (4, occ.f, 0, null, am.a, '{}'), (5, '{}'::text[], 0, null, null, '{}')) v(o, occ, free, k, am, w), t
where t.i = (pt.rn + v.o) % t.n
order by pt.rn, v.o`),
	// The site's pages' reads (each asserted by its own test, see
	// store.NoPlatformRead), over the arguments their callers pass.
	"api_affected_records": casesOf(`with f as (select ` + platformlessFamilies + ` f),
i as (select coalesce(array_agg('1:' || x.ifopt order by x.ifopt), '{}') || '{1:none}'::text[] i
        from (select distinct ifopt from public.db_stations where ifopt is not null order by 1 limit 12) x)
select i.i, f.f from i, f union all select i.i, '{}'::text[] from i`),
	"api_stations_near_named": func(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
		// a point beside each of a dozen open register stations, and one
		// in Berlin; under 400 m and 5 km, and no family
		lat, lon := []float64{52.52}, []float64{13.405}
		rows, err := c.Query(ctx, `select st_y(geom::geometry), st_x(geom::geometry) + 0.001 from public.db_stations
  where geom is not null and closed_at is null order by station_no limit 12`)
		if err != nil {
			t.Fatal(err)
		}
		var y, x float64
		if _, err := pgx.ForEachRow(rows, []any{&y, &x}, func() error {
			lat, lon = append(lat, y), append(lon, x)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		fams := platformlessFamilyList(t, ctx, c)
		return [][]any{{lat, lon, 400.0, fams}, {lat, lon, 5000.0, fams}, {lat, lon, 400.0, []string{}}}
	},
	"api_catalogue_charging": casesOf(`select f.f, v.l, v.o from (select ` + platformlessFamilies + ` f union all select '{}'::text[]) f,
  (values (50, 0), (1, 1), (5, 1000000)) v(l, o)`),
	"api_catalogue_fuel": casesOf(`select f.f, v.l, v.o from (select ` + platformlessFamilies + ` f union all select '{}'::text[]) f,
  (values (50, 0), (1, 1), (5, 1000000)) v(l, o)`),
	"api_catalogue_stop_stations": casesOf(`select f.f, 400.0::float8, '{rail,sbahn,subway,tram,bus}'::text[], 48
  from (select ` + platformlessFamilies + ` f union all select '{}'::text[]) f`),
	"api_catalogue_exits": func(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
		fams := platformlessFamilyList(t, ctx, c)
		return [][]any{{fams, exitNow}, {fams, time.Now()}, {fams, exitNow.Add(-400 * 24 * time.Hour)}, {[]string{}, exitNow}}
	},
	"api_translation_read": casesOf(`select v.l, v.m, v.k from (values
  ('fr', 'opus-mt-de-fr@0123456789ab', (select coalesce(array_agg(key), '{}') from (select key from public.translation_cache limit 20) k)),
  ('ru', 'opus-mt-de-en@0123456789ab', '{}'::text[])) v(l, m, k)`),
	// every family and none, the messages of the last day and of the last
	// year, and a limit of one
	"api_new_messages": casesOf(`select f.f, v.t, v.s, v.n from (select ` + platformlessFamilies + ` f union all select '{}'::text[]) f,
  (values (now(), now() - interval '1 day', 500), (now(), now() - interval '1 year', 500), (now(), now() - interval '1 year', 1)) v(t, s, n)`),
	"api_street_near_each": casesOf(`select v.k, v.x, v.y, v.m from (values
  (array['0', '1'], array[(select st_x(a.geom::geometry) from public.osm_addresses a where a.closed_at is null order by a.id limit 1), 9.5]::float8[],
   array[(select st_y(a.geom::geometry) from public.osm_addresses a where a.closed_at is null order by a.id limit 1), 51.3]::float8[], 150.0::float8),
  ('{}'::text[], '{}'::float8[], '{}'::float8[], 150.0::float8)) v(k, x, y, m)`),
	"api_names_near": casesOf(`select v.w, v.f, v.x, v.y, v.s, v.p from (values
  ('{}'::text[], '{}'::text[], 9.5::float8, 51.3::float8, 500.0::float8, 10000.0::float8)) v(w, f, x, y, s, p)
  union all
  select array[a.street], array[lower(a.street)], st_x(a.geom::geometry), st_y(a.geom::geometry), 500.0, 10000.0
    from (select * from public.osm_addresses where closed_at is null order by id limit 1) a
  union all
  select array[g.name], array[g.name_norm], st_x(g.geom::geometry), st_y(g.geom::geometry), 500.0, 10000.0
    from (select * from public.gazetteer_places where closed_at is null and kind = 'city' and geom is not null order by id limit 1) g`),
	"api_catalogue_places": casesOf(`select f.f, v.l, v.o, v.p, v.c from (select ` + platformlessFamilies + ` f union all select '{}'::text[]) f,
  (values (50, 0, 10000, 3000), (5, 0, 100000, 3000), (5, 100000, 0, 2147483647), (50, 0, 0, 2147483647)) v(l, o, p, c)`),
	"api_catalogue_roads": casesOf(`select f.f, v.t, v.d, v.c from (select ` + platformlessFamilies + ` f union all select '{}'::text[]) f,
  (values (now(), 30, 3.0::float8), (now() - interval '1 day', 1, 1.0::float8)) v(t, d, c)`),
	// the lasting roads of each kind and a pattern no number has, every
	// family and none; a federal road, a Land's and one of no number, by the
	// distances of roads.lasting_*
	"api_roads_lasting": casesOf(`select f.f, v.p, 15000.0::float8 from (select ` + platformlessFamilies + ` f union all select '{}'::text[]) f,
  (values ('^B[1-9][0-9]{0,3}[A-Za-z]?$'), ('^L[1-9][0-9]{0,3}[A-Za-z]?$'), ('^S[1-9][0-9]{0,3}[A-Za-z]?$'), ('^X$')) v(p)`),
	"api_road_facts_kinds": casesOf(`select ` + platformlessFamilies + ` union all select '{}'::text[] union all select '{charge_alpha}'::text[]`),
	"api_road_facts_points": casesOf(`select f.f, v.n, 15000.0::float8, 800.0::float8 from (select ` + platformlessFamilies + ` f union all select '{}'::text[]) f,
  (values ('{B9801,B9801}'::text[]), ('{L9801,L9801}'::text[]), ('{B9899,B9899}'::text[])) v(n)`),
	"api_road_facts_objects": casesOf(`select f.f, v.c, 250.0::float8, v.n, v.la, v.lo from (select ` + platformlessFamilies + ` f union all select '{}'::text[]) f,
  (values ('{980011,980012,980013,980021,980031}'::int4[], 5, '{}'::float8[], '{}'::float8[]), ('{980011,980021}'::int4[], 1, '{56.021}', '{5.0}'), ('{}'::int4[], 5, '{56.021,55.0}', '{5.0,5.0}')) v(c, n, la, lo)`),
	"api_roads_messages":        casesOf(`select f.f, 15000.0::float8, v.p from (select ` + platformlessFamilies + ` f union all select '{}'::text[]) f, (values ('^\s*B'), ('^\s*L'), ('^\s*S'), ('^X')) v(p)`),
	"api_road_facts_messages":   casesOf(`select f.f, 15000.0::float8, v.k, 800.0::float8 from (select ` + platformlessFamilies + ` f union all select '{}'::text[]) f, (values ('L9803'), ('L9804'), ('B9899')) v(k)`),
	"api_catalogue_states_tick": casesOf(`select ` + platformlessFamilies + ` union all select '{}'::text[]`),
	// the energy index: whole reads without an argument but the instant, and
	// what is read of the sites and stations chosen from it
	"api_index_towns":           casesOf(`select`),
	"api_index_charging_pages":  casesOf(`select`),
	"api_index_charging_sites":  casesOf(`select 'charge_alpha'`),
	"api_index_charging_points": casesOf(`select now(), 'charge_alpha' union all select now() + interval '1 year', 'charge_alpha'`),
	"api_index_fuel_stations":   casesOf(`select`),
	"api_index_families":        casesOf(`select ` + platformlessFamilies + ` union all select '{}'::text[]`),
	"api_charging_of": func(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
		var ids []string
		if err := c.QueryRow(ctx, `select array_agg(source_feed || ':' || site_id order by 1) from (select source_feed, site_id from public.charging_sites
  where deleted_at is null order by 1, 2 limit 30) s`).Scan(&ids); err != nil {
			t.Fatal(err)
		}
		fams, ccs, now := platformlessFamilyList(t, ctx, c), "ccs2", time.Now()
		public := []string{"public"}
		var out [][]any
		for _, v := range []struct {
			fams      []string
			minKw     float64
			connector *string
			maxKw     float64
			terms     []string
			ids       []string
			slugs     bool
		}{{fams, 0, nil, 0, nil, ids, true}, {fams, 50, &ccs, 0, nil, ids, false}, {fams, 0, nil, 50, []string{"open247"}, ids, false}, {[]string{}, 0, nil, 0, nil, ids, true}, {fams, 0, nil, 0, nil, []string{"no:site"}, true}} {
			out = append(out, []any{52.52, 13.405, v.fams, 0.0, public, v.minKw, len(v.ids) + 1, now, v.connector, v.maxKw, nil, false, v.terms, v.ids, v.slugs, nil})
		}
		return out
	},
	"api_fuel_of": casesOf(`select 13.405::float8, 52.52::float8, i.i, f.f, 50 from (select ` + platformlessFamilies + ` f union all select '{}'::text[]) f,
  (select array_agg(id order by id) i from (select id from public.fuel_stations where deleted_at is null order by id limit 30) s union all select '{none}'::text[]) i`),
	"api_charging_site_towns": casesOf(`select v.lon, v.lat, f.f, 20000.0::float8, 5 from (select ` + platformlessFamilies + ` f union all select '{}'::text[]) f,
  (select st_x(g.geom::geometry) + 0.01 lon, st_y(g.geom::geometry) lat from public.gazetteer_places g
    where g.source_id = 'bkg_gvisys' and g.kind = 'city' and g.geom is not null order by g.admin_code limit 2) v`),
	// locateSpot: positions 10 m off the first stored objects of each kind
	// (a fuel station, a register station, a charging site of the newest
	// page list, a motorway rest area) and one in the sea, under the
	// families and none, at the default reaches (spot.fuel_cap_m 75,
	// spot.station_hub_cap_m 300, spot.charging_cap_m 50, spot.rest_cap_m
	// 300) and per_kind 3 and 1.
	"api_spot_candidates": casesOf(`select v.lon, v.lat, f.f, 75.0::float8, 300.0::float8, 50.0::float8, 300.0::float8, k.k
  from (select ` + platformlessFamilies + ` f union all select '{}'::text[]) f, (values (3), (1)) k(k),
  ((select st_x(s.geom::geometry) + 0.0001 lon, st_y(s.geom::geometry) lat from public.fuel_stations s
     where s.deleted_at is null and s.geom is not null order by s.id limit 2)
   union all
   (select st_x(s.geom::geometry) + 0.0001, st_y(s.geom::geometry) from public.db_stations s
     where s.closed_at is null and s.geom is not null order by s.station_no limit 2)
   union all
   (select st_x(s.geom::geometry) + 0.0001, st_y(s.geom::geometry) from public.charging_sites s
     join public.energy_page_keys k on k.kind = 'charging' and k.source_feed = s.source_feed and k.item_id = s.site_id
     join public.energy_page_key_heads h on h.kind = k.kind and h.generation = k.generation
     where s.deleted_at is null and s.geom is not null order by s.source_feed, s.site_id limit 2)
   union all
   (select st_x(m.geom::geometry) + 0.0001, st_y(m.geom::geometry) from public.tmc_locations m
     where m.cid = 58 and m.tabcd = 1 and m.geom is not null and m.road_number ~ '^A[1-9][0-9]{0,2}$' order by m.lcd limit 2)
   union all select 3.0, 46.0) v`),
	"api_charging_site_exit": casesOf(`select v.lon, v.lat, f.f, 3000.0::float8 from (select ` + platformlessFamilies + ` f union all select '{}'::text[]) f,
  ((select st_x(t.geom::geometry) + 0.005 lon, st_y(t.geom::geometry) lat from public.tmc_locations t
     where t.cid = 58 and t.tabcd = 1 and t.tcd = 1 and t.name is not null and t.geom is not null order by t.lcd limit 2)
   union all select 3.0, 46.0) v`),
	"api_map_towns": casesOf(`select f.f, v.p, v.l from (select ` + platformlessFamilies + ` f union all select '{}'::text[]) f,
  (values (0, 12000), (100000, 400), (0, 1)) v(p, l)`),
	"api_map_towns_in": casesOf(`select f.f, v.p, v.l, v.w, v.s, v.e, v.n from (select ` + platformlessFamilies + ` f union all select '{}'::text[]) f,
  (values (0, 400, 6.5::float8, 50.5::float8, 7.5::float8, 51.2::float8), (0, 400, 5.8::float8, 47.2::float8, 15.1::float8, 55.1::float8),
          (100000, 40, 13.0::float8, 52.3::float8, 13.8::float8, 52.7::float8)) v(p, l, w, s, e, n)`),
	"api_catalogue_stations": casesOf(`select f.f, v.l, v.o from (select ` + platformlessFamilies + ` f union all select '{}'::text[]) f,
  (values (50, 0), (1, 1), (5, 1000000)) v(l, o)`),
	"api_charging_slug_owner": casesOf(`(select c.slug, ''::text from public.energy_page_slugs c where c.kind = 'charging' order by c.slug limit 3)
union all (select 'none', vf_page_key('charging:' || s.source_feed || ':' || s.site_id) from public.charging_sites s
            where s.deleted_at is null and s.closed_at is null order by s.source_feed, s.site_id limit 2)
union all select 'none', ''`),
	// Three Gemeinden of the fixture, one with a stored slug among them, and a key of none.
	"api_gemeinde_by_ags": func(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
		fams := platformlessFamilyList(t, ctx, c)
		rows, _ := c.Query(ctx, `(select s.ags from public.place_slugs s order by s.ags limit 1)
union all (select g.admin_code from public.gazetteer_places g where g.kind = 'city' and g.admin_code ~ '^[0-9]{8}$' order by g.admin_code limit 2)
union all select '99999999'`)
		keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		out := make([][]any, len(keys))
		for i, k := range keys {
			out[i] = []any{k, fams}
		}
		return out
	},
	// The planted former address, a present one and none; the station's family
	// and none.
	"api_fuel_slug_former": casesOf(`select s.s, f.f from (values ('vff-old'), ('vff-now'), ('none')) s(s)
  cross join (values ('{vff_feed}'::text[]), ('{}'::text[])) f(f)`),
	// The withdrawn station, an open one and none; its family and none.
	"api_fuel_withdrawn": casesOf(`select s.s, f.f from (values ('vff-2'), ('vff-1'), ('none')) s(s)
  cross join (values ('{vff_feed}'::text[]), ('{}'::text[])) f(f)`),
	"api_fuel_slug_owner": casesOf(`(select c.slug, ''::text from public.energy_page_slugs c where c.kind = 'fuel' order by c.slug limit 3)
union all (select 'none', vf_page_key('fuel:' || s.id) from public.fuel_stations s where s.deleted_at is null order by s.id limit 2)
union all select 'none', ''`),
	// The planted closed station, an open one and none; every family and none.
	// The planted Gemeinde the gazetteer lists no more, and none.
	"api_former_place": casesOf(`select 'vfg-altstadt' union all select 'none'`),
	// The planted works' family, and none.
	"api_city_work_roads": casesOf(`select f.f, 15000::float8 from (values ('{vfw_works}'::text[]), ('{}'::text[])) f(f)`),
	// The planted works' family beside the messages', and none.
	"api_road_works": casesOf(`select f.f, now(), 3::float8, 15000::float8, '{traffic_bw}'::text[] from (values ('{vfx_works}'::text[]), ('{}'::text[])) f(f)`),
	// A road the list holds or not, in a Land or in none; every family.
	"api_road_held": casesOf(`select v.k, array[v.k], v.l, ` + platformlessFamilies + `, 15000::float8
  from (values ('B51', ''), ('B9999', ''), ('L249', '05')) v(k, l)`),
	"api_closed_station": casesOf(`select n.n, f.f from (select '0000031' n union all select 'none'
  union all (select s.station_no from public.db_stations s where s.closed_at is null order by s.station_no limit 1)) n
  cross join (values (` + platformlessFamilies + `), ('{}'::text[])) f(f)`),
	// The planted former addresses, of a closed site and of an open one, and
	// one nobody had; the planted sites' family and none.
	"api_charging_slug_former": casesOf(`select s.s, f.f, now() from (values ('vf-was-closed'), ('vf-was-open'), ('none')) s(s)
  cross join (values ('{vf_retired}'::text[]), ('{}'::text[])) f(f)`),
	"api_station_of_slug": casesOf(`(select g.slug from public.station_slugs g order by g.slug limit 3)
union all select 'none'`),
	// An exit's summary row: a road with a row, one without.
	"api_parking_corridor":       parkingCorridorCases,
	"api_parking_corridor_sites": parkingCorridorSitesCases,
	"api_motorway_exit_summary":  casesOf(`select 'A1' union all select 'A999'`),
	// The held lists: of a row that holds them, and of none.
	"api_motorway_exit_held_listing":  casesOf(`select 'A1' union all select 'A999'`),
	"api_motorway_exit_held_warnings": casesOf(`select 'A1' union all select 'A999'`),
	// The newest sweep of any road: at the fixture's newest, and before any.
	"api_autobahn_newest_tick": casesOf(`select coalesce(max(observed_at), now()) from public.autobahn_events union all select timestamptz '2000-01-01'`),
	// every road with a planted message at its newest sweep, and no road
	"api_motorway_counts_now": casesOf(`select array_agg(x.road order by x.road), array_agg(x.t order by x.road), max(x.t)
  from (select road, max(observed_at) t from public.autobahn_events group by road) x
union all select '{}'::text[], '{}'::timestamptz[], now()`),
	"api_motorway_frame_ticks": casesOf(`select array_agg(distinct road order by road), max(observed_at) from public.autobahn_events
union all select array_agg(distinct road order by road), timestamptz '2000-01-01' from public.autobahn_events
union all select '{}'::text[], now()`),
	"api_motorways_counted": casesOf(`select ` + platformlessFamilies + ` union all select '{}'::text[]`),
	"api_motorway_summary": casesOf(`select ` + platformlessFamilies + `, now(), 1800 union all select ` + platformlessFamilies + `, now(), 1000000000
union all select '{}'::text[], now(), 1000000000`),
	"api_now_jams_autobahn": func(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
		lons, lats, _ := platformlessJamPoints()
		fams := platformlessFamilyList(t, ctx, c)
		out := [][]any{}
		for _, at := range []time.Time{time.Now(), time.Now().Add(-24 * time.Hour)} {
			out = append(out, []any{lons, lats, float64(now.JamRadiusM), now.JamRows, fams, at, now.JamSweepS})
		}
		return append(out, []any{lons, lats, float64(now.JamRadiusM), now.JamRows, []string{}, time.Now(), now.JamSweepS})
	},
	"api_now_jams_police": func(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
		lons, lats, ags := platformlessJamPoints()
		fams := platformlessFamilyList(t, ctx, c)
		out := [][]any{}
		for _, at := range []time.Time{time.Now(), time.Now().Add(-24 * time.Hour)} {
			out = append(out, []any{lons, lats, fams, at, float64(now.JamRadiusM), now.JamRows,
				float64(now.JamCheckedIntervals), float64(now.JamSilenceS), ags, fams})
		}
		return out
	},
	"api_now_junctions": casesOf(`select array['A97', 'A100', 'A0'], ` + platformlessFamilies + `
union all select '{}'::text[], ` + platformlessFamilies + ` union all select array['A97'], '{}'::text[]`),
	"api_now_punctuality": casesOf(`select a.a, f.f from (values ('de'), ('none')) a(a),
  (select ` + platformlessFamilies + ` f union all select '{tripupdates}'::text[] union all select '{}'::text[]) f`),
	"api_now_report_places": func(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
		lons, lats, _ := platformlessJamPoints()
		roads := make([]string, len(lons))
		for i := range roads {
			roads[i] = []string{"A1", "A3", "A7", "A9", "A99"}[i%5]
		}
		return [][]any{{lons, lats, roads, float64(now.JunctionNearM)},
			{[]float64{9.001, 9.101, 9.5}, []float64{47.6, 47.6, 47.6}, []string{"A97", "A97", "A96"}, float64(now.JunctionNearM)},
			{[]float64{}, []float64{}, []string{}, float64(now.JunctionNearM)}}
	},
	"api_now_reports": casesOf(`select v.t, f.f, ` + "1800, 5000, 3.0::float8, " + twinSources + ` from (values (now()), (now() - interval '1 day')) v(t),
  (select ` + platformlessFamilies + ` f union all select '{}'::text[]) f`),
	// the seeded road's line (its location-code points, as the register
	// draws it) at the messages' time and a day before, of every family and
	// none, and a road with no line
	"api_motorway_messages": casesOf(`select v.t, f.f, null::text, 1800, 401, 3.0::float8, l.lons, l.lats, 2000.0::float8, true, ` + twinSources + `
  from (values (now()), (now() - interval '1 day')) v(t), (select ` + platformlessFamilies + ` f union all select '{}'::text[]) f,
       (select array_agg(st_x(geom::geometry) order by lcd) lons, array_agg(st_y(geom::geometry) order by lcd) lats
          from public.tmc_locations where cid = 58 and tabcd = 1 and road_number = 'A101' and geom is not null) l
  union all select now(), ` + platformlessFamilies + `, null::text, 1800, 401, 3.0::float8, '{}'::float8[], '{}'::float8[], 2000.0::float8, false, ` + twinSources),
	// the seeded messages' point, and two points, one far off
	"api_motorway_relay_munis": casesOf(`select p.lons, p.lats, 30000.0::float8
  from (values (array[12.273215]::float8[], array[50.840925]::float8[]), (array[12.273215, -19.0]::float8[], array[50.840925, 75.0]::float8[])) p(lons, lats)`),
	// the seeded road's line under the motorway rules at the context rows'
	// time and a day before, of both families and none, and a road with no line
	"api_motorway_context": casesOf(`select l.lons, l.lats, v.t, 'A101', f.f
  from (values (now()), (now() - interval '1 day')) v(t),
       (values (array['bb_grenzuebergaenge', 'hh_bedarfsumleitungen']), ('{}'::text[])) f(f),
       (select array_agg(st_x(geom::geometry) order by lcd) lons, array_agg(st_y(geom::geometry) order by lcd) lats
          from public.tmc_locations where cid = 58 and tabcd = 1 and road_number = 'A101' and geom is not null) l
  union all select '{}'::float8[], '{}'::float8[], now(), 'A99', array['bb_grenzuebergaenge', 'hh_bedarfsumleitungen']`),
	// the seeded motorway's standing detours now and three hours on (its
	// register unchecked by then), of the register's family and none, and
	// a motorway the register does not list
	"api_motorway_standing_detours": casesOf(`select r.r, v.t, f.f
  from (values ('A101'), ('A99')) r(r), (values (now()), (now() + interval '3 hours')) v(t),
       (values (array['bw_bedarfsumleitungen']), ('{}'::text[])) f(f)`),
	// the seeded road's line, of both networks' families and none, and a
	// road with no line; each network its own statement
	"api_motorway_lorry_sevas": casesOf(`select l.lons, l.lats, f.f
  from (values (array['lorry_sevas_nrw', 'lorry_ivm_vorrangnetz']), ('{}'::text[])) f(f),
       (select array_agg(st_x(geom::geometry) order by lcd) lons, array_agg(st_y(geom::geometry) order by lcd) lats
          from public.tmc_locations where cid = 58 and tabcd = 1 and road_number = 'A101' and geom is not null) l
  union all select '{}'::float8[], '{}'::float8[], array['lorry_sevas_nrw', 'lorry_ivm_vorrangnetz']`),
	"api_motorway_lorry_ivm": casesOf(`select l.lons, l.lats, f.f
  from (values (array['lorry_sevas_nrw', 'lorry_ivm_vorrangnetz']), ('{}'::text[])) f(f),
       (select array_agg(st_x(geom::geometry) order by lcd) lons, array_agg(st_y(geom::geometry) order by lcd) lats
          from public.tmc_locations where cid = 58 and tabcd = 1 and road_number = 'A101' and geom is not null) l
  union all select '{}'::float8[], '{}'::float8[], array['lorry_sevas_nrw', 'lorry_ivm_vorrangnetz']`),
	"api_feed_checks": casesOf(`select f.f from (values (array['traffic_sh', 'nms_events', 'traffic_bw']), ('{}'::text[])) f(f)`),
	"api_now_stations": casesOf(`select f.f, v.t from (values (now()), (now() - interval '1 day')) v(t),
  (select ` + platformlessFamilies + ` f union all select '{}'::text[]) f`),
	"api_state_motorways": casesOf(`select f.f, v.t, l.l from (values ('{autobahn}'::text[]), ('{}'::text[])) f(f),
  (values (now()), (now() - interval '1 day')) v(t), (values ('de'), ('09'), ('11')) l(l)`),
	// every family and none, now and a day ago, the motorway report
	// families and none
	"api_national_roads": casesOf(`select f.f, v.t, m.m from (select ` + platformlessFamilies + ` f union all select '{}'::text[]) f,
  (values (now()), (now() - interval '1 day')) v(t), (values ('{autobahn,roadworks_bast,ald_14d,nms_events,bab_messages}'::text[]), ('{}'::text[])) m(m)`),
	// every family and none, now
	"api_national_parking": casesOf(`select f.f, now() from (select ` + platformlessFamilies + ` f union all select '{}'::text[]) f`),
	"api_code_points":      func(*testing.T, context.Context, *pgx.Conn) [][]any { return [][]any{{}} },
	"api_road_points":      func(*testing.T, context.Context, *pgx.Conn) [][]any { return [][]any{{}} },
	// the connection's own statements, none drifted on a fresh one
	"api_plan_drifted": func(*testing.T, context.Context, *pgx.Conn) [][]any { return [][]any{{}} },
	// a road with junctions at the register's reach and floor, one with a
	// floor of none, and a road the list does not hold
	"api_road_junction_towns": casesOf(`select 'A101', 10000::float8, 10000 union all select 'A101', 10000::float8, 0 union all select 'A999', 10000::float8, 10000`),
	// around a town (by its slug's id and as a stop), floors, reaches and
	// limits, and nowhere
	// a frame holding the seed's streets, the same under a cap of one byte,
	// and a frame of none
	"api_map_streets_place":  casesOf(`select 380000::float8, 5902000::float8, 392000::float8, 5910000::float8, 30::float8, -280::float8, -6110::float8, 120000::int4 union all select 380000::float8, 5902000::float8, 392000::float8, 5910000::float8, 30::float8, -280::float8, -6110::float8, 1::int4 union all select 780000::float8, 5610000::float8, 785000::float8, 5615000::float8, 12.5::float8, -280::float8, -6110::float8, 120000::int4`),
	"api_map_streets_radius": casesOf(`select 370000::float8, 5880000::float8, 420000::float8, 5920000::float8, 125::float8, -280::float8, -6110::float8, 120000::int4 union all select 370000::float8, 5880000::float8, 420000::float8, 5920000::float8, 125::float8, -280::float8, -6110::float8, 1::int4 union all select 780000::float8, 5560000::float8, 830000::float8, 5610000::float8, 125::float8, -280::float8, -6110::float8, 120000::int4`),
	// a stretch's frame, Germany's, and Germany's under a cap of one byte
	"api_map_streets_trunk": casesOf(`select 280000::float8, 5910000::float8, 480000::float8, 6010000::float8, 500::float8, -280::float8, -6110::float8, 120000::int4 union all select 280000::float8, 5240000::float8, 920000::float8, 6110000::float8, 2175::float8, -280::float8, -6110::float8, 120000::int4 union all select 280000::float8, 5240000::float8, 920000::float8, 6110000::float8, 2175::float8, -280::float8, -6110::float8, 1::int4`),
	// a road with towns at its exits, one whose towns' nearest exit is
	// unnamed, a road the list does not hold, reaches of none, and a limit
	// of one
	"api_motorway_places": casesOf(`select r.r, 100000::int4, 20000::int4, b.b, 8000::float8, 3000::float8, l.l
  from (values ('A98'), ('A99'), ('A999')) r(r), (values (15000::float8), (0::float8)) b(b), (values (400::int4), (1::int4)) l(l)`),
	// inside the planted boundary piece, beside it, and with no Gemeinde
	// within reach
	// a keyed Gemeinde, a closed one and a key no Gemeinde holds
	"api_gemeinde_centroid":      casesOf(`select '09990001'::text union all select '09990002'::text union all select '09990003'::text`),
	"api_point_in_germany":       casesOf(`select 30::float8, 40::float8 union all select 30::float8, 40.3::float8 union all select 13.4::float8, 52.5::float8`),
	"api_point_nearest_gemeinde": casesOf(`select 30::float8, 40::float8, 50000::float8 union all select 30::float8, 41::float8, 50000::float8 union all select 30::float8, 40::float8, 0::float8`),
	"api_place_neighbours": casesOf(`select x.lon, 47.5::float8, i.i, p.p, r.r, l.l from (values (8.0::float8), (0::float8)) x(lon),
  (values ((select g.id::text from gazetteer_places g where g.admin_code = '08998001' limit 1)), ('1:de:08:1'), ('')) i(i),
  (values (20000), (0)) p(p), (values (60000::float8), (5000::float8)) r(r), (values (7), (1)) l(l)`),
	// the towns' motorways: towns of each class, none, a key of none
	"api_places_motorways": casesOf(`select a.a, 100000, 20000, 15000::float8, 8000::float8, 3000::float8 from (values ('{08998002,08998003}'::text[]), ('{08998004}'::text[]), ('{}'::text[]), ('{99999999}'::text[])) a(a)`),
	// two chargers among the bays and one far, one far alone; now and later;
	// the bays' family and none (chargingBaysCases)
	// a point of measured streets and one of none, all and one listed, now
	// and past the state's age
	"api_city_states_near": casesOf(`select 4.5::float8, y.y, r.r, l.l, f.f, now() + a.a, 1800::float8, 600::float8 from (values (54.5::float8), (10::float8)) y(y), (values (2000::float8), (60::float8)) r(r), (values (5::bigint), (1::bigint)) l(l),
  (values ('{berlin_verkehrsdetektion,bonn_verkehrslage,hh_verkehrslage,hh_verkehrszaehlstellen,hh_verkehrszaehlung}'::text[]), ('{}'::text[])) f(f), (values (interval '0'), (interval '1 hour')) a(a)`),
	"api_city_counts_near": casesOf(`select 4.5::float8, y.y, 1000::float8, l.l, f.f, now() + a.a, 2700::float8, 600::float8, k.k, 7 from (values (54.5::float8), (10::float8)) y(y), (values (5::bigint), (1::bigint)) l(l),
  (values ('{berlin_verkehrsdetektion,bonn_verkehrslage,hh_verkehrslage,hh_verkehrszaehlstellen,hh_verkehrszaehlung}'::text[]), ('{}'::text[])) f(f), (values (interval '0'), (interval '3 hours')) a(a), (values ('workday'), ('saturday')) k(k)`),
	"api_city_counts_past": cityPastCases,
	"api_covered_city":     func(*testing.T, context.Context, *pgx.Conn) [][]any { return [][]any{{}} },
	"api_covered_coach":    func(*testing.T, context.Context, *pgx.Conn) [][]any { return [][]any{{}} },
	// the evening of the seed, from the stops and from none, the window short
	// and long, the predictions current and not
	"api_coach_departures": casesOf(`select 4.6::float8, y.y, 5000::float8, n.n, n.n + w.w, 20::bigint, f.f, 10800::float8, 300::float8 from (values (54.6::float8), (10::float8)) y(y), (values ('2026-11-10T23:30:00Z'::timestamptz), ('2026-11-10T23:40:00Z')) n(n),
  (values (interval '6 hours'), (interval '1 hour')) w(w), (values ('{flix-agencies,flix-routes,flix-service-dates,flix-stop-times,flix-stops,flix-trip-updates,flix-trips}'::text[]), ('{}'::text[])) f(f)`),
	"api_traffic_cameras_near": casesOf(`select 4.7::float8, y.y, 5000::float8, l.l, f.f, now() from (values (54.7::float8), (10::float8)) y(y), (values (5::bigint), (1::bigint)) l(l), (values ('{hh_verkehrskameras}'::text[]), ('{}'::text[])) f(f)`),
	"api_parking_forecast":     forecastCases,
	"api_road_context_near":    roadContextCases,
	"api_charging_bays":        chargingBaysCases,
	// sources of bodies, of none and unknown, one alone, none
	"api_charging_last_bodies": casesOf(`select '{ended_alpha,ended_beta,never_read}'::text[] union all select '{ended_alpha}' union all select '{}'`),
	// the slugs of stations of a slug and of none, no station, an unknown id
	"api_fuel_slugs": casesOf(`select array(select f.id from fuel_stations f order by f.id limit 5) union all select '{}'::text[] union all select '{no-such-station}'::text[]`),
	// a Land of towns, a Land of none, and no Land
	"api_land_extent": casesOf(`select '16' union all select '99' union all select ''`),
	// the seed's day (landJamSeed), today, and an empty window
	"api_land_jam_hours": casesOf(`select v.t0, v.t1 from (values ('2026-03-28T23:00:00Z'::timestamptz, '2026-03-29T01:30:00Z'::timestamptz), (date_trunc('day', now()), now()), (now(), now() - interval '1 hour')) v(t0, t1)`),
	// the seed's two placed jams, one of no subtitle, one near no Gemeinde, and none; a radius and none
	"api_land_jam_places": casesOf(`select q.r, q.ti, q.s, q.h, m.m from (values ('{A9,A9,A71}'::text[], '{"A9 | Stau Nord","A9 | Stau Süd","A71 | weit"}'::text[], '{Nord,"",""}'::text[], '{2026-03-29T01:00:00Z,2026-03-29T01:00:00Z,2026-03-29T01:00:00Z}'::timestamptz[]), ('{}'::text[], '{}'::text[], '{}'::text[], '{}'::timestamptz[])) q(r, ti, s, h), (values (20000::float8), (0::float8)) m(m)`),
	// a Land's ten largest with its capitals, one, a Land of no town, none
	"api_land_towns": casesOf(`select '16', 10, '{16051000,16999011}'::text[] union all select '16', 1, '{}' union all select '99', 10, '{}' union all select '16', 0, '{}'`),
	// the Land's towns at the seed's time and now, the operator and none,
	// another Land, no town, and a reach of none
	"api_land_town_situations": casesOf(`select f.f, v.t, l.l, a.a, m.m from (values ('2102-01-01T00:10:00Z'::timestamptz), (now())) v(t),
  (values ('{autobahn}'::text[]), ('{}'::text[])) f(f), (values ('16'), ('15')) l(l),
  (values ('{16999001,16999002}'::text[]), ('{}'::text[])) a(a), (values (20000::float8), (0::float8)) m(m)`),
	// every road of the list, one road, a road the list does not hold, and none
	"api_motorway_exits_every":      casesOf(`select '{A101,A102,A103,A104,A105}'::text[] union all select '{A101}' union all select '{A999}' union all select '{}'`),
	"api_motorway_exits_every_warm": casesOf(`select '{A101,A102,A103,A104,A105}'::text[] union all select '{A101}' union all select '{A999}' union all select '{}'`),
	// a road with interchanges (named, unnamed), one meeting no motorway,
	// a road the list does not hold, and a reach of none
	// an interchange of three points, a triangle with an unnamed point, one
	// meeting none, a point the list does not hold, and a reach of none
	"api_motorway_interchange": casesOf(`select 'A97', 970002, 3000::float8, 200::float8 union all select 'A97', 970003, 3000::float8, 200::float8
union all select 'A97', 970004, 3000::float8, 200::float8 union all select 'A999', 1, 3000::float8, 200::float8 union all select 'A97', 970002, 0::float8, 0::float8`),
	// the related spurs' junctions there, one of them only, a code the
	// list does not hold, and none
	"api_junction_lands": casesOf(`select '{840001,850001}'::int[] union all select '{850001}' union all select '{1}' union all select '{}'::int[]`),
	"api_motorway_crossings": casesOf(`select 'A97', 3000::float8, 200::float8 union all select 'A96', 3000::float8, 200::float8
union all select 'A94', 3000::float8, 200::float8 union all select 'A999', 3000::float8, 200::float8 union all select 'A97', 0::float8, 0::float8`),
	// every road of the seed, one road, one meeting none, a road the list
	// does not hold, none, and a reach of none
	"api_motorway_meets": casesOf(`select '{A91,A92,A93,A94,A95,A96,A97}'::text[], 3000::float8, 200::float8 union all select '{A97}', 3000::float8, 200::float8
union all select '{A94}', 3000::float8, 200::float8 union all select '{A999}', 3000::float8, 200::float8 union all select '{}', 3000::float8, 200::float8
union all select '{A97}', 0::float8, 0::float8`),
	// the A96's and the A97's points of Kreuz Neun at the seed's time and
	// now, every family and none, no point, and a reach of none
	"api_crossing_lamp_messages": casesOf(`select f.f, v.t, q.r, q.c, m.m from (values ('2102-01-01T00:10:00Z'::timestamptz), (now())) v(t),
  (select (` + platformlessFamilies + ` || '{autobahn}') f union all select '{}'::text[]) f,
  (values ('{A96,A97}'::text[], '{960001,970002}'::text[]), ('{}'::text[], '{}'::text[])) q(r, c), (values (15000::float8), (0::float8)) m(m)`),
	"api_crossing_lamp_warnings": casesOf(`select f.f, v.t, q.r, q.c, m.m from (values ('2102-01-01T00:10:00Z'::timestamptz), (now())) v(t),
  (select ` + platformlessFamilies + ` f union all select '{}'::text[]) f,
  (values ('{A96,A97}'::text[], '{960001,970002}'::text[]), ('{}'::text[], '{}'::text[])) q(r, c), (values (15000::float8), (0::float8)) m(m)`),
	// a day of a road's hourly ledger, a road with none, and an empty window
	"api_motorway_timeline": casesOf(`select 'A98', now() - interval '1 day', now() union all select 'A97', now() - interval '1 day', now()
union all select 'A98', now(), now() - interval '1 day'`),
	// the road a planted warning holds a junction of, at its time and now;
	// another road; one of no family
	"api_motorway_warnings": casesOf(`select ` + platformlessFamilies + `, x.at, x.road, x.at + interval '12 hours', 20
  from (values ('2026-03-29 12:00Z'::timestamptz, 'A101'), (now(), 'A101'), ('2026-03-29 12:00Z'::timestamptz, 'A102')) x(at, road)
union all select '{}'::text[], '2026-03-29 12:00Z'::timestamptz, 'A101', '2026-03-30 00:00Z'::timestamptz, 20`),
	// the planted line at 500 m and 1 km, every family and none, a line far
	// off, now and the seed's day
	"api_charging_corridor": casesOf(`select l.lons, l.lats, m.m, 250::bigint, f.f, null::numeric, null::text[], '{charge_zeta,charge_alpha_stale}'::text[], 3600, v.t,
  v.t - interval '48 hours', '{charge_alpha,charge_beta}'::text[], '{1,90}'::int[], '{}'::text[], '{}'::text[], '{charge_beta}'::text[], 50::float8
  from (values ('{-30,-30,-30}'::float8[], '{70.000899,70.009,70.035973}'::float8[]), ('{-19.0}'::float8[], '{75.0}'::float8[])) l(lons, lats),
       (values (500::float8), (1000::float8)) m(m),
       (values ('{charge_alpha,charge_beta}'::text[]), ('{}'::text[])) f(f),
       (values (now())) v(t)`),
	// the planted junctions, of the family and none, and a junction far off
	// the planted road and one no reading names, every family and none,
	// now and the seed's day, the page's bound and one
	"api_road_page": casesOf(`select r.r, f.f, v.t, 7, l.l, 3.0::float8, 15000::float8
  from (values ('B9901'), ('B1')) r(r),
       (values ('{roadworks_bayern,traffic_bw}'::text[]), ('{}'::text[])) f(f),
       (values (now()), ('2026-03-29 12:00Z'::timestamptz)) v(t),
       (values (40), (1)) l(l)`),
	// the planted A94 anchors, every family and none, an anchor far off,
	// now and the seed's day, the held window and a narrower one, two
	// stations an anchor and one
	"api_motorway_fuel": casesOf(`select a.lons, a.lats, a.radius, a.service, a.ord, a.lcds, v.t, h.h, f.f, p.p
  from (values ('{-31,-31,-31}'::float8[], '{70,70.02,70.04}'::float8[], '{1500,400,1500}'::float8[], '{f,t,f}'::boolean[], '{1,2,3}'::int[], '{940001,940002,940003}'::int[]),
               ('{-19.0}'::float8[], '{75.0}'::float8[], '{1500}'::float8[], '{f}'::boolean[], '{1}'::int[], '{1}'::int[])) a(lons, lats, radius, service, ord, lcds),
       (values (now()), ('2026-03-29 12:00Z'::timestamptz)) v(t),
       (values (259200), (1800)) h(h),
       (values (` + platformlessFamilies + `), ('{}'::text[])) f(f),
       (values (2), (1)) p(p)`),
	"api_parking_osm_near": casesOf(`select p.x, p.y, p.r, n.n, 80, f.f
  from (values (10.0::float8, 48.0::float8, 1000::float8), (-19.0, 75.0, 5000)) p(x, y, r), (values (null::text), ('nord')) n(n),
       (values ('{osm}'::text[]), ('{}'::text[])) f(f)`),
	"api_motorway_car_parks": casesOf(`select j.lons, j.lats, j.lcds, 1000::float8, 3, f.f
  from (values ('{10.0,10.1}'::float8[], '{48.0,48.0}'::float8[], '{950010,950011}'::int[]), ('{-19.0}'::float8[], '{75.0}'::float8[], '{1}'::int[])) j(lons, lats, lcds),
       (values ('{osm}'::text[]), ('{}'::text[])) f(f)`),
	// the planted line's corridor on the seed's day and today, every family
	// and none, and a segment far off
	"api_speed_official_along": casesOf(`select s.a, s.b, s.c, s.d, 500::float8, x.day, x.f, 200
  from (values ('{9.0}'::float8[], '{47.5}'::float8[], '{9.1}'::float8[], '{47.5}'::float8[]), ('{-19.0}'::float8[], '{75.0}'::float8[], '{-19.0}'::float8[], '{75.0}'::float8[])) s(a, b, c, d),
       (values ('2026-03-30'::date, array['speed_alpha', 'osm_speed_cameras']), (current_date, '{}'::text[])) x(day, f)`),
	// the official read's cases with a Gemeinde of unlocated rows, and at
	// the one point off every camera (Berlin's centre) and at the first
	// camera's point (the Gemeinde arm empty, the circle's full: a place
	// page's commonest read) one of none and a key no Gemeinde has: the key
	// decides only the Gemeinde arm, so it need not be crossed with every
	// point (1728 cases ran 3.2 s in CI against the 2 s bound, each well
	// under a millisecond on its index)
	"api_speed_official_place": casesOf(`select s.*, coalesce((select ags from public.speed_enforcement where geom is null and ags is not null limit 1), '05315000'), 0
  from (` + speedCases + `) s
union all
select s.*, a.a, 1 from (` + speedCases + `) s, (values ('09162000'), ('00000000')) a(a)
  where (s.lon, s.lat) in (values (13.405::float8, 52.52::float8),
    ((select st_x(geom::geometry) from public.speed_enforcement where geom is not null order by id limit 1),
     (select st_y(geom::geometry) from public.speed_enforcement where geom is not null order by id limit 1)))`),
	"api_speed_osm_along": casesOf(`select s.a, s.b, s.c, s.d, 500::float8, x.day, x.f, 200, x.cells
  from (values ('{9.0}'::float8[], '{47.5}'::float8[], '{9.1}'::float8[], '{47.5}'::float8[]), ('{-19.0}'::float8[], '{75.0}'::float8[], '{-19.0}'::float8[], '{75.0}'::float8[])) s(a, b, c, d),
       (values ('2026-03-30'::date, array['speed_alpha', 'osm_speed_cameras'], '{08999002}'::text[]), (current_date, '{}'::text[], '{}'::text[])) x(day, f, cells)`),
	// the forecast checked, unchecked, of no family, its run along the road
	// too old, and a road with no station
	"api_road_forecast_checked": casesOf(`select x.f, x.at, x.road, 1000::float8, 60, x.oldest, 'dwd_road_forecast'::text
  from (values (array['dwd_road_catalogue', 'dwd_road_forecast'], '2103-01-01 00:00Z'::timestamptz, 'A98', '2102-12-31 00:00Z'::timestamptz),
               (array['dwd_road_catalogue', 'dwd_road_forecast'], '2103-01-01 00:06Z'::timestamptz, 'A98', '2102-12-31 00:00Z'::timestamptz),
               (array['dwd_road_catalogue'], '2103-01-01 00:00Z'::timestamptz, 'A98', '2102-12-31 00:00Z'::timestamptz),
               (array['dwd_road_catalogue', 'dwd_road_forecast'], '2103-01-01 00:00Z'::timestamptz, 'A98', '2103-01-01 00:00Z'::timestamptz),
               (array['dwd_road_catalogue', 'dwd_road_forecast'], '2103-01-01 00:00Z'::timestamptz, 'A97', '2103-01-01 00:00Z'::timestamptz)) x(f, at, road, oldest)`),
	// the planted stations' road at their time, the forecast unchecked, of
	// no family, and another road
	"api_motorway_road_weather": casesOf(`select x.f, x.road, 1000::float8, 60, x.at - interval '1 hour', x.at + interval '24 hours', x.at, 'dwd_road_forecast'::text
  from (values (array['dwd_road_catalogue', 'dwd_road_forecast'], 'A98', '2103-01-01 00:00Z'::timestamptz),
               (array['dwd_road_catalogue', 'dwd_road_forecast'], 'A98', now()),
               ('{}'::text[], 'A98', '2103-01-01 00:00Z'::timestamptz),
               (array['dwd_road_catalogue', 'dwd_road_forecast'], 'A97', '2103-01-01 00:00Z'::timestamptz)) x(f, road, at)`),
}

// platformlessJamPoints are the jam cities' points and keys, as the jam
// reads pass them.
func platformlessJamPoints() (lons, lats []float64, ags []string) {
	for _, c := range now.JamCities {
		lons, lats, ags = append(lons, c.Lon), append(lats, c.Lat), append(ags, c.AGS)
	}
	return lons, lats, ags
}

// platformlessFamilyList is every family the register holds.
func platformlessFamilyList(t *testing.T, ctx context.Context, c *pgx.Conn) []string {
	t.Helper()
	var fams []string
	if err := c.QueryRow(ctx, `select `+platformlessFamilies).Scan(&fams); err != nil {
		t.Fatal(err)
	}
	return fams
}

// platformlessDatabase is, for a statement whose rows the shared fixture
// lacks, the reader URL of a private copy that plants them, as the
// statement's own test does.
var platformlessDatabase = map[string]func(t *testing.T) string{
	// Cached sentences, as TestTheTranslationReadAnswersTheCache plants.
	"api_translation_read": func(t *testing.T) string {
		_, pdb := private(t)
		ownerExec(t, pdb, `insert into public.translation_cache (key, lang, model, text)
		 select lpad(to_hex(g), 64, '0'), 'fr', 'opus-mt-de-fr@0123456789ab', 'Phrase ' || g from generate_series(1, 30) g`)
		return pdb.ReaderURL
	},
	// The board TestFuelSummaryReadsTheTilesFigures plants.
	"api_fuel_summary": func(t *testing.T) string {
		_, pdb := private(t)
		plantFuelBoard(t, context.Background(), pdb.OwnerURL)
		return pdb.ReaderURL
	},
	// The live calls TestTheRailDelaysAreThePlatformsCounts plants.
	"api_map_rail_delays": func(t *testing.T) string {
		_, pdb := private(t, mapDelaySeed...)
		return pdb.ReaderURL
	},
	// The slug TestTownSlugsReadEachKeysSlug plants.
	"api_town_slugs": func(t *testing.T) string {
		_, pdb := private(t)
		ownerExec(t, pdb, `insert into public.place_slugs (ags, slug, name, assigned_at) values ('99000021', 'vfr-fuel-town', 'x', now())`)
		return pdb.ReaderURL
	},
	// A station the register closed.
	// A Gemeinde the gazetteer lists no more.
	"api_former_place": func(t *testing.T) string {
		_, pdb := private(t, closedGemeinde...)
		return pdb.ReaderURL
	},
	"api_closed_station": func(t *testing.T) string {
		_, pdb := private(t, regStation("0000031", "db_stada", "de:99999:31", "vfc-plan", true)...)
		return pdb.ReaderURL
	},
	// Former addresses of a closed charging site and of an open one.
	"api_fuel_slug_former": func(t *testing.T) string {
		_, pdb := private(t, formerFuel...)
		return pdb.ReaderURL
	},
	"api_fuel_withdrawn": platformlessCopy(withdrawnFuel...),
	// The works of TestARoadIsHeldByACityRoadwork.
	"api_city_work_roads": platformlessCopy(numberedCityWorks...),
	"api_road_works":      platformlessCopy(roadWorkSeed...),
	"api_charging_slug_former": func(t *testing.T) string {
		_, pdb := private(t,
			`insert into public.charging_sites (source_feed, site_id, name, geom, closed_at) values
  ('vf_retired', 'closed', 'x', 'SRID=4326;POINT(10.01 53.5)', now()), ('vf_retired', 'open', 'x', 'SRID=4326;POINT(10.02 53.5)', null)`,
			`insert into public.energy_page_slug_history (kind, slug, source_feed, item_id, retired_at)
select 'charging', 'vf-was-' || v, 'vf_retired', v, now() from unnest(array['closed', 'open']) v`)
		return pdb.ReaderURL
	},
	// The statement statistics on a copy no other test reads, so the
	// counters do not move between the two plans' reads.
	"api_ops_statement_counters": platformlessCopy(),
	"api_ops_relation_sizes":     platformlessCopy(),
	// The doors of TestAnAddressFoldsOneDoorAndNamesWhatIsMappedAtIt.
	"api_address_objects":      platformlessCopy(addressObjectsSeed...),
	"api_address_nearest_door": platformlessCopy(addressObjectsSeed...),
	"api_station_towns": platformlessCopy(`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, population, geom)
	  values ('city', 'Planten', 'planten', 'bkg_gvisys', 'platformless-t', '99999001', 9000, st_setsrid(st_makepoint(-41.1, 79.1), 4326)::geography), ('city', 'Planten (See)', 'planten see', 'bkg_gvisys', 'platformless-u', '99999002', 800, st_setsrid(st_makepoint(-41.1, 79.2), 4326)::geography)`,
		`insert into public.db_stations (station_no, name, content_hash, first_seen_at, last_seen_at, updated_at, ifopt, source_id, eva_no, category, municipality_code)
	  values ('99990001', 'Planten Hbf', 'test', now(), now(), now(), 'de:99999:71', 'db_stada', '9999001', 2, '99999001'), ('99990002', 'Planten (See)', 'test', now(), now(), now(), 'de:99999:72', 'db_stada', '9999002', 6, '99999002')`),
	"api_municipality_near_each": platformlessCopy(`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom)
	  values ('city', 'Planten', 'planten', 'bkg_gvisys', 'platformless-c', '99999001', st_setsrid(st_makepoint(-41.1, 79.1), 4326)::geography)`),
	"api_place_junction_of_names": platformlessCopy(`insert into public.osm_pois (osm_type, osm_id, name, name_norm, category, category_value, geom, source_id, extract_date, first_seen_at, last_seen_at)
	  values ('node', 990021, 'Kreuz Planten', 'kreuz planten', 'highway', 'motorway_junction', st_setsrid(st_makepoint(-41.1, 79.1), 4326)::geography, 'osm', current_date, now(), now())`),
	"api_place_stop_of_names": platformlessCopy(`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom)
	  values ('stop', 'Planten Markt', 'planten markt', 'delfi_zhv', 'platformless-s', '99999001', st_setsrid(st_makepoint(-41.1, 79.1), 4326)::geography)`),
	"api_train_kinds": platformlessCopy(storedBoardSeed...),
	// The postcodes of TestPostcodesAreReadFromTheAddressesThatCarryThem.
	"api_postcode_centre": platformlessCopy(postcodesSeed...),
	"api_postcode_town":   platformlessCopy(postcodesSeed...),
	// The districts of TestPlacesReadACityDistrictByItsGeonameID.
	"api_district_by_geoname": platformlessCopy(districtByIDSeed...),
	// A Land's area, as TestTheLandAndAbroadAreReadFromTheLandAreas plants it.
	// The rows of the site's pages' reads that the shared fixture lacks,
	// as each read's own test plants them.
	"api_catalogue_exits":         platformlessCopy(exitsSeed...),
	"api_catalogue_stop_stations": platformlessCopy(stopStationsSeed...),
	"api_now_jams_autobahn":       platformlessCopy(nowJamsSeed...),
	"api_now_jams_police":         platformlessCopy(nowJamsSeed...),
	"api_now_reports":             platformlessCopy(nowReportsSeed...),
	// The messages of TestMotorwayMessagesReadTheCorridor.
	"api_motorway_messages":         platformlessCopy(messagesSeed()...),
	"api_motorway_relay_munis":      platformlessCopy(messagesSeed()...),
	"api_motorway_context":          platformlessCopy(contextSeed()...),
	"api_motorway_standing_detours": platformlessCopy(contextSeed()...),
	"api_motorway_lorry_sevas":      platformlessCopy(lorrySeed()...),
	"api_motorway_lorry_ivm":        platformlessCopy(lorrySeed()...),
	"api_feed_checks":               platformlessCopy(messagesSeed()...),
	"api_now_junctions":             platformlessCopy(nowReportsSeed...),
	"api_now_report_places":         platformlessCopy(nowReportsSeed...),
	// Reports inside the half hour and a city with its place page, as
	// TestNowReadsThePunctualityOfEveryArea plants them.
	"api_now_punctuality": platformlessCopy(freshDelays,
		`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom)
	 values ('city', 'Testmünchen', 'testmuenchen', 'bkg_gvisys', 'n-09162000', '09162000', vf_test.point(null))`,
		`insert into place_slugs (ags, slug, name) values ('09162000', 'testmuenchen-now', 'Testmünchen') on conflict do nothing`),
	// The interchanges, situations and warnings
	// TestMotorwayCrossingsAreTheInterchangesOfTheRoad plants.
	// The EV bays of TestTheEVBaysBesideChargersAreTalliedAtTheNearest.
	"api_charging_bays": platformlessCopy(chargingBaysSeed...),
	// The rows of the city, coach, road context and forecast reads' tests.
	"api_city_states_near":     platformlessCopy(cityTrafficSeed...),
	"api_city_counts_near":     platformlessCopy(cityTrafficSeed...),
	"api_city_counts_past":     platformlessCopy(cityTrafficSeed...),
	"api_covered_city":         platformlessCopy(cityTrafficSeed...),
	"api_covered_coach":        platformlessCopy(coachSeed...),
	"api_coach_departures":     platformlessCopy(coachSeed...),
	"api_traffic_cameras_near": platformlessCopy(contextNearSeed...),
	"api_road_context_near":    platformlessCopy(contextNearSeed...),
	"api_parking_forecast":     platformlessCopy(forecastSeed...),
	// The runs of TestAnEndedSourceLastPublishedAtItsNewestBody.
	"api_charging_last_bodies": platformlessCopy(lastBodiesSeed...),
	// Page slugs of three filling stations, as TestFuelPricesAreTheNewestConfirmation plants one.
	"api_fuel_slugs": platformlessCopy(`insert into public.energy_page_slugs (kind, source_feed, item_id, slug, assigned_at)
	 select 'fuel', '', x.id, 'tanke-' || x.n, now() from (select f.id, row_number() over (order by f.id) n from public.fuel_stations f order by f.id limit 3) x
	 on conflict do nothing`),
	"api_motorway_crossings": platformlessCopy(crossingsSeed...),
	// The motorways TestARoadsRelatedMotorwaysAreLitAtTheirJunctionThere plants.
	"api_junction_lands":         platformlessCopy(relatedSeed...),
	"api_motorway_interchange":   platformlessCopy(crossingsSeed...),
	"api_motorway_meets":         platformlessCopy(crossingsSeed...),
	"api_crossing_lamp_messages": platformlessCopy(crossingsSeed...),
	"api_crossing_lamp_warnings": platformlessCopy(crossingsSeed...),
	// The towns and junctions TestTheTownsAroundAPlaceAreAlongTheirNearestJunctions plants.
	"api_place_neighbours": platformlessCopy(neighboursSeed...),
	"api_motorway_places":  platformlessCopy(motorwayPlacesSeed...),
	// The boundary piece and Gemeinden TestAPositionIsJudgedByTheBoundaryAndTheNearestGemeinde plants.
	"api_gemeinde_centroid":      platformlessCopy(positionSeed...),
	"api_point_in_germany":       platformlessCopy(positionSeed...),
	"api_point_nearest_gemeinde": platformlessCopy(positionSeed...),
	"api_map_streets_place":      platformlessCopy(mapStreetsSeed...),
	"api_map_streets_radius":     platformlessCopy(mapStreetsSeed...),
	"api_map_streets_trunk":      platformlessCopy(mapStreetsSeed...),
	"api_places_motorways":       platformlessCopy(neighboursSeed...),
	// The towns and situations TestALandListsItsLargestTownsWithTheOperatorsSituations plants.
	"api_land_towns":           platformlessCopy(landSeed...),
	"api_land_town_situations": platformlessCopy(landSeed...),
	// The towns TestSituationsArePlacedOnTheJunctionRegister plants.
	"api_road_junction_towns": platformlessCopy(junctionTownsSeed...),
	// The motorway situations TestALandCountsItsMotorwaysAndNamesEachSituationsLand plants.
	"api_state_motorways": platformlessCopy(motorwaySeed[:3]...),
	// The fixture's register stations carry no point: each takes its stop's.
	"api_stations_near_named": platformlessCopy(`update public.db_stations d set geom = s.geom::geography from public.stops s
  where s.id = d.ifopt and s.geom is not null`),
	// A summary of two roads, as TestMotorwaysCarryTheirEndsAndTheSummarysCounts plants it.
	// The motorways' messages TestMotorwaysAreCountedWithoutASummary plants.
	"api_motorway_counts_now":  platformlessCopy(unsummed...),
	"api_motorway_frame_ticks": platformlessCopy(unsummed...),
	"api_motorway_summary": platformlessCopy(`insert into public.motorway_summary (road, refreshed_at, read_at, tick, closures, jams, warnings, roadworks, worst, sources)
values ('A1', now(), now() - interval '1 minute', now() - interval '1 minute', 12, 1, 0, 79, '{"kind": "warning", "delay_s": 1080}', '{autobahn}'),
       ('A100', now(), now() - interval '1 minute', now() - interval '1 minute', 3, 0, 2, 5, '{"kind": "closure"}', '{autobahn}')`),
	"api_motorway_exit_summary": platformlessCopy(`insert into public.motorway_summary (road, refreshed_at, read_at, tick, closures, jams, warnings, roadworks, sources)
values ('A1', now(), now() - interval '1 minute', now() - interval '1 minute', 12, 1, 0, 79, '{autobahn}')`),
	"api_motorway_exit_held_listing":  platformlessCopy(heldSeed),
	"api_motorway_exit_held_warnings": platformlessCopy(heldSeed),
	// a road's hours, as TestTheTimelineReadsTodaysHoursOfTheRoad plants them
	// The A93 line and sites TestChargingCorridorReadsTheNearestSitesOfEachPoint plants.
	"api_charging_corridor": platformlessCopy(corridorSeed...),
	// The A95 junctions and car parks TestCarParksAlongReadsTheNearestAtEachJunction plants.
	// The A94 line and stations TestMotorwayFuelReadsAsThePlatformReads plants.
	"api_motorway_fuel":        platformlessCopy(motorwayFuelSeed...),
	"api_index_charging_pages": platformlessCopy(indexSeed()...),
	"api_roads_lasting":        platformlessCopy(lastingSeed()...),
	"api_road_facts_points":    platformlessCopy(lastingSeed()...),
	"api_road_facts_objects":   platformlessCopy(lastingSeed()...),
	"api_road_facts_kinds":     platformlessCopy(lastingSeed()...),
	"api_roads_messages":       platformlessCopy(lastingSeed()...),
	"api_road_facts_messages":  platformlessCopy(lastingSeed()...),
	"api_road_page":            platformlessCopy(roadPageSeed()...),
	"api_motorway_car_parks":   platformlessCopy(carParksSeed...),
	"api_parking_osm_near":     platformlessCopy(carParksSeed...),
	// The places TestAShortTextFindsWhatEveryTextDoes plants.
	"api_place_poi_near_one":     platformlessCopy(shortSeed...),
	"api_place_poi_near_two":     platformlessCopy(shortSeed...),
	"api_place_poi_anywhere_one": platformlessCopy(shortSeed...),
	"api_place_poi_anywhere_two": platformlessCopy(shortSeed...),
	// The places and charging sites TestEveryReadOfAPlaceReadsItsFacts and
	// TestAChargingSiteReadsItsFacts plant.
	"api_place_facts":  platformlessCopy(factsSeed...),
	"api_near_streets": platformlessCopy(factsSeed...),
	// The A98 line and cameras TestSpeedAlongReadsTheCorridorOfTheLine plants.
	"api_speed_official_along":  platformlessCopy(speedAlongSeed...),
	"api_speed_osm_along":       platformlessCopy(speedAlongSeed...),
	"api_motorway_road_weather": platformlessCopy(roadWeatherSeed...),
	"api_road_forecast_checked": platformlessCopy(roadWeatherSeed...),
	// the ledger, jams and Gemeinden TestTheLandTimelinePlacesEachJamInItsLand plants
	"api_land_jam_hours":  platformlessCopy(landJamSeed...),
	"api_land_jam_places": platformlessCopy(landJamSeed...),
	// The survey rows TestStopSurveysReadTheOpenRowsOfTheStops plants.
	"api_stop_surveys": platformlessCopy(surveySeed...),
	// The charging sites TestParkingAroundReadsTheNearestCharging plants.
	"api_parking_nearest_charging": platformlessCopy(parkingChargingSeed...),
	"api_motorway_timeline": platformlessCopy(`insert into public.autobahn_jam_hours (hour_start, road, jam_titles, jam_subtitles)
select date_trunc('hour', now()) - make_interval(hours => h), 'A98', array['A98 | Stau'], array['']
from generate_series(0, 23) h`),
	"api_location_land_area": func(t *testing.T) string {
		_, pdb := private(t, landArea(areaNames[0], 990101, -19.5, 74.5))
		return pdb.ReaderURL
	},
}

// platformlessCopy plants rows on a private copy and returns its reader URL.
func platformlessCopy(rows ...string) func(t *testing.T) string {
	return func(t *testing.T) string {
		_, pdb := private(t, rows...)
		return pdb.ReaderURL
	}
}

// platformlessNoRows are the statements whose rows the shared fixture may
// not hold, each with its reason; any other answers a row in some case.
var platformlessNoRows = map[string]string{
	"api_area_punctuality_snapshot": "the shared fixture keeps no punctuality snapshot; a planted one is read in TestTheSnapshotAnswersAsTheDefinitionAtItsInstant",
	"api_sweep_places":              "the shared fixture's motorway rows are of no sweep that is listed; planted ones are read in TestTheSituationsNearAreTheSameFromTheKeptSweeps",
	"api_stop_stations":             "the shared fixture's stops lie near no station page",
	"api_register_unlisted":         "every source of the shared fixture's places is in the list of sources; one that is missing is read in TestAPlacesSourceMissingFromTheListCostsItsFactsAlone",
	"api_recommendation_ids":        "the shared fixture may hold no recommendation; planted ones are read in TestASwitchedStrategyIsARecommendation",
	"api_register_differences":      "no source of the shared fixture states facts of its own; planted ones are read in TestASourceIsReadByItsOwnFacts",
	"api_state_events_english":      "the shared fixture keeps no English event name",
	"api_plan_drifted":              "a fresh connection holds no statement whose plan history drifted; a drifted one is read in TestADriftedOpaqueStatementIsPreparedAfreshAndSettlesGeneric",
}

// The tables that tell the kinds of a source's rows, each asked alone.
func init() {
	for _, name := range store.RowKindReads() {
		platformlessCases[name] = casesOf(`select`)
		platformlessNoRows[name] = "the shared fixture may hold no row of its table; one is planted in each in TestASourceNobodyKnowsAnswersByItsRowAlone"
	}
}

// TestThePlatformlessStatementsSettleAndAnswerAsEitherPlan: every named
// statement with no platform statement to compare with (store.NoPlatformRead)
// settles on a generic plan under the plan cache's own choice, and answers
// the same rows under a custom plan as under the generic one, as the parity
// holds every other named statement to.
func TestThePlatformlessStatementsSettleAndAnswerAsEitherPlan(t *testing.T) {
	byName := map[string]store.NamedRead{}
	for _, r := range store.NamedReads() {
		if store.NoPlatformRead(r.Name) != "" {
			byName[r.Name] = r
		}
	}
	if !slices.Equal(slices.Sorted(maps.Keys(byName)), slices.Sorted(maps.Keys(platformlessCases))) {
		t.Fatalf("the platformless statements %v, their cases %v", slices.Sorted(maps.Keys(byName)), slices.Sorted(maps.Keys(platformlessCases)))
	}
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), statementBound)
			defer cancel()
			url := db.ReaderURL
			if copyOf := platformlessDatabase[name]; copyOf != nil {
				url = copyOf(t)
			}
			c, err := pgx.Connect(ctx, url)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = c.Close(context.WithoutCancel(ctx)) }()
			argSets := distinctCases(platformlessCases[name](t, ctx, c))
			tx, err := c.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
			// The plan settings a read starts with, so the plans settled and
			// compared are the ones the reads run.
			if _, err := tx.Exec(ctx, store.ReadSettings); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(ctx, "set local statement_timeout = '1min'"); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Conn().Prepare(ctx, name, byName[name].SQL); err != nil {
				t.Fatal(err)
			}
			t.Run("settles", func(t *testing.T) {
				if err := settlesGeneric(ctx, tx, name, argSets[0]); err != nil {
					t.Error(err)
				}
			})
			rows := 0
			// Under the public audience and under the key's own, as the
			// parity replays each run under its own (rowRule).
			for _, own := range []string{"off", "on"} {
				inParts(t, "own key "+own, argSets, func(t *testing.T, argSets [][]any) {
					if _, err := tx.Exec(ctx, "select set_config('viafrei_api.own_key', $1, true)", own); err != nil {
						t.Fatal(err)
					}
					var answered [2][][]string
					for p, plan := range []string{"force_custom_plan", "force_generic_plan"} {
						if _, err := tx.Exec(ctx, "set local plan_cache_mode = "+plan); err != nil {
							t.Fatal(err)
						}
						for _, args := range argSets {
							answered[p] = append(answered[p], collect(t, ctx, tx, name, store.WithNames(name, args)))
						}
					}
					for i, want := range answered[0] {
						if got := answered[1][i]; !reflect.DeepEqual(got, want) {
							t.Errorf("%v: the generic plan's rows\n %q\nthe custom plan's\n %q", argSets[i], got, want)
						}
						rows += len(want)
					}
				})
			}
			if rows == 0 && platformlessNoRows[name] == "" {
				t.Error("no case answered a row: the check proves nothing")
			}
			t.Logf("%d cases, %d rows under each plan", len(argSets), rows)
		})
	}
	for name := range platformlessNoRows {
		if _, ok := byName[name]; !ok {
			t.Errorf("platformlessNoRows names %s, no platformless statement", name)
		}
	}
}

// casesATest is how many cases one test compares: a statement with more of
// them has a test for each part of them, none near the bound on one test
// (TST-012; 240 cases took 2.2 s on a runner).
const casesATest = 60

// inParts runs compare over cases as the test name, or a test within it for
// each casesATest of them when they are more.
func inParts(t *testing.T, name string, cases [][]any, compare func(*testing.T, [][]any)) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		if len(cases) <= casesATest {
			compare(t, cases)
			return
		}
		from := 1
		for part := range slices.Chunk(cases, casesATest) {
			t.Run(fmt.Sprintf("cases %d to %d", from, from+len(part)-1), func(t *testing.T) { compare(t, part) })
			from += len(part)
		}
	})
}

// sweptCases are the cases of a read near a point with the roads of the
// kept sweeps beside them: every road the fixture holds a row of, and none.
func sweptCases(of func(*testing.T, context.Context, *pgx.Conn) [][]any) func(*testing.T, context.Context, *pgx.Conn) [][]any {
	return func(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
		t.Helper()
		var every []string
		if err := c.QueryRow(ctx, `select array_agg(distinct road order by road) from public.autobahn_events`).Scan(&every); err != nil {
			t.Fatal(err)
		}
		var out [][]any
		for _, a := range of(t, ctx, c) {
			out = append(out, with(a, every), with(a, []string{}))
		}
		return out
	}
}

// chargingBaysCases are the plan cases of api_charging_bays: its float
// arrays are bound as such, which casesOf's text arrays are not.
func chargingBaysCases(*testing.T, context.Context, *pgx.Conn) [][]any {
	var out [][]any
	for _, at := range [][2][]float64{{{7.0, 7.0003, 8.0}, {50, 50, 50}}, {{8.0}, {50}}} {
		for _, t := range []time.Time{time.Now(), time.Now().Add(4 * time.Hour)} {
			for _, f := range [][]string{{"dortmund_parksensoren_bays"}, {}} {
				out = append(out, []any{at[0], at[1], 25.0, t, 10800, f})
			}
		}
	}
	return out
}

// cityPastCases are the plan cases of api_city_counts_past: its ids and
// instants are bound as arrays of their own types.
func cityPastCases(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
	t.Helper()
	start := time.Now().Truncate(15*time.Minute).AddDate(0, 0, -1).Add(-15 * time.Minute)
	starts := []time.Time{start.Add(-15 * time.Minute), start, start.Add(15 * time.Minute)}
	var out [][]any
	for _, sites := range [][]int64{{9101, 9102, 9103}, {1}} {
		for _, length := range []float64{900, 3600} {
			for _, f := range [][]string{{"hh_verkehrszaehlung"}, {}} {
				out = append(out, []any{sites, starts, length, f, starts[0]})
			}
		}
	}
	return out
}

// forecastCases are the plan cases of api_parking_forecast.
func forecastCases(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
	t.Helper()
	var ids []int64
	if err := c.QueryRow(ctx, "select array_agg(distinct facility_id) from public.parking_forecast_profiles").Scan(&ids); err != nil {
		t.Fatal(err)
	}
	var out [][]any
	for _, day := range []string{"weekday", "saturday"} {
		for _, f := range [][]string{{"fc_test"}, {}} {
			out = append(out, []any{ids, day, f, time.Now()})
		}
	}
	return out
}

// roadContextCases are the plan cases of api_road_context_near, of kinds with
// a rule and of one no code names: at the seed
// and away from it, one and all listed, of every street and of one, of its source and of none.
func roadContextCases(*testing.T, context.Context, *pgx.Conn) [][]any {
	first, none := "priority_1", ""
	var out [][]any
	for _, lat := range []float64{54.7, 10} {
		for _, limit := range []int{5, 1} {
			for _, street := range []string{"", "ring"} {
				for _, f := range [][]string{{"ctx_near"}, {}} {
					out = append(out, []any{4.7, lat, []string{"detour", "winter_service"}, []float64{1500, 1000}, []int{limit, limit}, time.Now(),
						[]*string{nil, &first}, []bool{true, true}, []bool{false, false}, []*string{nil, nil}, f, street},
						// a kind nobody knew when this was built, which no variant leads
						[]any{4.7, lat, []string{"invented_rank"}, []float64{500}, []int{limit}, time.Now(), []*string{&none}, []bool{false}, []bool{false}, []*string{nil}, f, street})
				}
			}
		}
	}
	return out
}

// distinctCases are the argument sets, each once, in their first order: a
// case builder that maps several cases onto one (onStretchRoads moves every
// road's case onto A101) would otherwise run the same reads again.
func distinctCases(cases [][]any) [][]any {
	seen := map[string]bool{}
	var out [][]any
	for _, c := range cases {
		k := caseKey(c)
		if !seen[k] {
			seen[k] = true
			out = append(out, c)
		}
	}
	return out
}

// caseKey is a case's arguments as text, an instant by its UTC value (not
// its monotonic reading or zone).
func caseKey(c []any) string {
	var b strings.Builder
	for _, v := range c {
		if at, ok := v.(time.Time); ok {
			v = at.UTC().Format(time.RFC3339Nano)
		}
		fmt.Fprintf(&b, "%T:%v\x00", v, v)
	}
	return b.String()
}

// parkingCorridorSitesCases are the cases of the corridor's read of the
// sites alone: the corridor read's (parkingCorridorCases) without the
// arguments of a report, over the whole road and within a radius of a
// facility's point.
func parkingCorridorSitesCases(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
	t.Helper()
	return casesOf(`select p.lat, p.lon, c.fs, p.r, c.k, c.am, c.road, c.l, c.line from (`+parkingCases(true, true)+`) c,
  lateral (select 0::float8 lat, 0::float8 lon, 0::float8 r
           union all (select st_y(st_pointonsurface(geom::geometry)), st_x(st_pointonsurface(geom::geometry)), 5000::float8
                      from public.parking_facilities where geom is not null order by id limit 1)) p
where cardinality(c.fs) > 0 and c.am is null and c.free = 0
  and c.t = (select max(observed_at) - interval '1 second' from public.parking_occupancy)`)(t, ctx, c)
}

// parkingCorridorCases are the corridor read's cases. Its text is no longer
// the road read's but for its order: it reads the sites near the line once
// (its near CTE), keeps those and lists them by it. So it is compared on the
// road read's cases (parkingCases) that reach that part: every road filed
// and none, with the line through every facility and without one, the
// radius and the cut, and a filter (the kind), at the newest reading and
// under every family. The other instants, the other filters and no family
// at all change only the occupancy and the conditions it shares with the
// road read, which the parity compares there; all of them took the plan
// test over its time bound (TST-012).
func parkingCorridorCases(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
	t.Helper()
	return casesOf(`select * from (`+parkingCases(true, true)+`) c
where cardinality(c.fs) > 0 and c.am is null and c.free = 0
  and c.t = (select max(observed_at) - interval '1 second' from public.parking_occupancy)`)(t, ctx, c)
}

// twinSources are the sources whose rows name their original, and those whose
// original is looked up (answers.Copies), as a statement's last two arguments.
const twinSources = `'{sperrinfosys_sn}'::text[], '{viz_berlin,roadworks_mv_planned,ald_14d,roadworks_akd,roadworks_he_gesammelt,traffic_nrw,traffic_nrw_einzel,traffic_hamburg}'::text[]`
