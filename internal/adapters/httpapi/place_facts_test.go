package httpapi_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/placefacts"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// everyFact is a place that states everything.
func everyFact() placefacts.Columns {
	stated := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	return placefacts.Columns{OpeningHours: sp("24/7"), Phone: sp("+49 30 5550100"), Website: sp("https://example.org/"), Wheelchair: sp("limited"),
		Fee: sp("no @ (stay under 2 hours)"), PriceText: sp("2 € je Stunde"), Payment: []byte(`{"cash": "yes", "cards": "no"}`), StatedOn: &stated,
		Kind: []byte(`{"capacity": 40, "capacity_disabled": 0, "max_stay_min": 120, "max_height": "none", "cuisine": "pizza", "lit": "yes"}`)}
}

const (
	everyFactStated = `"fee":{"charged":null,"text":"2 € je Stunde","hours":null,"condition":"no @ (stay under 2 hours)"},"maxStay":{"minutes":120,"unlimited":false,"text":"120 min"},` +
		`"capacityTotal":40,"capacityDisabled":0,"cuisine":["pizza"],"website":"https://example.org/","phone":"+49 30 5550100","wheelchair":"limited",` +
		`"payment":{"accepted":["cash"],"refused":["cards"]},"maxHeight":{"centimetres":null,"unlimited":true},"moreFacts":{"lit":"yes"},"factsStatedOn":"2026-05-01"`
	noFactStated = `"openingState":"unknown","openUntil":null,"opensAt":null,"openingHours":null,"fee":null,"maxStay":null,` +
		`"capacityTotal":null,"capacityDisabled":null,"cuisine":null,"website":null,"phone":null,"wheelchair":null,"payment":null,"maxHeight":null,"moreFacts":null,"factsStatedOn":null`
)

func placesMeta() features.Answer[struct{}] {
	return features.Answer[struct{}]{Families: []provenance.Family{transitFamily}, At: fixedNow}
}

// namedWith is, for every operation that names a place of OpenStreetMap, its
// request and the answer to it of a place that states the facts.
var namedWith = map[string]struct {
	target string
	answer func(f *fakeFeatures, facts placefacts.Facts)
}{
	"listPois": {"/v1/pois?name=markt", func(f *fakeFeatures, facts placefacts.Facts) {
		f.pois = features.PoiAnswer{Pois: []places.Poi{{Key: 1, ID: "osm:node1", Family: "src-alpha-places", Facts: facts}}, Total: 1, Meta: placesMeta()}
	}},
	"getPoi": {"/v1/pois/1", func(f *fakeFeatures, facts placefacts.Facts) {
		f.poiPick = features.PoiPickAnswer{Poi: places.PoiPick{Poi: places.Poi{Key: 1, ID: "osm:node1", Family: "src-alpha-places", Facts: facts}}, Meta: placesMeta()}
	}},
	"listAddresses": {"/v1/addresses?q=Ring+1,+50667+K%C3%B6ln", func(f *fakeFeatures, facts placefacts.Facts) {
		f.addresses = features.AddressAnswer{Addresses: []places.Address{{ID: "n1", OSMType: "node", Family: "src-alpha-places", Objects: []places.AddressObject{{Name: new("Markt"),
			AlsoNamed: []string{}, Kinds: []string{"shop=bakery"}, Family: "src-alpha-places", Facts: facts}}}}, Meta: placesMeta()}
	}},
	"listNearby, needs": {"/v1/nearby?at=50.94,6.96&categories=food", func(f *fakeFeatures, facts placefacts.Facts) {
		f.nearby = features.NearbyAnswer{Needs: map[string]places.NeedPick{"food": {Need: "food", RadiusM: 1000, Places: []places.NeedPlace{{ID: "osm:node1", Name: new("Markt"), Family: "src-alpha-places", Facts: facts}}}}, Meta: placesMeta()}
	}},
	"listNearby, fuel": {"/v1/nearby?at=50.94,6.96", func(f *fakeFeatures, facts placefacts.Facts) {
		f.nearby = features.NearbyAnswer{Fuel: &features.FuelStations{OSMWithoutPrice: []energy.OSMFuelStation{{Name: new("Tank Ost"), Family: "src-alpha-places", Facts: facts}},
			Answer: features.Answer[energy.FuelStation]{At: fixedNow}}, Meta: placesMeta()}
	}},
	"listMotorwayCarParks": {"/v1/motorways/A3/car-parks", func(f *fakeFeatures, facts placefacts.Facts) {
		f.carParks = features.CarParksAlongAnswer{Road: "A3", CarParks: []roads.PlacedCarPark{{JunctionCarPark: roads.JunctionCarPark{ID: "way/1", Facts: facts}, Exit: roads.Junction{Kind: "junction"}}}, Meta: placesMeta()}
	}},
	"listParkingOptions": {"/v1/parking-options?at=50.94,6.96", func(f *fakeFeatures, facts placefacts.Facts) {
		f.parking.Around = &parking.Around{OSMAsked: true, OSMCarParks: []parking.OSMCarPark{{ID: "way/1", Facts: facts}}}
	}},
	"resolvePlace": {"/v1/places/resolve?q=Markt", func(f *fakeFeatures, facts placefacts.Facts) {
		f.resolved = features.ResolveAnswer{Lang: "de", Meta: placesMeta(), Pois: map[int64]places.Poi{1: {Key: 1, ID: "osm:node1", Family: "src-alpha-places", Facts: facts}},
			Resolution: places.Resolution{Kind: places.ResolvedPoint, Label: "Markt", Via: "poi", PoiKey: 1}}
	}},
	"resolvePlace, suggested": {"/v1/places/resolve?q=Markt", func(f *fakeFeatures, facts placefacts.Facts) {
		f.resolved = features.ResolveAnswer{Lang: "de", Meta: placesMeta(), Pois: map[int64]places.Poi{1: {Key: 1, ID: "osm:node1", Family: "src-alpha-places", Facts: facts}},
			Resolution: places.Resolution{Kind: places.ResolvedNone, Reason: "not_found", Suggestions: []places.Option{{Label: "Markt", Kind: "poi", PoiKey: 1}, {Label: "Lindau", Kind: "city"}}}}
	}},
}

