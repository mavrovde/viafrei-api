//go:build integration

package store_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// The junctions near a position are OpenStreetMap's nodes, rest areas left
// out and same-named ones folded, each on the road the LCL places it on;
// with no node, the gazetteer's junction points; with neither, none.
func TestJunctionsNearArePlacedOnTheirMotorway(t *testing.T) {
	pt := func(lon, lat string) string {
		return "st_setsrid(st_makepoint(" + lon + ", " + lat + "), 4326)::geography"
	}
	st, _ := private(t,
		`delete from public.osm_pois where category_value = 'motorway_junction'`,
		`delete from public.gazetteer_places where kind = 'junction'`,
		`insert into public.osm_pois (osm_type, osm_id, name, name_norm, category, category_value, geom, source_id, extract_date, first_seen_at, last_seen_at)
		 values ('node', 990001, 'Kreuz Nürnberg-Hafen', 'x', 'highway', 'motorway_junction', `+pt("11.0400", "49.4000")+`, 'osm', current_date, now(), now()),
		        ('node', 990002, 'Kreuz Nürnberg-Hafen', 'x', 'highway', 'motorway_junction', `+pt("11.0420", "49.4010")+`, 'osm', current_date, now(), now()),
		        ('node', 990003, 'Rastplatz Hammerbach', 'x', 'highway', 'motorway_junction', `+pt("11.0410", "49.4000")+`, 'osm', current_date, now(), now()),
		        ('node', 990004, 'Joachimsplatz', 'x', 'highway', 'motorway_junction', `+pt("11.0800", "49.4000")+`, 'osm', current_date, now(), now())`,
		`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, name, junction_no, geom)
		 values (58, 1, 990001, '22.0', 'P', 1, 3, 'A73', 'Nürnberg-Hafen', '58', vf_test.point(st_setsrid(st_makepoint(11.0405, 49.4002), 4326))),
		        (58, 1, 990002, '22.0', 'P', 1, 3, 'A6', 'Nürnberg-Süd', '57', vf_test.point(st_setsrid(st_makepoint(11.0401, 49.4001), 4326)))`,
		`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, road, geom)
		 values ('junction', 'Feucht (A9)', 'feucht a9', 'autobahn', 'j-990001', 'A9', `+pt("12.0000", "49.4000")+`)`)
	fams := every(t)
	js, err := st.Junctions(bounded(t), places.NearbyQuery{At: geo.Point{Lat: 49.4, Lon: 11.04}, RadiusM: 5000, Limit: 3}, fams)
	if err != nil || js.From != places.JunctionsFromOSM || len(js.Rows) != 2 || *js.Rows[0].Name != "Kreuz Nürnberg-Hafen" ||
		js.Rows[0].Road == nil || *js.Rows[0].Road != "A73" || js.Rows[0].RoadBy != "bast_lcl" || js.Rows[0].Family != "osm" ||
		js.Rows[0].Number == nil || *js.Rows[0].Number != "58" || *js.Rows[1].Name != "Joachimsplatz" || js.Rows[1].Road != nil || js.Rows[1].Number != nil || js.Rows[1].RoadBy != "" {
		t.Fatalf("osm: %+v %v", js, err)
	}
	js, err = st.Junctions(bounded(t), places.NearbyQuery{At: geo.Point{Lat: 49.4, Lon: 12.0}, RadiusM: 5000, Limit: 3}, fams)
	if err != nil || js.From != places.JunctionsFromGazetteer || len(js.Rows) != 1 || js.Rows[0].Road == nil || *js.Rows[0].Road != "A9" || js.Rows[0].Family != "autobahn" {
		t.Errorf("gazetteer: %+v %v", js, err)
	}
	// A location names the nearest one, on its road, with the number the LCL
	// gives it there.
	if l, err := st.Location(bounded(t), places.LocationQuery{At: geo.Point{Lat: 49.4, Lon: 11.0399}}, fams); err != nil || l.Junction == nil ||
		*l.Junction.Name != "Kreuz Nürnberg-Hafen" || l.JunctionFrom != places.JunctionsFromOSM || l.Junction.Road == nil || *l.Junction.Road != "A73" || l.Junction.Number == nil || *l.Junction.Number != "58" {
		t.Errorf("location: %+v %v", l.Junction, err)
	}
	js, err = st.Junctions(bounded(t), places.NearbyQuery{At: geo.Point{Lat: 54.9, Lon: 5.0}, RadiusM: 5000, Limit: 3}, fams)
	if err != nil || js.From != places.JunctionsFromOSM || len(js.Rows) != 0 {
		t.Errorf("none: %+v %v", js, err)
	}
}

