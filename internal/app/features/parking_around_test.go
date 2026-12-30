package features_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// aroundRegister adds OpenStreetMap and a publisher that warns about its
// figures.
var aroundRegister = append(slices.Clone(register),
	access.Terms{Family: parking.OSMFamily, Domain: "places", UseClasses: all, Version: "v1"},
	access.Terms{Family: "hh_parkhaeuser", Domain: "parking", UseClasses: all, Version: "v1"},
)

func str(s string) *string { return &s }

func aroundAsk(t *testing.T, f *fake, q parking.Query, sources ...string) (features.Answer[parking.Site], error) {
	t.Helper()
	f.reg = aroundRegister
	return service(f, nil).Parking(context.Background(), key("commercial", allScopes, sources...), q)
}

func TestParkingAroundIsReadOnlyWhenAsked(t *testing.T) {
	req.Covers(t, "FR-PARK-002")
	f := &fake{parks: []parking.Site{{ID: "a", Family: "p1"}}}
	a, err := aroundAsk(t, f, parking.Query{Kind: "truck", CarParks: true}, "p1", parking.OSMFamily)
	if err != nil || a.Around != nil || f.gotAround != nil {
		t.Fatalf("a lorry question read %+v (%v)", f.gotAround, err)
	}
}

func TestParkingAroundComposesTheThreeBlocks(t *testing.T) {
	req.Covers(t, "FR-PARK-002", "SEC-032", "ENV-003")
	at := geo.Point{Lat: 53.55, Lon: 10}
	f := &fake{
		parks: []parking.Site{
			{ID: "a", Family: "p1", Kind: parking.KindGarage, Location: at, Name: str("Am Markt"), Amenities: parking.Stated{Present: []string{"toilet"}}},
			{ID: "b", Family: "p1", Kind: parking.KindTruckParking, Location: geo.Point{Lat: 53.6, Lon: 10}},
		},
		around: parking.AroundRead{
			Nearby: []parking.NearbyRow{
				{Site: 1, Amenity: "toilet", Name: str("WC"), Metres: 5},
				{Site: 1, Amenity: "cafe", Name: str("Eck"), Metres: 9},
			},
			CarParks: []parking.OSMCarPark{{ID: "way/1", Name: str("Parkhaus Am Markt"), At: at}, {ID: "way/2", Name: str("Oper"), At: geo.Point{Lat: 53.5, Lon: 10}}},
			Context:  []parking.ContextRow{{Kind: "street_parking", Family: "p1", ID: "x"}},
		},
	}
	q := parking.Query{At: at, RadiusM: 1000, Limit: 3, CarParks: true, Around: true}
	a, err := aroundAsk(t, f, q, "p1", parking.OSMFamily)
	if err != nil {
		t.Fatal(err)
	}
	want := parking.AroundQuery{At: at, Now: now, CarParks: true, CarParkRadiusM: 1000, CarParkFetch: 12, Context: true,
		ContextFamilies: []string{"p1"}, OSMFamilies: []string{parking.OSMFamily},
		Sites: []geo.Point{at, {Lat: 53.6, Lon: 10}}, Radii: []float64{500, 300}}
	if !reflect.DeepEqual(*f.gotAround, want) {
		t.Errorf("asked %+v", *f.gotAround)
	}
	r := a.Around
	if len(r.Nearby) != 2 || len(r.Nearby[0]) != 1 || r.Nearby[0][0].Amenity != "cafe" || len(r.Nearby[1]) != 0 {
		t.Errorf("nearby %+v", r.Nearby)
	}
	if !r.OSMAsked || len(r.OSMCarParks) != 1 || r.OSMCarParks[0].ID != "way/2" || !r.ContextRead || len(r.Context) != 1 {
		t.Errorf("around %+v", r)
	}
	// the next page reads as far as it reaches and lists what follows
	q.CarParksFrom = 1
	if next, err := aroundAsk(t, f, q, "p1", parking.OSMFamily); err != nil || f.gotAround.CarParkFetch != 16 || len(next.Around.OSMCarParks) != 0 || next.Around.OSMPage.Offset != 1 {
		t.Errorf("next page: %+v %v, read %d", next.Around, err, f.gotAround.CarParkFetch)
	}
	if !slices.Equal(names(a.Families), []string{parking.OSMFamily, "p1"}) {
		t.Errorf("credited %v", names(a.Families))
	}
}

