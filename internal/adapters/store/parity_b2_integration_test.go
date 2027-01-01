//go:build integration

package store_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

// The parity cases of the hydrogen, bay, lorry, POI and train-board
// statements (namedCases).

func init() {
	for name, sql := range map[string]string{
		"api_sharing_stations_near": `with fam as (select array_agg(distinct source_feed) f from public.gbfs_stations),
pt as (select st_x(geom::geometry) lon, st_y(geom::geometry) lat from public.gbfs_stations where geom is not null union all values (13.405::float8, 52.52::float8)),
t as (select max(observed_at) + interval '1 minute' t from public.gbfs_station_status union all select now())
select pt.lon, pt.lat, v.r, v.l, t.t, v.fs from pt, fam, t,
  lateral (values (1000::float8, 80, fam.f), (20000, 2, fam.f), (1000, 80, '{}'::text[])) v(r, l, fs)`,
		"api_sharing_vehicles_near": `with fam as (select array_agg(distinct source_feed) f from public.gbfs_vehicles),
pt as (select st_x(geom::geometry) lon, st_y(geom::geometry) lat from public.gbfs_vehicles where geom is not null union all values (13.405::float8, 52.52::float8))
select pt.lon, pt.lat, v.r, v.l, v.fs from pt, fam,
  lateral (values (1000::float8, 200, fam.f), (20000, 2, fam.f), (1000, 200, '{}'::text[])) v(r, l, fs)`,
		"api_sharing_nearest": `with fam as (select array_agg(distinct source_feed) f from public.gbfs_stations)
select pt.lon, pt.lat, 100000::float8, v.fs from (select st_x(geom::geometry) lon, st_y(geom::geometry) lat from public.gbfs_stations where geom is not null
  union all values (13.405::float8, 52.52::float8), (6.0, 47.0)) pt, fam, lateral (values (fam.f), ('{}'::text[])) v(fs)`,
		"api_speed_official": `select s.*, o.o from (` + speedCases + `) s, (values (0), (1)) o(o)`,
		"api_speed_osm":      speedOSMCases,
		"api_register":       `select`,
		"api_sources": `select f from (select array_agg(source_ref) f from public.contract_sources union all select '{}'::text[]
       union all select array_agg(source_ref) from (select source_ref from public.contract_sources order by source_ref limit 3) x) v`,
		"api_terms_texts":   `select f from (select array_agg(terms_gate) f from public.source_terms union all select '{}'::text[] union all select '{nope}') v`,
		"api_charging_near": chargingCases(),
		"api_charging_in_radius": `with fam as (select array_agg(distinct source_feed) f from public.charging_sites)
select pt.lat, pt.lon, v.fs, v.r from (select st_y(geom::geometry) lat, st_x(geom::geometry) lon from public.charging_sites where geom is not null
  union all values (52.52::float8, 13.405::float8)) pt, fam, lateral (values (fam.f, 5000::float8), (fam.f, 50000), ('{}'::text[], 5000)) v(fs, r)`,
		"api_freshness_versions": `select`,
		"api_provenance": `select v.fs, l.l from (select array_agg(source_ref) fs from public.contract_sources union all select '{}'::text[]
       union all select array_agg(source_ref) from (select source_ref from public.contract_sources order by source_ref limit 3) x) v,
  (values ('de'), ('en'), ('fr')) l(l)`,
		"api_provenance_all":        `select l from (values ('de'), ('en'), ('fr')) l(l)`,
		"api_parking_next_near":     parkingCases(false, false),
		"api_parking_near":          parkingCases(false, true),
		"api_parking_near_own":      parkingCases(false, true),
		"api_parking_next_near_own": parkingCases(false, false),
		"api_parking_next_road":     parkingCases(true, false),
		"api_parking_road":          parkingCases(true, true),
		"api_hydrogen_near": `with fam as (select array_agg(distinct source_feed) f from public.hydrogen_stations),
pt as (select st_x(geom::geometry) lon, st_y(geom::geometry) lat from public.hydrogen_stations where geom is not null
       union all values (13.405::float8, 52.52::float8))
select pt.lon, pt.lat, v.r, v.fs, w.v, v.l from pt, fam,
  lateral (values (50000::float8, fam.f, 10), (500000, fam.f, 2), (50000, '{}'::text[], 10)) v(r, fs, l),
  (values (null::text), ('Car'), ('Truck')) w(v)`,
		"api_hydrogen_nearest": `with fam as (select array_agg(distinct source_feed) f from public.hydrogen_stations)
select pt.lon, pt.lat, v.fs, w.v from (values (13.405::float8, 52.52::float8), (11.575, 48.137), (6.0, 47.0)) pt(lon, lat), fam,
  lateral (values (fam.f), ('{}'::text[])) v(fs), (values (null::text), ('Car'), ('Truck')) w(v)`,
		"api_bays_near": `with fam as (select array_agg(distinct source_feed) f from public.street_bays),
pt as (select st_x(geom::geometry) lon, st_y(geom::geometry) lat from public.street_bays where geom is not null
       union all values (13.405::float8, 52.52::float8)),
k as (select distinct kind k from public.street_bays),
t as (select max(message_at) + interval '1 minute' t from public.street_bay_state union all select now())
select pt.lon, pt.lat, v.r, k.k, t.t, 900, v.l, v.fs, w.free from pt, fam, k, t,
  lateral (values (500::float8, 50::bigint, fam.f), (5000, 2, fam.f), (500, 50, '{}'::text[])) v(r, l, fs), (values (false), (true)) w(free)`,
		"api_lorry_rules": `with fam as (select array_agg(distinct f) f from (select source_feed f from public.lorry_long_network_live union select source_feed from public.lorry_sevas_live
       union select source_feed from public.lorry_ivm_live union select source_feed from public.lorry_hb_live union select source_feed from public.lorry_city_live) x),
pt as (select st_x(st_pointonsurface(geom::geometry)) lon, st_y(st_pointonsurface(geom::geometry)) lat from public.lorry_long_network_live
       union select st_x(st_pointonsurface(geom::geometry)), st_y(st_pointonsurface(geom::geometry)) from public.lorry_city_live
       union select null, null),
rd as (select distinct upper(replace(road, ' ', '')) r from public.lorry_long_network_live where road is not null union select '')
select v.fs, rd.r, l.l, pt.lon, pt.lat, 5000::float8, 50 from fam, pt, rd,
  (values ('long_lorry'), ('other')) l(l), lateral (values (fam.f), ('{}'::text[])) v(fs)
where pt.lon is not null or rd.r <> ''`, // the operation refuses a question without a position and a road
		"api_poi_match": `with fam as (select array_agg(distinct source_id) f from public.osm_pois),
q as (select distinct x.q, place_norm t, st_x(geom::geometry) lon, st_y(geom::geometry) lat, category c from public.osm_pois,
  lateral (values (left(name_norm, 4)), (left(name_norm, 2)), (left(lower(brand), 3))) x(q) where name_norm is not null and x.q is not null)
select q.q, v.t, v.lon, v.lat, v.r, v.c, v.fs, 51, q.q from q, fam,
  lateral (values (null::text, null::float8, null::float8, 0::float8, null::text, fam.f), (q.t, null, null, 0, null, fam.f),
                  (null, q.lon, q.lat, 2000, null, fam.f), (null, q.lon, q.lat, 2000, q.c, fam.f), (null, null, null, 0, null, '{}'::text[])) v(t, lon, lat, r, c, fs)`,
		"api_train_board": `with fam as (select array_agg(distinct source_id) f from domains.train_board_departures)
select e.eva, v.fs from (select distinct eva from domains.train_board_departures union all select '0000000') e, fam,
  lateral (values (fam.f), ('{}'::text[])) v(fs)`,
	} {
		namedCases[name] = casesOf(sql)
	}
}

