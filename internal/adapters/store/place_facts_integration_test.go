//go:build integration

package store_test

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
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
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// factsAt is a point no fixture row is near.
var factsAt = geo.Point{Lat: 71.5, Lon: -31}

// fuelAt is a point in Germany, where alone such a station is listed, with none
// whose price is held near it.
var fuelAt = geo.Point{Lat: 48.21, Lon: 10.31}

// factsSeed: a bakery, a filling station and a car park of the bakery's name
// that state everything; car parks without a name, two of them spaces along the
// street of the addresses and one a yard farther off than those; and a row that
// states nothing, as every row before its Land is read anew.
var factsSeed = []string{
	`insert into public.osm_pois (osm_type, osm_id, name, name_norm, category, category_value, geom, source_id, extract_date, land, street, house_number, access,
	   opening_hours, phone, website, wheelchair, fee, price_text, payment, facts_stated_on, facts) values
	   ('node', 9401, 'Markt', 'markt', 'shop', 'bakery', 'SRID=4326;POINT(-31 71.5001)', 'osm', '2026-12-01', 'berlin', 'Hangweg', '1', null,
	    'Mo-Sa 06:00-18:00; PH off', '+49 30 5550100', 'https://example.org/', 'limited', null, null, '{"cash": "yes", "cards": "no"}', '2026-05-01', '{"organic": "yes"}'),
	   ('node', 9402, 'Tank Ost', 'tank ost', 'amenity', 'fuel', 'SRID=4326;POINT(10.31 48.21)', 'osm', '2026-12-01', 'berlin', null, null, null,
	    '24/7', '+49 30 5550101', null, null, null, null, null, null, '{"car_wash": "yes"}'),
	   ('way', 9403, 'Markt', 'markt', 'amenity', 'parking', 'SRID=4326;POINT(-31 71.50011)', 'osm', '2026-12-01', 'berlin', 'Hangweg', '1', 'customers',
	    '24/7', null, null, null, 'yes', '2 € je Stunde', null, null, '{"parking": "surface", "capacity": 40, "max_stay_min": 90, "max_height_cm": 210}'),
	   ('way', 9404, null, null, 'amenity', 'parking', 'SRID=4326;POINT(-31 71.50001)', 'osm', '2026-12-01', 'berlin', null, null, null,
	    null, null, null, null, null, null, null, null, '{"parking": "street_side"}'),
	   ('way', 9405, null, null, 'amenity', 'parking', 'SRID=4326;POINT(-31 71.50002)', 'osm', '2026-12-01', 'berlin', null, null, null,
	    null, null, null, null, null, null, null, null, '{"parking": "lane"}'),
	   ('way', 9406, null, null, 'amenity', 'parking', 'SRID=4326;POINT(-31 71.503)', 'osm', '2026-12-01', 'berlin', null, null, 'private',
	    null, null, null, null, null, null, null, null, '{"parking": "surface"}'),
	   ('way', 9407, null, null, 'amenity', 'parking', 'SRID=4326;POINT(-31 71.5025)', 'osm', '2026-12-01', null, null, null, null,
	    null, null, null, null, null, null, null, null, null)`,
	`insert into public.osm_boundary_de (land, osm_id, osm_version, part, geom, extract_date)
	 values ('bremen', 990001, 1, 1, st_buffer('SRID=4326;POINT(10.31 48.21)'::geometry, 0.1), '2026-12-01')`,
	`insert into public.osm_addresses (osm_type, osm_id, street, house_number, street_norm, house_number_norm, postcode, place, place_norm, geom, extract_date) values
	   ('node', 9411, 'Hangweg', '1', 'hangweg', '1', '99997', 'Seeort', 'seeort', 'SRID=4326;POINT(-31 71.50005)', '2026-12-01'),
	   ('node', 9412, 'Talweg', '1', 'talweg', '1', '99997', 'Seeort', 'seeort', 'SRID=4326;POINT(-31 71.5012)', '2026-12-01')`,
}

