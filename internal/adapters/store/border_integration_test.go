//go:build integration

package store_test

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// borderAt lies just east of a planted Land area (a box from -19.5 to
// -19.1 east, 74.5 to 74.9 north), so it may lie abroad.
var borderAt = geo.Point{Lat: 74.7, Lon: -19.0}

// borderSeed: the Land area; a Gemeinde inside it about 4.4 km from
// borderAt and one farther; and the location code list's motorway points:
// A901 twice near the box's eastern edge (its nearest one the crossing),
// A902 deep inside it, A903 near its edge but far from borderAt.
var borderSeed = []string{
	landArea("bayern", 99701, -19.3, 74.7),
	`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, population, geom) values
	   ('city', 'Grenzdorf', 'grenzdorf', 'bkg_gvisys', 'vfr-99701001', '99701001', 900, vf_test.point(st_setsrid(st_makepoint(-19.15, 74.7), 4326))),
	   ('city', 'Hinterdorf', 'hinterdorf', 'bkg_gvisys', 'vfr-99701002', '99701002', 900, vf_test.point(st_setsrid(st_makepoint(-19.45, 74.7), 4326)))`,
	`insert into public.place_slugs (ags, slug, name, assigned_at) values ('99701001', 'grenzdorf', 'Grenzdorf', now())`,
	`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, geom) values
	   (58, 1, 997011, '22.0', 'P', 1, 3, 'A901', '1', 'Grenze', vf_test.point(st_setsrid(st_makepoint(-19.11, 74.7), 4326))),
	   (58, 1, 997012, '22.0', 'P', 1, 3, 'A901', '2', null, vf_test.point(st_setsrid(st_makepoint(-19.12, 74.71), 4326))),
	   (58, 1, 997013, '22.0', 'P', 1, 3, 'A902', '1', 'Mitte', vf_test.point(st_setsrid(st_makepoint(-19.3, 74.7), 4326))),
	   (58, 1, 997014, '22.0', 'P', 1, 3, 'A903', '1', 'Fern', vf_test.point(st_setsrid(st_makepoint(-19.11, 74.88), 4326)))`,
}

// borderQuery is the platform's: 30 km, three crossings within 60 km,
// 600 candidates, 2 km of the line.
func borderQuery(crossings bool) places.BorderQuery {
	return places.BorderQuery{NearM: 30000, Crossings: crossings, CrossingsMax: 3, Candidates: 600, CrossingsNearM: 60000, LineM: 2000}
}

// A position that may lie abroad is told the nearest German Gemeinde and,
// when asked, the border crossings near it; one in Germany neither.
func TestAPositionAbroadIsToldTheNearestGermanGemeindeAndTheCrossings(t *testing.T) {
	st, pdb := private(t, borderSeed...)
	fams := every(t)
	l, err := st.Location(bounded(t), places.LocationQuery{At: borderAt, Border: borderQuery(true)}, fams)
	if err != nil || !l.MayLieAbroad || l.Gemeinde != nil {
		t.Fatalf("abroad %+v %v", l, err)
	}
	g := l.BorderGemeinde
	if g == nil || g.Code != "99701001" || g.Name != "Grenzdorf" || g.Family != "bkg_gvisys" || g.Slug == nil || *g.Slug != "grenzdorf" ||
		g.At != (geo.Point{Lat: 74.7, Lon: -19.15}) || g.Metres < 4000 || g.Metres > 4800 {
		t.Errorf("Gemeinde %+v", g)
	}
	if len(l.BorderCrossings) != 2 || l.BorderCrossings[0].Road != "A901" || l.BorderCrossings[0].Name != "Grenze" ||
		l.BorderCrossings[1].Road != "A903" || l.BorderCrossings[0].Metres > l.BorderCrossings[1].Metres ||
		!slices.Equal(l.CrossingFamilies, []string{"bast_lcl", "osm"}) {
		t.Errorf("crossings %+v from %v", l.BorderCrossings, l.CrossingFamilies)
	}
	// One crossing at most, within 10 km: A901 alone.
	q := borderQuery(true)
	q.CrossingsMax, q.CrossingsNearM = 1, 10000
	if l, err = st.Location(bounded(t), places.LocationQuery{At: borderAt, Border: q}, fams); err != nil || len(l.BorderCrossings) != 1 || l.BorderCrossings[0].Road != "A901" {
		t.Errorf("one %+v %v", l.BorderCrossings, err)
	}
	// Not asked, no crossing is read; under 1 km no Gemeinde is that near.
	q = borderQuery(false)
	q.NearM = 1000
	if l, err = st.Location(bounded(t), places.LocationQuery{At: borderAt, Border: q}, fams); err != nil || l.BorderCrossings != nil || l.BorderGemeinde != nil {
		t.Errorf("not asked %+v %v", l, err)
	}
	// Without the list's family no point is a candidate; without the
	// boundary's none is judged near the line.
	without := func(f string) []string {
		return slices.DeleteFunc(slices.Clone(fams), func(x string) bool { return x == f })
	}
	if l, err = st.Location(bounded(t), places.LocationQuery{At: borderAt, Border: borderQuery(true)}, without("bast_lcl")); err != nil ||
		l.BorderCrossings == nil || len(l.BorderCrossings) != 0 || l.CrossingFamilies != nil {
		t.Errorf("no list %+v %v", l, err)
	}
	// In Germany neither is read.
	if l, err = st.Location(bounded(t), places.LocationQuery{At: geo.Point{Lat: 74.7, Lon: -19.3}, Border: borderQuery(true)}, fams); err != nil ||
		l.MayLieAbroad || l.BorderGemeinde != nil || l.BorderCrossings != nil {
		t.Errorf("inside %+v %v", l, err)
	}
	fst, f := faultyOn(t, pdb.ReaderURL)
	failEach(t, fst, f, "Location", func(ctx context.Context, s *store.Store) error {
		_, err := s.Location(ctx, places.LocationQuery{At: borderAt, Border: borderQuery(true)}, fams)
		return err
	})
}

