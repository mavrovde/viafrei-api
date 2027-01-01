//go:build integration

package store_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/placefacts"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// namelessAt is a point no fixture row is near.
var namelessAt = geo.Point{Lat: 73.5, Lon: -22.5}

// namelessSeed: places without a name of their own, each step 11 m farther
// north: known by operator, by brand, by both alike, by neither with a street
// and without one, with the operator withheld and run privately; a toilet
// without a name nearer than a named one; a post office without a name beside a
// parcel shop; a named place whose operator is withheld; filling stations, one
// a gas dealer, inside a boundary; an address point beside them; and motorway junctions, the
// nearer node of one without a name, the other without any.
var namelessSeed = []string{
	`insert into public.osm_pois (osm_type, osm_id, name, name_norm, operator, brand, category, category_value, street, house_number, facts, geom, source_id, extract_date, place, place_norm)
	 select 'node', 9700 + n, v.name, lower(v.name), v.operator, v.brand, 'amenity', v.kind, v.street, v.no, v.facts::jsonb, st_setsrid(st_makepoint(-22.5, 73.5 + n * 0.0001), 4326)::geography, 'osm', '2026-12-30', 'Leerort', 'leerort'
	   from (values (1, null, 'Sparkasse Leerort', null, 'atm', null, null, '{}'), (2, null, null, 'Geldbank', 'atm', null, null, '{}'),
	                (3, null, 'Volksbank', 'Volksbank', 'atm', null, null, '{}'), (4, null, null, null, 'atm', 'Markt', '3', '{}'),
	                (5, null, null, null, 'atm', null, null, '{}'), (6, null, null, null, 'atm', null, null, '{"operator_withheld": "yes"}'),
	                (7, null, null, null, 'atm', null, null, '{"operator_private": "yes"}'),
	                (11, null, null, null, 'toilets', null, null, '{}'), (12, 'WC am Markt', null, null, 'toilets', null, null, '{}'),
	                (21, null, 'Post', null, 'post_office', null, null, '{}'), (22, 'DHL Hermes Shop', null, null, 'post_office', null, null, '{}'),
	                (23, 'Praxis am Markt', null, null, 'doctors', null, null, '{"operator_withheld": "yes"}'),
	                (31, null, null, 'Freie Tanke', 'fuel', null, null, '{}'), (32, null, 'Nordgas', null, 'fuel', null, null, '{}'), (33, 'Propan Mitte', null, null, 'fuel', null, null, '{}'),
	                (41, null, 'Sparkasse KölnBonn', null, 'bank', null, null, '{}'), (42, null, 'H&M Hennes', null, 'vending_machine', null, null, '{}'),
	                (43, null, null, 'Bäckerei Österle', 'vending_machine', null, null, '{}'), (44, null, null, 'H&M', 'vending_machine', null, null, '{}'),
	                (45, null, 'Lidl-Markt', null, 'vending_machine', null, null, '{}'),
	                (46, null, 'Erika Beispiel', null, 'vending_machine', null, null, '{"operator_withheld": "yes"}'),
	                (47, 'Praxis Beispielweg', 'Erika Beispiel', null, 'vending_machine', null, null, '{"operator_private": "yes"}')
	        ) v(n, name, operator, brand, kind, street, no, facts)`,
	`insert into public.osm_pois (osm_type, osm_id, name, name_norm, category, category_value, geom, source_id, extract_date) values
	   ('node', 9791, null, null, 'highway', 'motorway_junction', st_setsrid(st_makepoint(-22.5, 73.5), 4326)::geography, 'osm', '2026-12-30'),
	   ('node', 9792, 'Leerort-Mitte', 'leerort mitte', 'highway', 'motorway_junction', st_setsrid(st_makepoint(-22.5, 73.503), 4326)::geography, 'osm', '2026-12-30'),
	   ('node', 9793, null, null, 'highway', 'motorway_junction', st_setsrid(st_makepoint(-22.5, 73.53), 4326)::geography, 'osm', '2026-12-30')`,
	`insert into public.osm_boundary_de (land, osm_id, osm_version, part, geom, extract_date)
	 values ('bremen', 990002, 1, 1, st_buffer(st_setsrid(st_makepoint(-22.5, 73.5), 4326), 0.2), current_date)`,
	`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, name, junction_no, geom)
	 values (58, 1, 997001, '22.0', 'P', 1, 3, 'A99', 'Leerort', '12', vf_test.point(st_setsrid(st_makepoint(-22.5, 73.5015), 4326))),
	        (58, 1, 997002, '22.0', 'P', 1, 3, 'A99', 'Nordleer', '13', vf_test.point(st_setsrid(st_makepoint(-22.5, 73.5301), 4326)))`,
	`insert into public.osm_addresses (osm_type, osm_id, street, street_norm, house_number, house_number_norm, place, place_norm, geom, source_id, extract_date)
	 values ('node', 9790, 'Lindenufer', 'lindenufer', '1', '1', 'Leerort', 'leerort', st_setsrid(st_makepoint(-22.5, 73.5005), 4326)::geography, 'osm', '2026-12-30')`,
}