func TestParkingAroundOfAKeyWithoutOpenStreetMap(t *testing.T) {
	req.Covers(t, "SEC-030")
	f := &fake{parks: []parking.Site{{ID: "a", Family: "p1"}}}
	a, err := aroundAsk(t, f, parking.Query{Kind: "park_and_ride", CarParks: true, Around: true, Limit: 2}, "p1")
	if err != nil {
		t.Fatal(err)
	}
	if f.gotAround.OSMFamilies != nil || f.gotAround.Pattern == nil || *f.gotAround.Pattern != parking.OSMParkAndRidePattern || f.gotAround.Context {
		t.Errorf("asked %+v", *f.gotAround)
	}
	if a.Around.OSMAsked || a.Around.ContextRead || len(a.Around.Nearby[0]) != 0 || !slices.Equal(names(a.Families), []string{"p1"}) {
		t.Errorf("around %+v, credited %v", a.Around, names(a.Families))
	}
}

func TestParkingAroundFailures(t *testing.T) {
	req.Covers(t, "SEC-032")
	f := &fake{parks: []parking.Site{{ID: "a", Family: "p1"}}, aroundErr: errStore}
	if _, err := aroundAsk(t, f, parking.Query{CarParks: true}, "p1"); !errors.Is(err, errStore) {
		t.Errorf("a failed read: %v", err)
	}
	// A row of a family the key may not read is refused.
	f = &fake{around: parking.AroundRead{Context: []parking.ContextRow{{Family: "p2"}}}}
	if _, err := aroundAsk(t, f, parking.Query{Around: true}, "p1"); !errors.Is(err, features.ErrGateViolation) {
		t.Errorf("a row outside the key: %v", err)
	}
}