// told is what a place states, in one line.
func told(t *testing.T, f placefacts.Facts) string {
	t.Helper()
	parts := map[string]any{"phone": f.Phone, "website": f.Website, "wheelchair": f.Wheelchair, "spaces": f.Spaces, "more": f.More}
	if f.Hours != nil {
		parts["hours"], parts["land"] = f.Hours.Text, f.Hours.Land
	}
	if f.Fee != nil {
		parts["fee"] = f.Fee.Text
	}
	if f.StatedOn != nil {
		parts["on"] = f.StatedOn.Format(time.DateOnly)
	}
	for k, v := range parts {
		if raw, _ := json.Marshal(v); string(raw) == "null" {
			delete(parts, k)
		}
	}
	b, err := json.Marshal(parts)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const (
	bakeryTold = `{"hours":"Mo-Sa 06:00-18:00; PH off","land":"11","more":{"organic":"yes"},"on":"2026-05-01","phone":"+49 30 5550100","website":"https://example.org/","wheelchair":"limited"}`
	yardTold   = `{"fee":"2 € je Stunde","hours":"24/7","land":"11","more":{"parking":"surface"},"spaces":40}`
	tankTold   = `{"hours":"24/7","land":"11","more":{"car_wash":"yes"},"phone":"+49 30 5550101"}`
)

// TestEveryReadOfAPlaceReadsItsFacts: whatever statement found it, a place of
// OpenStreetMap is given with what its row states, in the Land it lies in; a row
// of empty columns states nothing.
func TestEveryReadOfAPlaceReadsItsFacts(t *testing.T) {
	req.Covers(t, "ENV-040", "FR-PARK-002")
	st, pdb := private(t, factsSeed...)
	fams := []string{"osm"}
	t.Run("places of interest", func(t *testing.T) {
		got, err := st.Pois(bounded(t), places.PoiQuery{Name: "markt", At: &factsAt, RadiusM: 1000, Limit: 10}, fams)
		if err != nil || len(got) != 2 {
			t.Fatalf("%+v %v", got, err)
		}
		keys := []int64{got[0].Key, got[1].Key, 1 << 60}
		byKey, err := st.PoisByKey(bounded(t), keys, fams)
		if err != nil || len(byKey) != 2 {
			t.Fatalf("by key %+v %v", byKey, err)
		}
		for _, p := range got {
			want := bakeryTold
			if p.Rule != nil {
				want = yardTold
			}
			if told(t, p.Facts) != want || told(t, byKey[p.Key].Facts) != want {
				t.Errorf("%s states %s and by key %s, want %s", p.ID, told(t, p.Facts), told(t, byKey[p.Key].Facts), want)
			}
		}
	})
	t.Run("an everyday need", func(t *testing.T) {
		got, err := st.NeedPlaces(bounded(t), places.NearbyQuery{At: factsAt, RadiusM: 1000, Needs: []string{"groceries", "food"}, Limit: 5}, fams)
		if err != nil {
			t.Fatal(err)
		}
		for need, f := range got {
			for _, p := range f.Places {
				if p.Name != nil && *p.Name == "Markt" && told(t, p.Facts) != bakeryTold {
					t.Errorf("%s: %s", need, told(t, p.Facts))
				}
			}
		}
	})
	t.Run("a filling station without a price", func(t *testing.T) {
		got, err := st.OSMFuelNear(bounded(t), energy.FuelQuery{At: fuelAt, RadiusM: 1000}, fams, 5)
		if err != nil || len(got) != 1 || told(t, got[0].Facts) != tankTold {
			t.Errorf("%+v %v", got, err)
		}
	})
	t.Run("an address", func(t *testing.T) {
		got, err := st.Addresses(bounded(t), places.AddressQuery{Street: "Hangweg", HouseNumber: "1", Place: "Seeort", Limit: 3}, fams)
		if err != nil || len(got) != 1 || len(got[0].Objects) == 0 {
			t.Fatalf("%+v %v", got, err)
		}
		// the bakery and its car park are one object: the bakery's facts, the
		// car park's rule
		o := got[0].Objects[slices.IndexFunc(got[0].Objects, func(o places.AddressObject) bool { return o.Name != nil && *o.Name == "Markt" })]
		if len(o.Keys) != 2 || told(t, o.Facts) != bakeryTold || o.Rule == nil || !slices.Equal(o.Rule.Who, []string{parking.WhoCustomers}) || o.HasSeveralRules {
			t.Errorf("%+v", o)
		}
	})
	fst, f := faultyOn(t, pdb.ReaderURL)
	calls := map[string]func(context.Context, *store.Store) error{
		"Pois": func(ctx context.Context, s *store.Store) error {
			_, err := s.Pois(ctx, places.PoiQuery{Name: "markt", At: &factsAt, RadiusM: 1000, Limit: 10}, fams)
			return err
		},
		"PoisByKey": func(ctx context.Context, s *store.Store) error {
			_, err := s.PoisByKey(ctx, []int64{1}, fams)
			return err
		},
		"OSMFuelNear": func(ctx context.Context, s *store.Store) error {
			_, err := s.OSMFuelNear(ctx, energy.FuelQuery{At: fuelAt, RadiusM: 1000}, fams, 5)
			return err
		},
		"CarParkDetails": func(ctx context.Context, s *store.Store) error {
			_, err := s.CarParkDetails(ctx, []int64{1}, []geo.Point{factsAt}, fams)
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) { failEach(t, fst, f, name, call) })
	}
	// the schema fact the search reads once is kept now, so the count of its
	// statements holds still and each of the rest is failed
	t.Run("Pois again", func(t *testing.T) { failEach(t, fst, f, "Pois", calls["Pois"]) })
}