// tellsOf is what tells a place: its name, operator, brand, street and the street
// near it, "-" for each it has not.
func tellsOf(said ...*string) string {
	out := ""
	for i, s := range said {
		if i > 0 {
			out += "|"
		}
		if s == nil {
			out += "-"
		} else {
			out += *s
		}
	}
	return out
}

// TestPlacesWithoutANameAreShown (owner decision 2026-12-31): every list shows
// a place without a name of its own, in its turn and with the empty name, and
// says what else tells it.
func TestPlacesWithoutANameAreShown(t *testing.T) {
	store.UnknownToThePlatform(t)
	req.Covers(t, "FR-PLACE-001")
	st, _ := private(t, namelessSeed...)
	osm := []string{"osm"}
	t.Run("the needs", func(t *testing.T) {
		got, err := st.NeedPlaces(bounded(t), places.NearbyQuery{At: namelessAt, Needs: []string{"money", "toilets", "health"}}, osm)
		if err != nil {
			t.Fatal(err)
		}
		var money, marks []string
		for _, p := range got["money"].Places {
			money = append(money, tellsOf(p.Name, p.Operator, p.Brand, p.Street, p.NearStreet))
			marks = append(marks, p.Facts.OperatorMark())
		}
		want := []string{"-|Sparkasse Leerort|-|-|Lindenufer", "-|-|Geldbank|-|Lindenufer", "-|Volksbank|Volksbank|-|Lindenufer", "-|-|-|Markt|-",
			"-|-|-|-|Lindenufer", "-|-|-|-|Lindenufer", "-|-|-|-|Lindenufer", "-|Post|-|-|-"}
		if want = want[:min(len(want), places.NeedRows)]; !slices.Equal(money, want) || got["money"].Total != 9 {
			t.Errorf("money, %d in all: %q", got["money"].Total, money)
		}
		if wantMarks := []string{"", "", "", "", "", placefacts.OperatorWithheld, placefacts.OperatorPrivate, "", ""}; !slices.Equal(marks, wantMarks[:len(want)]) {
			t.Errorf("marks %q", marks)
		}
		if ps := got["toilets"].Places; len(ps) != 2 || ps[0].Name != nil || ps[1].Name == nil || got["toilets"].Total != 2 {
			t.Errorf("toilets %+v", ps)
		}
		if ps := got["health"].Places; len(ps) != 1 || *ps[0].Name != "Praxis am Markt" || ps[0].Facts.OperatorMark() != placefacts.OperatorWithheld || ps[0].NearStreet != nil {
			t.Errorf("health %+v", ps)
		}
	})
	t.Run("beside a car park", func(t *testing.T) {
		r, err := st.ParkingAround(bounded(t), parking.AroundQuery{At: namelessAt, Now: time.Now(), Sites: []geo.Point{namelessAt}, Radii: []float64{500}, OSMFamilies: osm})
		if err != nil {
			t.Fatal(err)
		}
		if got := parking.NearbyOf(r.Nearby, 1, parking.Stated{}); len(got) != 1 || got[0].Amenity != "toilet" || got[0].Name != nil || got[0].Metres > 130 {
			t.Errorf("the nearest toilet %+v", got)
		}
	})
	t.Run("filling stations", func(t *testing.T) {
		got, err := st.OSMFuelNear(bounded(t), energy.FuelQuery{At: namelessAt, RadiusM: 5000}, osm, 5)
		if err != nil || len(got) != 2 || got[0].Name != nil || *got[0].Brand != "Freie Tanke" || got[1].Name != nil || *got[1].Operator != "Nordgas" {
			t.Errorf("fuel %+v %v", got, err)
		}
	})
	t.Run("junctions", func(t *testing.T) {
		js, err := st.Junctions(bounded(t), places.NearbyQuery{At: namelessAt, RadiusM: 5000, Limit: 3}, every(t))
		if err != nil || len(js.Rows) != 2 || js.Rows[0].Name == nil || *js.Rows[0].Name != "Leerort-Mitte" || js.Rows[0].Number == nil || *js.Rows[0].Number != "12" ||
			js.Rows[1].Name != nil || js.Rows[1].Road == nil || *js.Rows[1].Road != "A99" || js.Rows[1].Number == nil || *js.Rows[1].Number != "13" {
			t.Errorf("junctions %+v %v", js, err)
		}
		l, err := st.Location(bounded(t), places.LocationQuery{At: geo.Point{Lat: 73.5301, Lon: -22.5}}, every(t))
		if err != nil || l.Junction == nil || l.Junction.Name != nil || l.Junction.Number == nil || *l.Junction.Number != "13" {
			t.Errorf("location %+v %v", l.Junction, err)
		}
	})
}