func TestAPublishersWarningGoesWithItsFigures(t *testing.T) {
	req.Covers(t, "FR-PARK-003", "ENV-003")
	warn := provenance.Note{Kind: provenance.Condition, Text: "ungeprüft"}
	notes := map[string][]provenance.Note{"hh_parkhaeuser": {warn}}
	for _, c := range []struct {
		name string
		site parking.Site
		want []string
	}{
		{"with a figure", parking.Site{ID: "a", Family: "hh_parkhaeuser", Occupancy: free(3, "hh_parkhaeuser")}, []string{"ungeprüft"}},
		{"without one", parking.Site{ID: "a", Family: "hh_parkhaeuser"}, nil},
	} {
		a, err := aroundAsk(t, &fake{parks: []parking.Site{c.site}, notes: notes}, parking.Query{}, "hh_parkhaeuser")
		if err != nil {
			t.Fatal(err)
		}
		if got := provenance.Notes(a.Families, provenance.Condition); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

// Asked apart, the share-alike databases' sites are read on their own and
// answered in blocks beside the list, never folded with it; the list reads
// the other tables alone, twice its limit, and its twins fold.
func TestParkingShareAlikeApart(t *testing.T) {
	req.Covers(t, "FR-PARK-002", "LIC-010")
	at := geo.Point{Lat: 51.2, Lon: 6.8}
	id := str("K1")
	f := &fake{
		parks: []parking.Site{
			{ID: "p:1", Family: "park_nrw_parken", StoredKind: "car_park", ExternalID: id, Location: at},
			{ID: "p:2", Family: "park_koeln_static", StoredKind: "car_park", ExternalID: id, Location: at},
			{ID: "p:3", Family: "p1", Location: at},
		},
		shared: []parking.Site{{ID: "bysa:1", Family: "park_nrw_pr", Location: at, ShareAlike: true, Occupancy: free(4, "park_nrw_pr")}},
	}
	f.reg = append(slices.Clone(aroundRegister),
		access.Terms{Family: "park_nrw_parken", Domain: "parking", UseClasses: all, Version: "v1"},
		access.Terms{Family: "park_koeln_static", Domain: "parking", UseClasses: all, Version: "v1"},
		access.Terms{Family: "park_nrw_pr", Domain: "parking", UseClasses: all, Version: "v1"},
	)
	q := parking.Query{At: at, RadiusM: 1000, Limit: 1, Kind: "garage", ShareAlikeApart: true}
	a, err := service(f, nil).Parking(context.Background(), key("commercial", allScopes, "p1", "park_nrw_parken", "park_koeln_static", "park_nrw_pr"), q)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.gotTables, []parking.Tables{parking.TablesOwn, parking.TablesShareAlike}) {
		t.Errorf("tables read %v", f.gotTables)
	}
	if len(a.Items) != 1 || a.Items[0].ID != "p:2" || !slices.Equal(a.Items[0].Also, []string{"park_nrw_parken"}) || !a.HasMore {
		t.Errorf("the folded list %+v, more %v", a.Items, a.HasMore)
	}
	if a.Around == nil || len(a.Around.ShareAlike) != 1 || a.Around.ShareAlike[0].Family != "park_nrw_pr" || a.Around.ShareAlike[0].Sites[0].ID != "bysa:1" {
		t.Errorf("the share-alike blocks %+v", a.Around)
	}
	if fams := names(a.Families); !slices.Contains(fams, "park_nrw_pr") || !slices.Contains(fams, "park_nrw_parken") {
		t.Errorf("credited %v", fams)
	}

	// Only share-alike sites in the circle: the answer is theirs.
	f.parks, f.gotTables = nil, nil
	if a, err = service(f, nil).Parking(context.Background(), key("commercial", allScopes, "p1", "park_nrw_pr"), q); err != nil || len(a.Items) != 0 || len(a.Around.ShareAlike) != 1 {
		t.Errorf("share-alike alone: %+v, %v", a, err)
	}
	// A failed share-alike read fails the answer.
	f.sharedErr = errStore
	if _, err = service(f, nil).Parking(context.Background(), key("commercial", allScopes, "p1", "park_nrw_pr"), q); !errors.Is(err, errStore) {
		t.Errorf("a failed share-alike read: %v", err)
	}
	// A road search never splits: one read of the road's sites.
	f.sharedErr, f.gotTables = nil, nil
	if _, err = service(f, nil).Parking(context.Background(), key("commercial", allScopes, "p1"), parking.Query{Road: "A1", Limit: 1, ShareAlikeApart: true}); err != nil || slices.ContainsFunc(f.gotTables, func(t parking.Tables) bool { return t != parking.TablesAll }) {
		t.Errorf("a road search read %v (%v)", f.gotTables, err)
	}
}

// A regional register speaks for its own Land: a P+R NRW site whose point
// lies in Baden-Württemberg is dropped from the share-alike block and from
// the list, the one in NRW and a national register's stay; only the
// regional register's sites are placed, in one read per list; a failed
// placement fails the answer.
func TestParkingKeepsARegionalRegisterInItsLand(t *testing.T) {
	inNRW, inBW := geo.Point{Lat: 51.2, Lon: 6.8}, geo.Point{Lat: 51.2001, Lon: 6.8001}
	f := &fake{
		shared: []parking.Site{
			{ID: "bysa:1", Family: "park_nrw_pr", Location: inBW, ShareAlike: true},
			{ID: "bysa:2", Family: "park_nrw_pr", Location: inNRW, ShareAlike: true},
			{ID: "odbl:1", Family: "park_trucklounge_static", Location: inBW, ShareAlike: true},
		},
		lands: map[geo.Point]string{inNRW: "05", inBW: "08"},
	}
	f.reg = append(slices.Clone(aroundRegister),
		access.Terms{Family: "park_nrw_pr", Domain: "parking", UseClasses: all, Version: "v1"},
		access.Terms{Family: "park_trucklounge_static", Domain: "parking", UseClasses: all, Version: "v1"},
	)
	k := key("commercial", allScopes, "p1", "park_nrw_pr", "park_trucklounge_static")
	q := parking.Query{At: inNRW, RadiusM: 1000, Limit: 5, ShareAlikeApart: true}
	a, err := service(f, nil).Parking(context.Background(), k, q)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, b := range a.Around.ShareAlike {
		for _, s := range b.Sites {
			ids = append(ids, s.ID)
		}
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"bysa:2", "odbl:1"}) {
		t.Errorf("share-alike sites %v", ids)
	}
	if len(f.gotLandsAt) != 1 || !slices.Equal(f.gotLandsAt[0], []geo.Point{inBW, inNRW}) {
		t.Errorf("placed %v", f.gotLandsAt)
	}
	// Read with the list, the same rule.
	f.parks, f.shared, f.gotLandsAt = f.shared, nil, nil
	q.ShareAlikeApart = false
	if a, err = service(f, nil).Parking(context.Background(), k, q); err != nil || len(a.Items) != 2 || a.Items[0].ID != "bysa:2" {
		t.Errorf("the list %+v (%v)", a.Items, err)
	}
	f.landsErr = errStore
	if _, err = service(f, nil).Parking(context.Background(), k, q); !errors.Is(err, errStore) {
		t.Errorf("a failed placement: %v", err)
	}
	f.parks, f.shared = nil, []parking.Site{{ID: "bysa:1", Family: "park_nrw_pr", Location: inBW, ShareAlike: true}}
	q.ShareAlikeApart = true
	if _, err = service(f, nil).Parking(context.Background(), k, q); !errors.Is(err, errStore) {
		t.Errorf("a failed placement apart: %v", err)
	}
}