// The three statements answer as the platform's place page reads (the
// digest's GEMEINDE_NEAREST_SQL, BORDER_CANDIDATES_SQL over the motorway
// points view inlined, NEAR_NATIONAL_BORDER_SQL), row for row, over the
// seeded border and a spread of positions and distances.
func TestTheBorderStatementsAnswerAsThePlatform(t *testing.T) {
	_, cp := private(t, borderSeed...)
	ctx := bounded(t)
	conn, err := cp.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	sqlOf := map[string]string{}
	for _, r := range store.NamedReads() {
		sqlOf[r.Name] = r.SQL
	}
	rowsOf := func(sql string, args ...any) [][]any {
		t.Helper()
		rows, _ := conn.Query(ctx, sql, args...)
		out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) ([]any, error) { return r.Values() })
		if err != nil {
			t.Fatalf("%v\n%s", err, sql)
		}
		return out
	}
	all := []string{"bkg_gvisys", "bast_lcl", "osm"}
	compared := 0
	for _, at := range []geo.Point{borderAt, {Lat: 74.7, Lon: -18.9}, {Lat: 74.95, Lon: -19.2}, {Lat: 74.7, Lon: -19.3}, {Lat: 10, Lon: 10}} {
		for _, m := range []float64{1000, 5000, 30000, 60000} {
			// The platform's nearest Gemeinde, its slug read as the named
			// statement reads it.
			platform := rowsOf(`select n.admin_code, n.name, n.lat, n.lon, n.metres, 'bkg_gvisys', (select s.slug from place_slugs s where s.ags = n.admin_code) from (
  select g.name, g.admin_code, g.population,
         st_y(g.geom::geometry) as lat, st_x(g.geom::geometry) as lon,
         st_distance(g.geom, st_point($1, $2)::geography) as metres
    from gazetteer_places g
   where g.closed_at is null and g.source_id = 'bkg_gvisys' and g.kind = 'city' and g.admin_code ~ '^[0-9]{8}$' and g.geom is not null
     and coalesce(g.population, 0) >= 0
     and st_dwithin(g.geom, st_point($1, $2)::geography, $3::double precision)
   order by g.geom <-> st_point($1, $2)::geography
   limit 1) n`, at.Lon, at.Lat, m)
			own := rowsOf(sqlOf["api_location_border_gemeinde"], at.Lon, at.Lat, m, all)
			if !reflect.DeepEqual(own, platform) {
				t.Errorf("Gemeinde at %v within %v: %v, the platform %v", at, m, own, platform)
			}
			candidates := rowsOf(`select p.road, p.name, st_y(p.geom::geometry) as lat, st_x(p.geom::geometry) as lon,
       st_distance(p.geom, st_point($1::float8, $2::float8)::geography) as metres
  from (select t.road_number road, t.lcd, t.name, t.geom from tmc_locations t
        where t.cid = 58 and t.tabcd = 1 and t.road_number ~ '^A[1-9][0-9]{0,2}$') p
 where st_dwithin(p.geom, st_point($1::float8, $2::float8)::geography, $3::float8)
 order by metres, p.road, p.lcd
 limit $4::int`, at.Lon, at.Lat, m, 600)
			if own := rowsOf(sqlOf["api_border_candidates"], at.Lon, at.Lat, m, 600, all); !reflect.DeepEqual(own, candidates) {
				t.Errorf("candidates at %v within %v: %v, the platform %v", at, m, own, candidates)
			}
			lons, lats := []float64{}, []float64{}
			for _, c := range candidates {
				lats, lons = append(lats, c[2].(float64)), append(lons, c[3].(float64))
			}
			for _, line := range []float64{500, 2000} {
				platform := rowsOf(`select c.i::int
  from unnest($1::float8[], $2::float8[]) with ordinality as c(lon, lat, i)
 where exists (select 1 from osm_boundary_de)
   and exists (
         select 1
           from (select 0::float8 as m, 0::float8 as az
                 union all select $3::float8 / 2, k * 45.0 from generate_series(0, 7) k
                 union all select $3::float8, k * 22.5 from generate_series(0, 15) k) s
          where not exists (
                  select 1 from osm_boundary_de b
                   where st_covers(b.geom, st_project(st_point(c.lon, c.lat, 4326)::geography, s.m, radians(s.az))::geometry)))
 order by c.i`, lons, lats, line)
				own := [][]any{}
				for _, r := range rowsOf(sqlOf["api_near_national_border"], lons, lats, line, all) {
					own = append(own, r[:1])
				}
				if !reflect.DeepEqual(own, platform) {
					t.Errorf("near the line at %v within %v, %v: %v, the platform %v", at, m, line, own, platform)
				}
				compared += len(platform)
			}
		}
	}
	// The cases hold crossings and Gemeinden, not only empty answers.
	if compared == 0 {
		t.Fatal("no case judged a point near the line")
	}
	t.Logf("compared %d points near the line", compared)
}
