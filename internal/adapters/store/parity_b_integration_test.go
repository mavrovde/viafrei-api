//go:build integration

package store_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// The parity cases of the Set B statements (namedCases): each is built by a
// statement over the seeded database, whose every row is one argument set.

func init() {
	for name, sql := range map[string]string{
		"api_fuel_near": `with fam as (select array_agg(distinct coalesce(source_feed, source)) f from public.fuel_stations),
pt as (select st_x(geom::geometry) lon, st_y(geom::geometry) lat from public.fuel_stations where geom is not null
       union all values (13.405::float8, 52.52::float8))
select pt.lon, pt.lat, v.r, v.fs, v.lim from pt, fam,
  lateral (values (fam.f, 5000::float8, 200::bigint), (fam.f, 25000, 3), (array['tankerkoenig_hist'], 25000, 200), ('{}'::text[], 5000, 200)) v(fs, r, lim)`,
		"api_fuel_coverage": `with fam as (select array_agg(distinct coalesce(source_feed, source)) f from public.fuel_stations),
pt as (select st_x(geom::geometry) lon, st_y(geom::geometry) lat from public.fuel_stations where geom is not null
       union all values (13.405::float8, 52.52::float8)),
g as (select distinct product g from public.fuel_prices union all select null union all select 'hydrogen'),
t as (select max(observed_at) + interval '1 minute' t from public.fuel_prices union all select now())
select pt.lon, pt.lat, 5000::float8, fam.f, g.g, 25000::float8, v.s, t.t from pt, fam, g, t, (values (600), (86400 * 30)) v(s)`,
		"api_fuel_by_id": `with fam as (select array_agg(distinct coalesce(source_feed, source)) f from public.fuel_stations),
t as (select max(observed_at) + interval '1 minute' t from public.fuel_prices union all select now())
select x.i, v.fs, w.s, t.t from (select id i from public.fuel_stations union all select 'no-such-station') x, fam, t,
  lateral (values (fam.f), (array['tankerkoenig_hist']), ('{}'::text[])) v(fs), (values (600), (86400 * 30)) w(s)`,
		"api_coverage_kinds": coverageFamilies,
		"api_coverage_lands": coverageFamilies,
		"api_coverage_addresses": `select f from (select array_agg(distinct source_id) f from public.osm_addresses) x
union all select '{}'::text[] union all select array['osm_none']`,
		"api_address_exact": `with fam as (select array_agg(distinct source_id) f from public.osm_addresses),
a as (select street_norm s, house_number_norm h, postcode p, place_norm t from public.osm_addresses where street_norm is not null)
select a.s, a.h, v.p, v.t, fam.f, v.l from a, fam,
  lateral (values (a.p, null::text, 10), (null, a.t, 10), (a.p, a.t, 1), ('00000', a.t, 10), (null, null, 10), (a.p, 'nirgendwo', 10)) v(p, t, l)
union all select 'x', '1', '10115', null, '{}'::text[], 10`,
		"api_weather_warnings_page": weatherPageCases,
		"api_weather_warnings_here": `select f, t, lat, lon from (` + weatherPoints + `) x`,
		"api_weather_cell_at":       `select distinct f, lat, lon from (` + weatherPoints + `) x`,
		"api_weather_cell_named": `with fam as (select array_agg(distinct source_feed order by source_feed) f from public.weather_warnings)
select fam.f, n from fam, (select distinct area_desc n from public.weather_warnings where area_desc is not null union all select 'Nirgendwo') a
union all select '{}'::text[], (select min(area_desc) from public.weather_warnings)`,
		"api_weather_cell_warnings": `with fam as (select array_agg(distinct source_feed order by source_feed) f from public.weather_warnings),
k as (select warncell_id k from public.weather_warnings union select area_desc from public.weather_warnings where area_desc is not null),
t as (select valid_from + interval '1 minute' t from public.weather_warnings union select now() union select now() + interval '400 days')
select fam.f, k.k, t.t, l from fam, k, t, (values (0), (3)) v(l)`,
		"api_rule_topic": `select topic_code, l from (select topic_code from public.driving_rule_topics union all select 'no-such-topic') t, (values ('de'), ('en')) v(l)`,
		"api_zones_at": `with fam as (select array_agg(distinct source_feed order by source_feed) f from public.lez_zones_live),
pt as (select st_x(st_pointonsurface(geom)) lon, st_y(st_pointonsurface(geom)) lat from public.lez_zones_live
       union all select st_x(st_pointonsurface(geom)) + 0.05, st_y(st_pointonsurface(geom)) from public.lez_zones_live
       union all values (13.405::float8, 52.52::float8), (6.0, 47.0))
select f, r, t, lon, lat, e from fam, pt, (values (5000::float8, 500::float8), (0, 0), (100000, 100000)) v(r, e),
  (select c.checked_at + interval '1 minute' t from public.feed_checks c where c.feed_key in (select source_feed from public.lez_zones_live)
   union select now() union select now() + interval '400 days') w
union all select '{}'::text[], 5000::float8, now(), lon, lat, 500::float8 from pt`,
		"api_zone_entries": `select array[c] from (select distinct unnest(place_codes) c from public.lez_list_entries) x
union all select '{}'::text[] union all select array['00000000']
union all select array_agg(c) from (select distinct unnest(place_codes) c from public.lez_list_entries) y`,
		"api_zone_entry_named": `select entry_key from public.lez_list_entries
union all select unnest(aliases) from public.lez_list_entries union all select 'nirgendwo'`,
	} {
		namedCases[name] = casesOf(sql)
	}
}