// Asked, each listed site's nearest charging site is read under the energy
// families the gate permits, within the radius asked, and its family is
// credited; a site with none has none. A key permitted no energy family
// reads none, and its list is answered all the same.
func TestParkingNearestCharging(t *testing.T) {
	req.Covers(t, "FR-PARK-002", "SEC-030")
	at, far := geo.Point{Lat: 50.94, Lon: 6.96}, geo.Point{Lat: 50.9, Lon: 6.9}
	kw := 150.0
	f := &fake{
		parks:  []parking.Site{{ID: "a", Family: "p1", Location: at}, {ID: "b", Family: "p1", Location: far}},
		around: parking.AroundRead{Charging: []parking.ChargingRow{{Site: 1, Name: str("Ladepark"), Operator: str("RheinEnergie"), Family: "e1", At: far, Metres: 110, MaxPowerKw: &kw}}},
	}
	q := parking.Query{At: at, RadiusM: 1000, Limit: 3, NearestCharging: true, ChargingRadiusM: 500}
	a, err := aroundAsk(t, f, q, "p1", "e1", "e2")
	if err != nil {
		t.Fatal(err)
	}
	if g := f.gotAround; !reflect.DeepEqual(g.ChargingSites, []geo.Point{at, far}) || !slices.Equal(g.ChargingFamilies, []string{"e1"}) || g.ChargingRadiusM != 500 || g.Sites != nil {
		t.Errorf("asked %+v", *g)
	}
	want := []*parking.NearestCharging{{Name: str("Ladepark"), Operator: str("RheinEnergie"), Family: "e1", At: far, Metres: 110, MaxPowerKw: &kw}, nil}
	if !reflect.DeepEqual(a.Around.Charging, want) || !slices.Equal(names(a.Families), []string{"e1", "p1"}) || !a.Partial {
		t.Errorf("charging %+v, credited %v, partial %v", a.Around.Charging, names(a.Families), a.Partial)
	}
	// No energy family: nothing read, no site has one, the list stands.
	f = &fake{parks: []parking.Site{{ID: "a", Family: "p1", Location: at}}}
	if a, err = aroundAsk(t, f, q, "p1"); err != nil || f.gotAround.ChargingFamilies != nil || len(a.Around.Charging) != 1 || a.Around.Charging[0] != nil || len(a.Items) != 1 {
		t.Errorf("no energy family: %+v %+v %v", f.gotAround, a.Around, err)
	}
	// No site listed: nothing is read.
	f = &fake{}
	if a, err = aroundAsk(t, f, q, "p1", "e1"); err != nil || f.gotAround != nil || a.Around != nil {
		t.Errorf("no site: %+v %+v %v", f.gotAround, a.Around, err)
	}
}