// speedCases are a point at every camera and in Berlin, under two radii,
// the day of the newest announced check and today, every family and none.
const speedCases = `with fam as (select array_agg(distinct f) f from (select source_feed f from public.speed_enforcement union select source_feed from public.hh_cameras
       union select source_id from public.osm_speed_cameras) x),
pt as (select st_x(geom::geometry) lon, st_y(geom::geometry) lat from public.speed_enforcement where geom is not null
       union select st_x(geom::geometry), st_y(geom::geometry) from public.osm_speed_cameras union values (13.405::float8, 52.52::float8)),
d as (select coalesce(max(valid_from), current_date) d from public.speed_enforcement union select current_date)
select pt.lon, pt.lat, v.r, d.d, v.fs, v.l from pt, fam, d,
  lateral (values (2000::float8, fam.f, 50), (20000, fam.f, 3), (2000, '{}'::text[], 50)) v(r, fs, l)`

// speedOSMCases are speedCases with the official lists' Gemeinden the cut
// is given ($7): none, and the first municipalities of the gazetteer.
const speedOSMCases = `with c as (select '{}'::text[] cells
  union all select array(select admin_code from public.gazetteer_places where kind = 'municipality' and admin_code ~ '^[0-9]{8}$' order by admin_code limit 3))
select s.*, c.cells from (` + speedCases + `) s, c`