// TestCarParksWithoutAName: they are listed among the car parks around a place,
// the spaces along a street last of their part; the street near each is that of
// the nearest address within reach; and no text finds them.
func TestCarParksWithoutAName(t *testing.T) {
	req.Covers(t, "FR-PARK-002")
	st, _ := private(t, factsSeed...)
	fams := []string{"osm"}
	r, err := st.ParkingAround(bounded(t), parking.AroundQuery{At: factsAt, Now: time.Now(), OSMFamilies: fams, CarParks: true, CarParkRadiusM: 1000, CarParkFetch: 10})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	var at []geo.Point
	for _, c := range r.CarParks {
		name := "-"
		if c.Name != nil {
			name = *c.Name
		}
		got = append(got, fmt.Sprint(c.ID, " ", name, " ", c.StreetSide, " ", c.Rule.Closed, " ", c.InRadius))
		at = append(at, c.At)
	}
	want := []string{"way/9403 Markt false false 5", "way/9407 - false false 5", "way/9404 - true false 5", "way/9405 - true false 5", "way/9406 - false true 5"}
	if !slices.Equal(got, want) || told(t, r.CarParks[0].Facts) != yardTold || told(t, r.CarParks[1].Facts) != "{}" {
		t.Fatalf("car parks %q, want %q; %s", got, want, told(t, r.CarParks[0].Facts))
	}
	streets, err := st.NearStreets(bounded(t), at, fams)
	var near []string
	for _, s := range streets {
		if s == nil {
			near = append(near, "-")
			continue
		}
		near = append(near, *s)
	}
	if err != nil || !slices.Equal(near, []string{"Hangweg", "-", "Hangweg", "Hangweg", "-"}) {
		t.Errorf("streets %q %v", near, err)
	}
	if none, err := st.NearStreets(bounded(t), at[:1], []string{"x"}); err != nil || none[0] != nil {
		t.Errorf("a family not read: %v %v", none, err)
	}
	if none, err := st.NearStreets(bounded(t), nil, fams); err != nil || len(none) != 0 {
		t.Errorf("no point: %v %v", none, err)
	}
	// a pick by its key says the street near it
	var keys []int64
	d, err := st.CarParkDetails(bounded(t), nil, at[2:3], fams)
	if err != nil || d.Stated != nil || *d.Streets[0] != "Hangweg" {
		t.Errorf("details %+v %v", d, err)
	}
	for k := range allPois(t, st) {
		keys = append(keys, k)
	}
	picked, err := st.PoisByKey(bounded(t), keys, fams)
	if err != nil {
		t.Fatal(err)
	}
	unnamed := 0
	for _, p := range picked {
		if p.Name == nil && strings.HasPrefix(p.ID, "osm:way940") {
			unnamed++
			if near := p.NearStreet != nil && *p.NearStreet == "Hangweg"; near != (p.ID == "osm:way9404" || p.ID == "osm:way9405") {
				t.Errorf("%s near %v", p.ID, p.NearStreet)
			}
		}
	}
	if unnamed != 4 {
		t.Errorf("%d car parks without a name picked", unnamed)
	}
}

// allPois are the keys the seeds of this file may have.
func allPois(t *testing.T, st *store.Store) map[int64]bool {
	t.Helper()
	found, err := st.Pois(bounded(t), places.PoiQuery{Name: "markt", At: &factsAt, RadiusM: 1000, Limit: 10}, []string{"osm"})
	if err != nil || len(found) == 0 {
		t.Fatal(found, err)
	}
	out := map[int64]bool{}
	for k := found[0].Key - 10; k < found[0].Key+10; k++ {
		out[k] = true
	}
	return out
}