// TestAPlaceIsFoundByItsOperator: in a town and within 5 km of a point, each
// place once, whichever of its texts holds the words; farther off and anywhere
// by its name and brand alone, until an index holds the operators.
func TestAPlaceIsFoundByItsOperator(t *testing.T) {
	store.UnknownToThePlatform(t)
	req.Covers(t, "FR-PLACE-001")
	st, _ := private(t, namelessSeed...)
	far := geo.Point{Lat: 73.45, Lon: -22.5}
	for what, c := range map[string]struct {
		q    places.PoiQuery
		want []string
	}{
		"operator in the town":     {places.PoiQuery{Name: "Sparkasse Leerort", In: "Leerort"}, []string{"osm:node9701"}},
		"operator near":            {places.PoiQuery{Name: "Sparkasse", At: &namelessAt, RadiusM: 20_000}, []string{"osm:node9701", "osm:node9741"}},
		"an operator's umlaut":     {places.PoiQuery{Name: "Sparkasse KölnBonn", In: "Leerort"}, []string{"osm:node9741"}},
		"and near":                 {places.PoiQuery{Name: "Sparkasse KölnBonn", At: &namelessAt, RadiusM: 5000}, []string{"osm:node9741"}},
		"a brand's umlaut":         {places.PoiQuery{Name: "Bäckerei", In: "Leerort"}, []string{"osm:node9743"}},
		"anywhere":                 {places.PoiQuery{Name: "Bäckerei Österle"}, []string{"osm:node9743"}},
		"a sign, in the town":      {places.PoiQuery{Name: "H&M", In: "Leerort"}, []string{"osm:node9742", "osm:node9744"}},
		"a sign, near":             {places.PoiQuery{Name: "H&M", At: &namelessAt, RadiusM: 5000}, []string{"osm:node9742", "osm:node9744"}},
		"a sign, anywhere":         {places.PoiQuery{Name: "H&M"}, []string{"osm:node9744"}},
		"a hyphen":                 {places.PoiQuery{Name: "Lidl-Markt", In: "Leerort"}, []string{"osm:node9745"}},
		"a hyphen asked as space":  {places.PoiQuery{Name: "lidl markt", At: &namelessAt, RadiusM: 5000}, []string{"osm:node9745"}},
		"a pattern is no name":     {places.PoiQuery{Name: "Geld%bank", In: "Leerort"}, nil},
		"an operator not shown":    {places.PoiQuery{Name: "Erika Beispiel", In: "Leerort"}, nil},
		"nor near":                 {places.PoiQuery{Name: "Erika Beispiel", At: &namelessAt, RadiusM: 5000}, nil},
		"operator and brand, once": {places.PoiQuery{Name: "Volksbank", At: &namelessAt, RadiusM: 5000}, []string{"osm:node9703"}},
		"brand beyond 5 km":        {places.PoiQuery{Name: "Geldbank", At: &far, RadiusM: 20_000}, []string{"osm:node9702"}},
		"no operator beyond 5 km":  {places.PoiQuery{Name: "Sparkasse", At: &far, RadiusM: 20_000}, nil},
		"no operator within 100 m": {places.PoiQuery{Name: "Nordgas", At: &namelessAt, RadiusM: 100}, nil},
		"two letters, in the town": {places.PoiQuery{Name: "Po", In: "Leerort"}, []string{"osm:node9721"}},
	} {
		got, err := st.Pois(bounded(t), c.q, []string{"osm"})
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		var ids []string
		for _, p := range got {
			if p.Operator != nil && strings.Contains(*p.Operator, "Erika") || strings.Contains(what, "not shown") || strings.Contains(what, "nor near") {
				t.Errorf("%s: %+v", what, p)
			}
			if p.Name == nil {
				ids = append(ids, p.ID)
			}
		}
		if !slices.Equal(ids, c.want) {
			t.Errorf("%s: %q, want %q", what, ids, c.want)
		}
	}
}