// chargingCases are a point at every site and in Berlin, and every
// site by its id and one no site holds, with and without the page slug,
// now and before and after every report,
// under the filters each alone (access, power, plug, power ceiling,
// operator, terms), every family and none.
func chargingCases() string {
	// every site's point and Berlin's (the ring), and every site by its id
	// and one that is none (the site)
	pt := `select st_y(geom::geometry) lat, st_x(geom::geometry) lon, '' id from public.charging_sites where geom is not null
       union all values (52.52::float8, 13.405::float8, '')
       union all select 0::float8, 0::float8, source_feed || ':' || site_id from public.charging_sites union all values (0, 0, 'nope:x')`
	return `with fam as (select array_agg(distinct source_feed) f from public.charging_sites),
op as (select coalesce((select ` + energy.OperatorKeySQL("operator") + ` from public.charging_sites where operator is not null limit 1), 'x') k),
pt as (` + pt + `),
t as (select now() t union select max(observed_at) - interval '1 second' from public.charging_point_status
      union select min(observed_at) from public.charging_point_status)
select pt.lat, pt.lon, v.fs, v.r, v.acc, v.kw, v.l, t.t, v.plug, v.mx, v.op, v.pf, v.terms, pt.id, sl.sl, null::timestamptz
from pt, fam, op, t, (values (false), (true)) sl(sl), lateral (values
  (fam.f, 5000::float8, null::text[], 0::float8, 11::bigint, null::text, 0::float8, null::text, false, null::text[]),
  (fam.f, 50000, null, 0, 2, null, 0, null, false, null),
  (fam.f, 5000, '{public}', 50, 11, null, 0, null, true, null),
  (fam.f, 5000, '{restricted}', 0, 11, null, 0, null, false, null),
  (fam.f, 5000, null, 0, 11, 'ccs2', 0, null, true, null),
  (fam.f, 5000, null, 0, 11, 'type2', 22, null, true, null),
  (fam.f, 5000, null, 0, 11, null, 0, op.k, false, null),
  (fam.f, 5000, null, 0, 11, null, 0, '` + energy.NoOperatorKey + `', false, null),
  (fam.f, 5000, null, 0, 11, null, 0, null, true, '{card}'),
  (fam.f, 5000, null, 0, 11, null, 0, null, true, '{free,open247}'),
  ('{}'::text[], 5000, null, 0, 11, null, 0, null, false, null)) v(fs, r, acc, kw, l, plug, mx, op, pf, terms)`
}