// coverageFamilies are every gazetteer family, one, and none.
const coverageFamilies = `select f from (select array_agg(distinct source_id) f from public.gazetteer_places) x
union all select array[min(source_id)] from public.gazetteer_places union all select '{}'::text[]`

// weatherPoints are a point inside each seeded warning's area, at the start
// of the warning and a minute after, a day before the first and after the
// last, and at now; and a point in the sea.
const weatherPoints = `with fam as (select array_agg(distinct source_feed order by source_feed) f from public.weather_warnings),
pt as (select st_y(st_pointonsurface(area::geometry)) lat, st_x(st_pointonsurface(area::geometry)) lon from public.weather_warnings where area is not null
       union values (54.9::float8, 3.0::float8)),
t as (select valid_from t from public.weather_warnings union select valid_from + interval '1 minute' from public.weather_warnings
      union select min(valid_from) - interval '1 day' from public.weather_warnings
      union select max(coalesce(valid_to, valid_from)) + interval '1 day' from public.weather_warnings union select now())
select fam.f, t.t, pt.lat, pt.lon from fam, pt, t`

// weatherPageCases are weatherPoints under a floor, the hazards kept and
// whether the unmapped ones are, a limit and a look-ahead; and once with no
// family.
const weatherPageCases = `with every as (select array['thunderstorm','wind','flood','snow','ice','rain','fog','heat','frost','uv'] e)
select f, t, lat, lon, lvl, hz, other, every.e, lim, t + la
from (` + weatherPoints + `) x, every,
  (values (0, array['thunderstorm','wind','flood','snow','ice','rain','fog','heat','frost','uv'], true, 50::bigint, interval '0'),
          (2, array['wind','ice'], false, 2::bigint, interval '1 day'),
          (1, '{}'::text[], true, 1::bigint, interval '6 hours')) v(lvl, hz, other, lim, la)
union all select '{}'::text[], now(), 52.52::float8, 13.405::float8, 0, '{}'::text[], true, every.e, 5::bigint, now() from every`

// typedArray is an array column as the slice its statement parameter takes:
// text[] (or an empty array) as []string, float8[] as []float64, int[] as
// []int32, bigint[] as []int64, timestamptz[] as []time.Time, boolean[] as
// []bool. Any other element, a null among them, is an error: a case must
// never pass "" or 0 for a value it did not mean.
func typedArray(a []any) (any, error) {
	switch {
	case len(a) == 0:
		return []string{}, nil
	case allOf[string](a):
		return sliceOf[string](a), nil
	case allOf[float64](a):
		return sliceOf[float64](a), nil
	case allOf[int32](a):
		return sliceOf[int32](a), nil
	case allOf[int64](a):
		return sliceOf[int64](a), nil
	case allOf[time.Time](a):
		return sliceOf[time.Time](a), nil
	case allOf[bool](a):
		return sliceOf[bool](a), nil
	}
	return nil, fmt.Errorf("an array argument of %T elements (or with a null) has no parameter type here: %v", a[0], a)
}

// allOf is whether every element of a is a T.
func allOf[T any](a []any) bool {
	for _, e := range a {
		if _, ok := e.(T); !ok {
			return false
		}
	}
	return true
}

// sliceOf is a, every element a T, as a []T.
func sliceOf[T any](a []any) []T {
	out := make([]T, len(a))
	for i, e := range a {
		out[i] = e.(T)
	}
	return out
}