// TestEveryAnswerThatNamesAPlaceStatesItsFacts: whatever the operation, the
// same members with the same meaning; with each fact missing in turn, and with
// none, the answer still is one of the contract (do checks each against it).
func TestEveryAnswerThatNamesAPlaceStatesItsFacts(t *testing.T) {
	req.Covers(t, "ENV-040", "FR-PARK-002")
	for name, c := range namedWith {
		t.Run(name, func(t *testing.T) {
			f := everyAnswer()
			h := featureHandler(t, config.Defaults(), f, nil)
			ask := func(cols placefacts.Columns) string {
				c.answer(f, cols.Read("05", nil))
				w := do(t, h, http.MethodGet, c.target, bearer)
				if w.Code != http.StatusOK {
					t.Fatalf("status %d: %s", w.Code, w.Body)
				}
				return w.Body.String()
			}
			if body := ask(everyFact()); !strings.Contains(body, everyFactStated) || !strings.Contains(body, `"openingState":"open"`) || !strings.Contains(body, `"alwaysOpen":true`) {
				t.Errorf("the answer lacks %s: %s", everyFactStated, body)
			}
			columns := reflect.TypeFor[placefacts.Columns]()
			for i := range columns.NumField() {
				cols := everyFact()
				reflect.ValueOf(&cols).Elem().Field(i).SetZero()
				if body := ask(cols); strings.Contains(body, everyFactStated) && strings.Contains(body, `"openingState":"open"`) {
					t.Errorf("without %s the same answer", columns.Field(i).Name)
				}
			}
			if body := ask(placefacts.Columns{}); !strings.Contains(body, noFactStated) {
				t.Errorf("a place that states nothing: %s", body)
			}
		})
	}
}