// TestAChargingSiteReadsItsFacts: what a site states of itself is read with it,
// whatever statement lists it.
func TestAChargingSiteReadsItsFacts(t *testing.T) {
	st, _ := private(t, `insert into public.charging_sites (source_feed, site_id, name, geom, opening_hours, phone, wheelchair, payment, facts) values
	 ('charge_beta', 'a:1', 'x', 'SRID=4326;POINT(-31 71.5)', '24/7', '+49 30 5550100', 'yes', '{"app": "yes"}', '{"lit": "yes"}'),
	 ('charge_beta', 'b', 'x', 'SRID=4326;POINT(-31 71.501)', null, null, null, null, null)`,
		`insert into public.charging_points (source_feed, site_id, point_key, geom, current_type, max_power_kw, connector_types)
		 select source_feed, site_id, 'p-' || site_id, geom, 'DC', 150, array['iec62196T2COMBO'] from public.charging_sites where source_feed = 'charge_beta'`)
	reg := energy.SourceRegister{Sites: []energy.SiteSource{{Key: "charge_beta"}}}
	recs, err := st.ChargingPlaceRecords(bounded(t), energy.PlaceRead{At: factsAt, RadiusM: 1000, Scan: 5}, reg, time.Now())
	if err != nil || len(recs) != 2 {
		t.Fatalf("%+v %v", recs, err)
	}
	got := recs[0].Facts
	if told(t, got) != `{"hours":"24/7","land":"","more":{"lit":"yes"},"phone":"+49 30 5550100","wheelchair":"yes"}` || !slices.Equal(got.Payment.Accepted, []string{"app"}) {
		t.Errorf("%+v", got)
	}
	sites, _, _, _, err := st.ChargingNear(bounded(t), energy.Query{At: factsAt, RadiusM: 1000, Access: energy.FilterAll, Limit: 5}, []string{"charge_beta"}, time.Now())
	if err != nil || len(sites) != 2 || !reflect.DeepEqual(sites[0].Facts, got) || !reflect.DeepEqual(sites[1].Facts, placefacts.Facts{}) || !reflect.DeepEqual(recs[1].Facts, placefacts.Facts{}) {
		t.Errorf("listed %+v %v, records %+v", sites, err, recs)
	}
}

// TestTheStreetsNearAreReadOnceForAPlace: OpenStreetMap changes once a day, so
// the streets of a place's car parks are looked up once for every language and
// caller, and answered from memory after.
func TestTheStreetsNearAreReadOnceForAPlace(t *testing.T) {
	st, cp := private(t, factsSeed...)
	kept := storeWith(t, cp.ReaderURL).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2).
		WithPlaceReads(100, 1<<20, time.Hour).WithKeptRoom(1000, 16<<20, 50)
	vs, err := kept.FreshnessVersions(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = kept.Register(bounded(t)); err != nil {
		t.Fatal(err)
	}
	at := []geo.Point{factsAt, {Lat: 1, Lon: 1}}
	want, err := st.NearStreets(bounded(t), at, []string{"osm"})
	if err != nil || want[0] == nil || want[1] != nil {
		t.Fatalf("%v %v", want, err)
	}
	count := newStatementCounter(t, lapped(t), cp, "api_near_streets")
	before := count.read()
	for range 3 {
		if got, err := kept.NearStreets(provenance.WithVersions(bounded(t), vs), at, []string{"osm"}); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%v %v, want %v", got, err, want)
		}
	}
	// a page of a list takes the streets held, and its places' own facts
	ctx := provenance.WithVersions(bounded(t), vs)
	alone, err := st.CarParkDetails(bounded(t), []int64{1}, at, []string{"osm"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := kept.CarParkDetails(ctx, []int64{1}, at, []string{"osm"}); err != nil || !reflect.DeepEqual(got, alone) {
		t.Errorf("%+v %v, want %+v", got, err, alone)
	}
	ended, end := context.WithCancel(ctx)
	end()
	if _, err := kept.CarParkDetails(ended, []int64{1}, at, []string{"osm"}); err == nil {
		t.Error("facts of an ended request are answered")
	}
	if n := since(before, count.read())["api_near_streets"].calls; n != 2 {
		t.Errorf("looked up %d times", n)
	}
}