// The motorways nearest a position are named by their nearest junction of
// the location code list, one a motorway, nearest first, with no radius;
// none without the list among the families.
func TestNearestMotorwaysAreNamedByTheirNearestJunction(t *testing.T) {
	st, _ := private(t,
		`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, name, junction_no, geom)
		 values (58, 1, 990011, '22.0', 'P', 1, 3, 'A73', 'Nürnberg-Hafen', '58', vf_test.point(st_setsrid(st_makepoint(11.0405, 49.4002), 4326))),
		        (58, 1, 990012, '22.0', 'P', 1, 3, 'A73', 'Nürnberg-Zollhaus', '59', vf_test.point(st_setsrid(st_makepoint(11.0605, 49.4102), 4326))),
		        (58, 1, 990013, '22.0', 'P', 1, 1, 'A6', 'Kreuz Nürnberg-Süd', null, vf_test.point(st_setsrid(st_makepoint(11.1401, 49.4001), 4326))),
		        (58, 1, 990014, '22.0', 'P', 3, 1, 'A9', 'Parkplatz', null, vf_test.point(st_setsrid(st_makepoint(11.0400, 49.4000), 4326)))`)
	at := geo.Point{Lat: 49.4, Lon: 11.04}
	ms, err := st.NearestMotorways(bounded(t), at, 6, every(t))
	if err != nil || len(ms) < 2 || ms[0].Road != "A73" || ms[0].Code != 990011 || ms[0].Number == nil || *ms[0].Number != "58" ||
		ms[0].Name == nil || *ms[0].Name != "Nürnberg-Hafen" || ms[0].DistanceM > 100 || ms[1].Road != "A6" || ms[1].Number != nil {
		t.Fatalf("near: %+v %v", ms, err)
	}
	for i, m := range ms {
		if m.Road == "A9" || (i > 0 && m.DistanceM < ms[i-1].DistanceM) || slices.ContainsFunc(ms[:i], func(o roads.NearestMotorway) bool { return o.Road == m.Road }) {
			t.Errorf("row %d: %+v", i, m)
		}
	}
	if ms, err = st.NearestMotorways(bounded(t), at, 1, every(t)); err != nil || len(ms) != 1 {
		t.Errorf("one: %+v %v", ms, err)
	}
	if ms, err = st.NearestMotorways(bounded(t), at, 6, []string{"osm"}); err != nil || ms == nil || len(ms) != 0 {
		t.Errorf("without the list: %+v %v", ms, err)
	}
}