// casesOf reads the argument sets of sql's rows.
func casesOf(sql string) func(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
	return func(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
		t.Helper()
		rows, err := c.Query(ctx, sql)
		if err != nil {
			t.Fatal(err)
		}
		out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) ([]any, error) {
			v, err := r.Values()
			if err != nil {
				return nil, err
			}
			for i, x := range v {
				if a, ok := x.([]any); ok {
					if v[i], err = typedArray(a); err != nil {
						return nil, err
					}
				}
			}
			return v, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(out) == 0 {
			t.Fatal("no case")
		}
		return out
	}
}

// plantLandAddresses plants an address of a known Land beside each of two
// of the fixture's Gemeinden, and one of no known Land, which the fixture's
// addresses may not hold, and removes them when the test ends.
func plantLandAddresses(t *testing.T, ctx context.Context) {
	t.Helper()
	o, err := pgx.Connect(ctx, db.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = o.Close(context.WithoutCancel(ctx)) }()
	if _, err := o.Exec(ctx, `insert into public.osm_addresses (osm_type, osm_id, street, house_number, postcode, place, street_norm, house_number_norm,
    place_norm, geom, source_id, extract_date, first_seen_at, last_seen_at, land)
  select 'node', 9999990000 + g.n, 'Grenzweg', g.n::text, '99999', 'Randtal', 'grenzweg', g.n::text, 'randtal',
         st_project(g.geom, 500, radians(90)), 'osm', current_date, now(), now(), k.land
  from (select x.geom, row_number() over (order by x.id) n from public.gazetteer_places x
        where x.source_id = 'bkg_gvisys' and x.kind = 'city' and x.geom is not null order by x.id limit 3) g
  join (values (1, 'nordrhein-westfalen'), (2, 'baden-wuerttemberg'), (3, 'atlantis')) k(n, land) on k.n = g.n
  where not exists (select 1 from public.osm_addresses a where a.osm_type = 'node' and a.osm_id = 9999990000 + g.n)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := context.WithoutCancel(ctx)
		o, err := pgx.Connect(ctx, db.OwnerURL)
		if err == nil {
			_, err = o.Exec(ctx, `delete from public.osm_addresses where osm_type = 'node' and osm_id between 9999990001 and 9999990003`)
			_ = o.Close(ctx)
		}
		if err != nil {
			t.Error(err)
		}
	})
}

// parkingLandsCases are the point-to-Land statements' cases over the
// planted addresses: the points of the addresses and Gemeinden, each also
// moved off, at once and alone, and no point.
func parkingLandsCases(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
	t.Helper()
	plantLandAddresses(t, ctx)
	pts := positions(t, ctx, c, `select st_y(p), st_x(p) from (
	  (select geom::geometry p from public.osm_addresses where geom is not null and land is not null order by osm_type, osm_id desc limit 10)
	  union all (select geom::geometry from public.gazetteer_places where source_id = 'bkg_gvisys' and kind = 'city' and geom is not null order by id limit 10)) x order by 1, 2`)
	var lon, lat []float64
	out := [][]any{{[]float64{}, []float64{}}, {[]float64{0}, []float64{0}}}
	for _, p := range pts {
		lon, lat = append(lon, p[1], p[1]+0.05), append(lat, p[0], p[0]+0.05)
		out = append(out, []any{[]float64{p[1]}, []float64{p[0]}})
	}
	return append(out, []any{lon, lat})
}

func init() {
	namedCases["api_parking_lands_address"] = parkingLandsCases
	namedCases["api_parking_lands_centroid"] = parkingLandsCases
}

// fuelBoardAt is the instant the planted board is about: past every seeded
// price, so the planted stations alone are inside its held window.
var fuelBoardAt = time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)

// plantFuelBoard plants a board around fuelBoardAt and removes it when the
// test ends: in Nordrhein-Westfalen five stations, four current (two tied
// on E10, one with no E10) and one dated, so the bound of three cuts; in
// Bayern one dated station, its town places stored; two stations of no
// Land; and what the board never reads: a closed station's price, a zero
// price, a retracted price and a retracted station.
func plantFuelBoard(t *testing.T, ctx context.Context, owner string) {
	t.Helper()
	o, err := pgx.Connect(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = o.Close(context.WithoutCancel(ctx)) }()
	at := fuelBoardAt
	for _, sql := range []string{
		`insert into public.fuel_stations (id, name, brand, street, house_no, postcode, city, geom, source_feed)
		 select 'fbp-' || k.id, k.name, k.brand, 'Musterweg', k.id, '99999', k.city, st_setsrid(st_makepoint(9, 50), 4326)::geography, 'tankerkoenig'
		 from (values ('01', 'Eins', 'Alpha', 'Musterstadt'), ('02', 'Zwei', 'Beta', 'Musterstadt'), ('03', 'Drei', 'Alpha', 'Musterstadt'),
		              ('04', 'Vier', null, 'Musterstadt'), ('05', 'Fünf', 'Gamma', null), ('06', 'Sechs', 'Delta', 'Frankfurt'),
		              ('07', 'Sieben', 'Alpha', 'Nirgendwo'), ('08', 'Acht', 'Beta', 'Nirgendwo'), ('09', 'Neun', 'Alpha', 'Musterstadt'),
		              ('10', 'Zehn', 'Alpha', 'Musterstadt'), ('11', 'Elf', 'Alpha', 'Musterstadt')) k(id, name, brand, city)
		 where not exists (select 1 from public.fuel_stations s where s.id = 'fbp-' || k.id)`,
		`update public.fuel_stations set land = case when id in ('fbp-01', 'fbp-02', 'fbp-03', 'fbp-04', 'fbp-05', 'fbp-09', 'fbp-10', 'fbp-11') then '05'
		   when id = 'fbp-06' then '09' end,
		   town_places = case when id = 'fbp-06' then '[{"ags": "0641", "name": "Frankfurt"}, {"ags": "06412000", "name": "Frankfurt am Main"}]'::jsonb
		   when id = 'fbp-01' then '[]'::jsonb end
		 where id like 'fbp-%'`,
		`update public.fuel_stations set deleted_at = now() where id = 'fbp-11'`,
		`insert into public.fuel_price_latest (station_id, product, price, is_open, observed_at, source_feed)
		 select 'fbp-' || p.id, p.product, p.price, p.open, $1::timestamptz - make_interval(secs => p.age), 'tankerkoenig'
		 from (values ('01', 'e10', 1.739, true, 60), ('01', 'e5', 1.799, true, 60), ('02', 'e10', 1.739, true, 120), ('02', 'diesel', 1.659, null, 120),
		              ('03', 'e10', 1.709, true, 300), ('04', 'e5', 1.759, true, 600), ('05', 'diesel', 1.599, true, 7200),
		              ('06', 'e10', 1.689, true, 90000), ('07', 'e5', 1.819, true, 30), ('08', 'e5', 1.829, true, 200000),
		              ('09', 'e10', 1.599, false, 60), ('10', 'e10', 0, true, 60), ('10', 'e5', 1.5, true, 60),
		              ('11', 'e10', 1.499, true, 60)) p(id, product, price, open, age)
		 on conflict (station_id, product) do nothing`,
		`update public.fuel_price_latest set deleted_at = now() where station_id = 'fbp-10' and product = 'e5'`,
	} {
		var args []any
		if strings.Contains(sql, "$1") {
			args = []any{at}
		}
		_, err := o.Exec(ctx, sql, args...)
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		ctx := context.WithoutCancel(ctx)
		o, err := pgx.Connect(ctx, owner)
		if err == nil {
			_, err = o.Exec(ctx, `delete from public.fuel_price_latest where station_id like 'fbp-%'`)
			if err == nil {
				_, err = o.Exec(ctx, `delete from public.fuel_stations where id like 'fbp-%'`)
			}
			_ = o.Close(ctx)
		}
		if err != nil {
			t.Error(err)
		}
	})
}

// fuelBoardCases are the board's cases: the planted instant, an hour and
// four days on, the seeded prices' newest minute; each under the cache
// window of 30 minutes and of a month, three a Land and one.
func fuelBoardCases(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
	t.Helper()
	plantFuelBoard(t, ctx, db.OwnerURL)
	instants := []time.Time{fuelBoardAt, fuelBoardAt.Add(time.Hour), fuelBoardAt.Add(96 * time.Hour)}
	var seeded *time.Time
	if err := c.QueryRow(ctx, `select max(observed_at) + interval '1 minute' from public.fuel_price_latest where station_id not like 'fbp-%'`).Scan(&seeded); err != nil {
		t.Fatal(err)
	}
	if seeded != nil {
		instants = append(instants, *seeded)
	}
	var out [][]any
	for _, at := range instants {
		for _, w := range []int64{1800, 86400 * 30} {
			for _, n := range []int64{3, 1} {
				out = append(out, []any{at, max(int64(259200), w), n, w})
			}
		}
	}
	return out
}

func init() {
	namedCases["api_fuel_board"] = fuelBoardCases
}