// A car park without a name says a street near it: looked up for the ones the
// page may show, once, and not at all where every one has a name.
func TestParkingAroundLooksUpTheStreetOfTheUnnamed(t *testing.T) {
	at := geo.Point{Lat: 53.55, Lon: 10}
	f := &fake{around: parking.AroundRead{CarParks: []parking.OSMCarPark{{ID: "way/1", Name: str("Oper"), At: at}, {ID: "way/2", At: at}}}, streets: []*string{str("Ring")}}
	q := parking.Query{At: at, RadiusM: 1000, Limit: 3, CarParks: true, Around: true}
	a, err := aroundAsk(t, f, q, "p1", parking.OSMFamily)
	if err != nil || !slices.Equal(f.gotStreets, []geo.Point{at}) || len(a.Around.OSMCarParks) != 2 || *a.Around.OSMCarParks[1].NearStreet != "Ring" {
		t.Errorf("around %+v %v, looked up %v", a.Around, err, f.gotStreets)
	}
	f.streetsErr = errStore
	if _, err = aroundAsk(t, f, q, "p1", parking.OSMFamily); err == nil {
		t.Error("a failed look-up is answered")
	}
	f.gotStreets, f.around.CarParks = nil, f.around.CarParks[:1]
	if _, err = aroundAsk(t, f, q, "p1", parking.OSMFamily); err != nil || f.gotStreets != nil {
		t.Errorf("looked up %v %v", f.gotStreets, err)
	}
}

// The next page of a parking list: read up to its own end, cut where the page
// before ended, and the car parks of OpenStreetMap that are sites of an earlier
// page stay out of it.
func TestTheNextPageOfAParkingList(t *testing.T) {
	at := func(n float64) geo.Point { return geo.Point{Lat: 53 + n/10, Lon: 10} }
	f := &fake{around: parking.AroundRead{CarParks: []parking.OSMCarPark{{ID: "way/1", Name: str("Eins"), At: at(1)}, {ID: "way/9", Name: str("Neun"), At: at(9)}}}}
	for n, id := range []string{"a", "b", "c"} {
		f.parks = append(f.parks, parking.Site{ID: id, Family: "p1", Kind: parking.KindGarage, Location: at(float64(n + 1))})
	}
	for _, c := range []struct {
		from int
		want []string
		more bool
	}{{0, []string{"a", "b"}, true}, {2, []string{"c"}, false}, {4, nil, false}} {
		a, err := aroundAsk(t, f, parking.Query{At: at(1), RadiusM: 1000, Limit: 2, From: c.from, CarParks: true, Around: true}, "p1", parking.OSMFamily)
		var ids []string
		for _, s := range a.Items {
			ids = append(ids, s.ID)
		}
		if err != nil || !slices.Equal(ids, c.want) || a.HasMore != c.more || len(a.Around.OSMCarParks) != 1 || a.Around.OSMCarParks[0].ID != "way/9" {
			t.Errorf("from %d: %v %v %+v %v", c.from, ids, a.HasMore, a.Around, err)
		}
	}
}