// TestASearchHitThatIsACarParkSaysItsRule: the place a text names, and one it
// only suggests, say that they are a car park and who may park there; a town
// has no place of interest.
func TestASearchHitThatIsACarParkSaysItsRule(t *testing.T) {
	f := everyAnswer()
	h := featureHandler(t, config.Defaults(), f, nil)
	hit := places.Poi{Key: 1, ID: "osm:way1", Name: sp("Turmhaus Mitte"), Category: "amenity", CategoryValue: sp("parking"), Family: "src-alpha-places",
		Rule: &parking.Rule{Who: []string{parking.WhoCustomers}, StatedBy: []string{"access"}}}
	f.resolved = features.ResolveAnswer{Lang: "de", Meta: placesMeta(), Pois: map[int64]places.Poi{1: hit}, Resolution: places.Resolution{Kind: places.ResolvedPoint, Label: "Turmhaus Mitte", Via: "poi", PoiKey: 1,
		Suggestions: []places.Option{{Label: "Turmhaus Mitte", Kind: "poi", PoiKey: 1}, {Label: "Lindau", Kind: "city"}}}}
	var body struct {
		Data struct{ Poi map[string]any }
		Meta struct {
			Suggestions []struct{ Poi map[string]any }
		}
	}
	if err := json.Unmarshal(do(t, h, http.MethodGet, "/v1/places/resolve?q=Turmhaus", bearer).Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	f.resolved.Resolution.Kind = places.ResolvedNone
	if err := json.Unmarshal(do(t, h, http.MethodGet, "/v1/places/resolve?q=Turmhaus", bearer).Body.Bytes(), &struct{ Meta any }{&body.Meta}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []map[string]any{body.Data.Poi, body.Meta.Suggestions[0].Poi} {
		if p["category"] != "amenity" || !reflect.DeepEqual(p["whoMayPark"], []any{"customers"}) || !reflect.DeepEqual(p["ruleStatedBy"], []any{"access"}) {
			t.Errorf("a car park found: %v", p)
		}
	}
	if body.Meta.Suggestions[1].Poi != nil {
		t.Errorf("a town: %v", body.Meta.Suggestions[1].Poi)
	}
}

// TestACarParkWithoutANameSaysWhereItIs: name null and the street near it, on
// every answer that lists car parks; one object of an address whose car parks
// differ says so.
func TestACarParkWithoutANameSaysWhereItIs(t *testing.T) {
	f := everyAnswer()
	h := featureHandler(t, config.Defaults(), f, nil)
	f.carParks = features.CarParksAlongAnswer{Road: "A3", CarParks: []roads.PlacedCarPark{{JunctionCarPark: roads.JunctionCarPark{ID: "way/1", NearStreet: sp("Ring"), At: geo.Point{Lat: 50, Lon: 9}},
		Exit: roads.Junction{Kind: "junction"}}}, Meta: placesMeta()}
	f.parking.Around = &parking.Around{OSMAsked: true, OSMCarParks: []parking.OSMCarPark{{ID: "way/1", NearStreet: sp("Ring")}}}
	f.pois = features.PoiAnswer{Pois: []places.Poi{{Key: 1, ID: "osm:way1", Family: "src-alpha-places", NearStreet: sp("Ring")}}, Total: 1, Meta: placesMeta()}
	for _, target := range []string{"/v1/motorways/A3/car-parks", "/v1/parking-options?at=50.94,6.96", "/v1/pois?name=parkplatz"} {
		if body := do(t, h, http.MethodGet, target, bearer).Body.String(); !strings.Contains(body, `"name":null,"nearStreet":"Ring"`) {
			t.Errorf("%s: %s", target, body)
		}
	}
	object := func(o places.AddressObject) places.AddressObject {
		o.AlsoNamed, o.Kinds, o.Family = []string{}, []string{"amenity=parking"}, "src-alpha-places"
		return o
	}
	f.addresses = features.AddressAnswer{Addresses: []places.Address{{ID: "n1", OSMType: "node", Family: "src-alpha-places", Objects: []places.AddressObject{
		object(places.AddressObject{Name: new("Markt"), HasSeveralRules: true}),
		object(places.AddressObject{Name: new("Hof"), Rule: &parking.Rule{Who: []string{parking.WhoPrivate}, StatedBy: []string{"access"}}}),
	}}}, Meta: placesMeta()}
	body := do(t, h, http.MethodGet, "/v1/addresses?q=Ring+1,+50667+K%C3%B6ln", bearer).Body.String()
	for _, want := range []string{`"whoMayPark":null,"forVehicles":null,"ruleStatedBy":null,"hasSeveralRules":true`, `"whoMayPark":["private"],"forVehicles":null,"ruleStatedBy":["access"],"hasSeveralRules":false`} {
		if !strings.Contains(body, want) {
			t.Errorf("the objects lack %s: %s", want, body)
		}
	}
	// a page whose facts cannot be read is not given
	f.pageErr = errors.New("down")
	if w := do(t, h, http.MethodGet, "/v1/motorways/A3/car-parks", bearer); w.Code == http.StatusOK {
		t.Errorf("a failed read is answered: %s", w.Body)
	}
}

// TestAChargingSiteStatesItsHoursAndTelephone: the operator's hotline, the
// hours, access and means of payment of the site as a whole; null where the
// source states none.
func TestAChargingSiteStatesItsHoursAndTelephone(t *testing.T) {
	f := everyAnswer()
	h := featureHandler(t, config.Defaults(), f, nil)
	for stated, facts := range map[string]placefacts.Facts{
		`"openingState":"open","openUntil":null,"opensAt":null,"openingHours":{"alwaysOpen":true`:                                                                                                          everyFact().Read("", nil),
		`"phone":"+49 30 5550100","wheelchair":"limited","payment":{"accepted":["cash"]`:                                                                                                                   everyFact().Read("", nil),
		`"openingState":"unknown","openUntil":null,"opensAt":null,"openingHours":null,"website":null,"phone":null,"wheelchair":null,"payment":null,"maxHeight":null,"moreFacts":null,"factsStatedOn":null`: {},
	} {
		f.charging.Items[0].Facts = facts
		if body := do(t, h, http.MethodGet, "/v1/charging-options?at=50.94,6.96", bearer).Body.String(); !strings.Contains(body, stated) {
			t.Errorf("no %s in %s", stated, body)
		}
	}
}

// TestTheParkingListGoesOnByItsCursor: the next page begins where the one
// before ends; the last has no cursor, and neither has one past the farthest a
// page may begin.
func TestTheParkingListGoesOnByItsCursor(t *testing.T) {
	f := everyAnswer()
	h := featureHandler(t, config.Defaults(), f, nil)
	for _, c := range []struct {
		query string
		more  bool
		from  int
		next  string
	}{
		{"&limit=100", true, 0, `"100"`}, {"&limit=100&cursor=100", true, 100, `"200"`}, {"&limit=100&cursor=100", false, 100, "null"}, {"&limit=100&cursor=950", true, 950, "null"},
	} {
		f.parking.HasMore = c.more
		body := do(t, h, http.MethodGet, "/v1/parking-options?at=50.94,6.96"+c.query, bearer).Body.String()
		if f.gotPark.From != c.from || !strings.Contains(body, `"nextCursor":`+c.next) {
			t.Errorf("%s: from %d, %s", c.query, f.gotPark.From, body)
		}
	}
	assertProblem(t, do(t, h, http.MethodGet, "/v1/parking-options?at=50.94,6.96&cursor=1000", bearer), 400, "invalid-parameter")
}

// TestEveryFactTheSourcesFillIsNamed: the facts of OpenStreetMap's places and of
// the published car parks that no member of their own holds are named in the
// contract.
func TestEveryFactTheSourcesFillIsNamed(t *testing.T) {
	field, _ := reflect.TypeFor[httpapi.SharedFacts]().FieldByName("MoreFacts")
	doc := field.Tag.Get("doc")
	for _, name := range strings.Fields("parking capacity_women capacity_parent capacity_charging capacity_motorcycle park_ride supervised attended video elevator covered lit surface " +
		"hgv bus motorcar motorcycle motorhome caravan access_condition level kitchen_hours outdoor_seating indoor_seating vegetarian vegan halal kosher gluten_free lactose_free takeaway " +
		"delivery drive_through breakfast reservation smoking organic self_service second_hand toilets toilets_wheelchair changing_table dogs internet_access internet_access_fee speciality " +
		"dispensing emergency cash_machine social_facility social_facility_for sport religion denomination stars rooms beds shower compressed_air car_wash shop fuels network") {
		if !regexp.MustCompile(`\b` + name + `\b`).MatchString(doc) {
			t.Errorf("%s is not named", name)
		}
	}
}