// A junction is found by the other form of its name through the index of the
// names: one of no family asked, a closed one and another kind of place are
// none, and a name of none is no error.
func TestAJunctionIsFoundByEitherFormOfItsName(t *testing.T) {
	req.Covers(t, "FR-PLACE-002")
	row := func(id, name, norm, kind, closed, lat string) string {
		return `insert into public.osm_pois (osm_type, osm_id, name, name_norm, category, category_value, geom, source_id, extract_date, first_seen_at, last_seen_at, closed_at)
		 values ('node', ` + id + `, '` + name + `', '` + norm + `', '` + strings.Split(kind, "=")[0] + `', '` + strings.Split(kind, "=")[1] + `',
		         st_setsrid(st_makepoint(11.04, ` + lat + `), 4326)::geography, 'osm', current_date, now(), now(), ` + closed + `)`
	}
	st, _ := private(t, `delete from public.osm_pois where category_value = 'motorway_junction'`,
		row("990011", "Kreuz Alsdorf", "kreuz alsdorf", "highway=motorway_junction", "null", "49.1"),
		row("990012", "Neustädter Dreieck", "neustadter dreieck", "highway=motorway_junction", "null", "49.2"),
		row("990013", "Kreuz Lindern", "kreuz lindern", "highway=motorway_junction", "now()", "49.3"),
		row("990014", "Kreuz Oberach", "kreuz oberach", "shop=kiosk", "null", "49.4"))
	resolve := func(q string, fams ...string) places.Resolution {
		t.Helper()
		r, err := places.Resolve(bounded(t), st.ResolveReads(fams), q, "de")
		if err != nil {
			t.Fatal(q, err)
		}
		return r
	}
	for q, lat := range map[string]float64{"Alsdorfer Kreuz": 49.1, "AD Neustadt": 49.2} {
		if r := resolve(q, "osm", "bast_lcl"); r.Kind != places.ResolvedPoint || r.Lat != lat || r.PlaceKind != "junction" {
			t.Errorf("%s: %+v", q, r)
		}
		if r := resolve(q, "bast_lcl"); r.PlaceKind == "junction" {
			t.Errorf("%s without the source: %+v", q, r)
		}
	}
	for _, q := range []string{"Linderner Kreuz", "Oberacher Kreuz"} {
		if r := resolve(q, "osm"); r.PlaceKind == "junction" {
			t.Errorf("%s: %+v", q, r)
		}
	}
}

// A stop is found with its town behind its name, as a register of the families
// asked holds it; a closed one and another kind of place are none.
func TestAStopIsFoundWithItsTownBehind(t *testing.T) {
	req.Covers(t, "FR-PLACE-002")
	row := func(id, kind, name, norm, closed, lat string) string {
		return `insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom, closed_at)
		 values ('` + kind + `', '` + name + `', '` + norm + `', 'delfi_zhv', '` + id + `', '09999000', st_setsrid(st_makepoint(11.04, ` + lat + `), 4326)::geography, ` + closed + `)`
	}
	st, pdb := private(t, row("t1", "stop", "Alsdorf Fischmarkt", "alsdorf fischmarkt", "null", "49.1"),
		row("t2", "stop", "Alsdorf Kornmarkt", "alsdorf kornmarkt", "now()", "49.2"),
		row("t3", "island", "Alsdorf Holzmarkt", "alsdorf holzmarkt", "null", "49.3"))
	resolve := func(q string, fams ...string) places.Resolution {
		t.Helper()
		r, err := places.Resolve(bounded(t), st.ResolveReads(fams), q, "de")
		if err != nil {
			t.Fatal(q, err)
		}
		return r
	}
	if r := resolve("Fischmarkt Alsdorf", "delfi_zhv"); r.Kind != places.ResolvedPoint || r.Lat != 49.1 || r.PlaceKind != "stop" {
		t.Errorf("turned round: %+v", r)
	}
	for q, fam := range map[string]string{"Fischmarkt Alsdorf": "bkg_gvisys", "Kornmarkt Alsdorf": "delfi_zhv", "Holzmarkt Alsdorf": "delfi_zhv"} {
		if r := resolve(q, fam); r.PlaceKind == "stop" {
			t.Errorf("%s of %s: %+v", q, fam, r)
		}
	}
	fst, f := faultyOn(t, pdb.ReaderURL)
	failEach(t, fst, f, "StopOfNames", func(ctx context.Context, s *store.Store) error {
		_, err := s.ResolveReads([]string{"delfi_zhv"}).StopOfNames(ctx, []string{"alsdorf fischmarkt"})
		return err
	})
}