// parkingCases are the parking reads' arguments: a point at every facility
// and in Berlin (along a road: every road filed, none, with the line through
// every facility and without one), now and around the reports, each filter
// alone (kind, amenities, free spaces), every family and none.
func parkingCases(road, list bool) string {
	at := `select st_y(st_pointonsurface(geom::geometry)) lat, st_x(st_pointonsurface(geom::geometry)) lon, ''::text road, null::text line
         from public.parking_facilities where geom is not null union all values (52.52::float8, 13.405::float8, '', null)`
	if road {
		at = `select 0::float8 lat, 0::float8 lon, r.road, l.line from (select distinct road from public.parking_facilities where road is not null
           union select 'A0') r(road), (select encode(st_asewkb(st_makeline(st_pointonsurface(geom::geometry) order by id)), 'hex') line
           from public.parking_facilities where geom is not null union all select null) l`
	}
	cols := `pt.lat, pt.lon, v.fs, v.occ, v.r, t.t, v.k, v.am, pt.road`
	if list {
		cols = `pt.lat, pt.lon, v.fs, v.occ, v.r, v.free, t.t, v.k, v.am, pt.road, v.l`
	}
	if road {
		cols += `, pt.line`
	}
	cols += `, v.w`
	if list {
		cols += `, '{}'::text[] qf, '{}'::bigint[] qs, '{}'::bigint[] ql`
	}
	return `with fam as (select array_agg(distinct f) f from (select source_feed f from public.parking_facilities union select source_feed from public.parking_facilities_bysa
       union select source_feed from public.parking_facilities_odbl union select source_feed from public.parking_facilities_sid) x),
occ as (select array_agg(distinct f) f from (select source_feed f from public.parking_occupancy union select source_feed from public.parking_occupancy_odbl
       union select source_feed from public.parking_occupancy_sid) x),
am as (select coalesce((select facilities[1:1] from public.parking_facilities where cardinality(facilities) > 0 limit 1), '{x}') a),
pt as (` + at + `),
t as (select now() t union select max(observed_at) - interval '1 second' from public.parking_occupancy union select min(observed_at) from public.parking_occupancy)
select ` + cols + ` from pt, t, lateral (select fam.f fs, occ.f occ, v.* from fam, occ, am, lateral (values
  (5000::float8, 0, null::text, null::text[], 21::bigint, '{}'::text[]), (50000, 0, null, null, 2, '{}'), (5000, 0, 'truck', null, 21, '{}'),
  (5000, 0, null, am.a, 21, occ.f), (5000, 1, null, null, 21, '{}'), (5000, 1, null, null, 21, occ.f[1:1])) v(r, free, k, am, l, w)
  union all select '{}'::text[], '{}'::text[], 5000, 0, null, null, 21, '{}'::text[]) v`
}

// placeCases are the place read's cases: every gazetteer id, and place page
// slugs, which the fixtures hold none of, so the cases plant them (a slug of
// each keyed Gemeinde, and one of a key no Gemeinde has) and
// remove them when the test ends; each under the families, none, and the
// stop families alone.
func placeCases(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
	o, err := pgx.Connect(ctx, db.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = o.Close(context.WithoutCancel(ctx)) }()
	if _, err := o.Exec(ctx, `insert into public.place_slugs (ags, slug, name)
  select g.admin_code, 'parity-' || translate(g.admin_code, '0123456789', 'abcdefghij'), g.name
  from (select distinct on (admin_code) admin_code, name from public.gazetteer_places
        where source_id = 'bkg_gvisys' and kind = 'city' and admin_code ~ '^[0-9]{8}$' order by admin_code, id) g
  union all values ('99999999', 'parity-nowhere', 'Nirgendwo')`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		o, err := pgx.Connect(context.WithoutCancel(ctx), db.OwnerURL)
		if err == nil {
			// the register keeps a slug for good (its trigger refuses a
			// delete); the test's own slugs leave with the trigger off
			_, err = o.Exec(context.WithoutCancel(ctx), `begin; set local session_replication_role = replica;
  delete from public.place_slugs where slug like 'parity-%'; commit`)
			_ = o.Close(context.WithoutCancel(ctx))
		}
		if err != nil {
			t.Error(err)
		}
	})
	ids := column(t, ctx, c, `select slug from public.place_slugs where slug like 'parity-%' order by slug`)
	if len(ids) < 3 {
		t.Fatal("no keyed Gemeinde to plant a place slug for: the slug cases prove nothing")
	}
	ids = append(ids, column(t, ctx, c, `select id::text from public.gazetteer_places order by id`)...)
	ids = append(ids, "0", "x1", "99999999999999999999", "", "no-such-place")
	families := column(t, ctx, c, `select distinct source_id from public.gazetteer_places`)
	var out [][]any
	for _, id := range ids {
		out = append(out, []any{id, families, []string{}}, []any{id, []string{}, []string{}}, []any{id, []string{}, families})
	}
	return out
}

func init() { namedCases["api_place_by_id"] = placeCases }