// TestTheResolverReadsAPlaceWithoutAName: found by its brand or its kind, such a
// place comes with why nobody is named, where that is known.
func TestTheResolverReadsAPlaceWithoutAName(t *testing.T) {
	req.Covers(t, "FR-PLACE-001")
	st, _ := private(t, namelessSeed...)
	read := func(r places.PoiRead) map[string]places.PoiHit {
		t.Helper()
		hits, err := st.ResolveReads([]string{"osm"}).PoiRows(bounded(t), r)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]places.PoiHit{}
		for _, h := range hits {
			out[h.ID] = h
		}
		return out
	}
	byKind := read(places.PoiRead{Statement: places.PoiCategoryByPlace, Args: []any{"geldautomat", "Geldautomat", "leerort", "leerort", []string{"amenity"}, []string{"atm"}, 20, []string(nil), (*string)(nil)}})
	withheld, private := 0, 0
	for _, h := range byKind {
		if h.Name != nil || h.CategoryValue != "atm" {
			t.Errorf("hit %+v", h)
		}
		switch h.Mark {
		case placefacts.OperatorWithheld:
			withheld++
		case placefacts.OperatorPrivate:
			private++
		}
	}
	if len(byKind) != 7 || withheld != 1 || private != 1 {
		t.Errorf("%d cash machines, %d withheld, %d private", len(byKind), withheld, private)
	}
}

// TestAnOperatorNotShownIsInNoAnswer: what stands in the column beside the mark
// that no operator is shown leaves the store by none of its reads.
func TestAnOperatorNotShownIsInNoAnswer(t *testing.T) {
	store.UnknownToThePlatform(t)
	req.Covers(t, "FR-PLACE-001")
	st, _ := private(t, append(slices.Clone(namelessSeed),
		`insert into public.osm_pois (osm_type, osm_id, name, name_norm, operator, category, category_value, facts, geom, source_id, extract_date, place, place_norm)
		 select 'node', 9800 + n, null, null, 'Erika Beispiel', 'amenity', k, '{"operator_withheld": "yes"}', st_setsrid(st_makepoint(-22.49, 73.5 + n * 0.00001), 4326)::geography, 'osm', '2026-12-30', 'Leerort', 'leerort'
		   from unnest(array['atm', 'toilets', 'fuel', 'parking']) with ordinality u(k, n)`)...)
	osm, at := []string{"osm"}, geo.Point{Lat: 73.5, Lon: -22.49}
	said := func(what string, n int, err error, operators ...*string) {
		t.Helper()
		if err != nil || n == 0 {
			t.Errorf("%s: %d places, %v", what, n, err)
		}
		for _, o := range operators {
			if o != nil && *o == "Erika Beispiel" {
				t.Errorf("%s states the operator", what)
			}
		}
	}
	needs, err := st.NeedPlaces(bounded(t), places.NearbyQuery{At: at, Needs: []string{"money"}}, osm)
	said("the needs", len(needs["money"].Places), err, needs["money"].Places[0].Operator)
	fuel, err := st.OSMFuelNear(bounded(t), energy.FuelQuery{At: at, RadiusM: 500}, osm, 5)
	said("filling stations", len(fuel), err, fuel[0].Operator)
	r, err := st.ParkingAround(bounded(t), parking.AroundQuery{At: at, Now: time.Now(), Sites: []geo.Point{at}, Radii: []float64{100}, OSMFamilies: osm})
	near := parking.NearbyOf(r.Nearby, 1, parking.Stated{})
	said("beside a car park", len(near), err, near[0].Operator)
	hits, err := st.ResolveReads(osm).PoiRows(bounded(t), places.PoiRead{Statement: places.PoiCategoryByPlace, Args: []any{"geldautomat", "Geldautomat", "leerort", "leerort", []string{"amenity"}, []string{"atm"}, 50, []string(nil), (*string)(nil)}})
	for _, h := range hits {
		said("the resolver", len(hits), err, h.Operator)
	}
	key := int64(0)
	for _, h := range hits {
		if h.Mark == placefacts.OperatorWithheld {
			key = max(key, h.Key())
		}
	}
	p, err := st.Poi(bounded(t), key, osm)
	said("the place itself", 1, err, p.Operator)
}

// TestAFaultInWhatTellsAnUnnamedPlaceFailsTheRead: the street near a place
// without a name, the road of a node without one and why no operator is shown are
// reads behind the list's, and each that fails fails the answer.
func TestAFaultInWhatTellsAnUnnamedPlaceFailsTheRead(t *testing.T) {
	req.Covers(t, "FR-PLACE-001")
	_, cp := private(t, namelessSeed...)
	st, f := faultyOn(t, cp.ReaderURL)
	osm := []string{"osm"}
	for name, call := range map[string]func(context.Context, *store.Store) error{
		"NeedPlaces": func(ctx context.Context, s *store.Store) error {
			_, err := s.NeedPlaces(ctx, places.NearbyQuery{At: namelessAt, Needs: []string{"money"}}, osm)
			return err
		},
		"OSMFuelNear": func(ctx context.Context, s *store.Store) error {
			_, err := s.OSMFuelNear(ctx, energy.FuelQuery{At: namelessAt, RadiusM: 1000}, osm, 5)
			return err
		},
		"Junctions": func(ctx context.Context, s *store.Store) error {
			_, err := s.Junctions(ctx, places.NearbyQuery{At: namelessAt, RadiusM: 5000, Limit: 5}, osm)
			return err
		},
		"PoiRows": func(ctx context.Context, s *store.Store) error {
			_, err := s.ResolveReads(osm).PoiRows(ctx, places.PoiRead{Statement: places.PoiCategoryByPlace, Args: []any{"geldautomat", "Geldautomat", "leerort", "leerort", []string{"amenity"}, []string{"atm"}, 20, []string(nil), (*string)(nil)}})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) { failEach(t, st, f, name, call) })
	}
}
