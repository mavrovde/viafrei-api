package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/auth"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/openinghours"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func (f *fakeFeatures) FuelStations(_ context.Context, key access.Record, q energy.FuelQuery) (features.FuelStations, error) {
	f.record(func() { f.gotKey, f.gotFuel = key, q })
	return f.fuel, f.err
}

func TestFuelStationsAnswer(t *testing.T) {
	req.Covers(t, "FR-ENERGY-002", "ENV-040")
	f := everyAnswer()
	// The station reports closed, and its published hours have it open
	// around the clock: the answer states the hours' state, as the platform
	// does. A price is current inside fuel.price_fresh (30 minutes).
	allDay, closed := true, false
	fam := provenance.Family{Source: access.Source{Family: "src-gamma-energy", Domain: "energy", Publisher: "P", AttributionText: "T", Licence: "L", LicenceURL: "https://licences.example/f"}, StaleAfter: time.Hour}
	f.fuel = features.FuelStations{
		Answer: features.Answer[energy.FuelStation]{Items: []energy.FuelStation{
			{ID: "f1", Name: sp("ARAL Nord"), Brand: sp("ARAL"), Location: geo.Point{Lat: 50.1, Lon: 8.6}, DistanceM: 300, Open: "closed", Hours: openinghours.Hours{WholeDay: &allDay},
				Prices: []energy.FuelPrice{{Product: "e5", Price: 1.859, ObservedAt: fixedNow.Add(-10 * time.Minute), Open: &closed}, {Product: "diesel", Price: 1.7, ObservedAt: fixedNow.Add(-48 * time.Hour)}},
				Family: "src-gamma-energy", Address: energy.Address{Street: sp("Nordring"), HouseNumber: sp("3"), Postcode: sp("60311")}, Slug: sp("aral-frankfurt-nordring")},
			{ID: "f2", Family: "src-gamma-energy"},
		}, HasMore: true, Families: []provenance.Family{fam}, At: fixedNow},
		Matched: 3, DroppedClosed: 1, DroppedUnknown: 2,
		OSMWithoutPrice: []energy.OSMFuelStation{{Name: new("Tank Süd"), Address: energy.Address{City: sp("Leipzig")}, Location: geo.Point{Lat: 50.2, Lon: 8.7}, DistanceM: 1260, Family: "src-gamma-energy"}},
	}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/fuel-options?at=50.1,8.6&radius_m=10000&fuel=e5&brand=aral&name=nord&open_now=true&sort=name&limit=1", bearer)
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	// OpenStreetMap's stations without a price, beside the list
	if osm, _ := decode(t, w)["osmWithoutPrice"].([]any); len(osm) != 1 {
		t.Errorf("osmWithoutPrice %v", osm)
	} else if o0, _ := osm[0].(map[string]any); o0["name"] != "Tank Süd" || o0["distanceM"] != 1300.0 || o0["brand"] != nil {
		t.Errorf("osmWithoutPrice %v", o0)
	}
	if g := f.gotFuel; g.At != (geo.Point{Lat: 50.1, Lon: 8.6}) || g.RadiusM != 10000 || g.Fuel != "e5" || g.Brand != "aral" || g.Name != "nord" ||
		!g.OpenNow || g.Sort != "name" || g.Limit != 1 {
		t.Errorf("asked %+v", g)
	}
	body := decode(t, w)
	data, _ := body["data"].([]any)
	if len(data) != 2 {
		t.Fatalf("data %v", body["data"])
	}
	// each row's address and page slug; none published: null, never left out
	if s0, s1 := data[0].(map[string]any), data[1].(map[string]any); s0["slug"] != "aral-frankfurt-nordring" || s1["slug"] != nil || s1["address"] != nil {
		t.Errorf("slug, address %v %v", s0, s1)
	} else if a0, _ := s0["address"].(map[string]any); a0["street"] != "Nordring" || a0["number"] != "3" || a0["postcode"] != "60311" || a0["place"] != nil {
		t.Errorf("address %v", a0)
	} else if _, ok := s1["address"]; !ok {
		t.Errorf("address left out %v", s1)
	}
	s0, _ := data[0].(map[string]any)
	prices, _ := s0["prices"].([]any)
	p0, _ := prices[0].(map[string]any)
	p1, _ := prices[1].(map[string]any)
	if s0["id"] != "f1" || s0["openingState"] != "open" || s0["distanceM"] != 300.0 || p0["priceEur"] != 1.859 || p0["current"] != true || p1["current"] != false {
		t.Errorf("station %v", s0)
	}
	m := meta(t, body)
	q, _ := m["query"].(map[string]any)
	if q["matched"] != 3.0 || q["droppedClosed"] != 1.0 || q["droppedUnknown"] != 2.0 || q["sort"] != "name" {
		t.Errorf("query %v", q)
	}
	// By price, the station is stated as the platform's cheapest-fuel search
	// states it: the asked grade's price only, and the reported state; one
	// that reported itself closed is shown with no price (api#345).
	w = do(t, h, http.MethodGet, "/v1/fuel-options?at=50.1,8.6&fuel=e5&sort=price&limit=1", bearer)
	data, _ = decode(t, w)["data"].([]any)
	s0, _ = data[0].(map[string]any)
	if prices, _ = s0["prices"].([]any); prices == nil || len(prices) != 0 || s0["openingState"] != "closed" || f.gotFuel.Sort != "price" ||
		s0["openingObservedAt"] != fixedNow.Add(-10*time.Minute).UTC().Format(time.RFC3339) {
		t.Errorf("by price, closed %v", s0)
	}
	// the asked grade's price stated no state
	f.fuel.Items[0].Prices[0].Open = nil
	data, _ = decode(t, do(t, h, http.MethodGet, "/v1/fuel-options?at=50.1,8.6&fuel=e5&sort=price&limit=1", bearer))["data"].([]any)
	s0, _ = data[0].(map[string]any)
	prices, _ = s0["prices"].([]any)
	if p0, _ := prices[0].(map[string]any); len(prices) != 1 || p0["fuel"] != "e5" || s0["openingState"] != "unknown" || s0["openingObservedAt"] != nil {
		t.Errorf("by price, no reported state: %v", s0)
	}
	// by distance, a station its hours have shut is shown with no price
	f.fuel.Items[0].Hours = openinghours.Hours{AsOf: &fixedNow}
	f.fuel.Items[0].Hours.Times = []openinghours.OpeningTime{{Text: "Mo", Start: "08:00", End: "09:00"}}
	data, _ = decode(t, do(t, h, http.MethodGet, "/v1/fuel-options?at=50.1,8.6", bearer))["data"].([]any)
	if s0, _ = data[0].(map[string]any); s0["openingState"] != "closed" || len(s0["prices"].([]any)) != 0 {
		t.Errorf("by distance, closed: %v", s0)
	}
	if s0["opensAt"] != "2026-03-30T06:00:00Z" {
		t.Errorf("by distance, when it opens: %v", s0)
	}
	// no price of the asked grade: no reported state, and no time beside it
	f.fuel.Items[0].Prices = f.fuel.Items[0].Prices[1:]
	data, _ = decode(t, do(t, h, http.MethodGet, "/v1/fuel-options?at=50.1,8.6&fuel=e5&sort=price&limit=1", bearer))["data"].([]any)
	if s0, _ = data[0].(map[string]any); s0["openingState"] != "unknown" || s0["openingObservedAt"] != nil || s0["opensAt"] != nil || s0["openingHours"] == nil {
		t.Errorf("by price, no price of the grade: %v", s0)
	}
	f.fuel = features.FuelStations{}
	if w = do(t, h, http.MethodGet, "/v1/fuel-options?at=50.1,8.6", bearer); w.Code != http.StatusOK {
		t.Fatalf("defaults %d", w.Code)
	}
	if g := f.gotFuel; g.RadiusM != 5000 || g.Limit != 5 || g.Sort != "distance" {
		t.Errorf("defaults %+v", g)
	}
	for _, target := range []string{"/v1/fuel-options", "/v1/fuel-options?at=91,8", "/v1/fuel-options?at=50,8&sort=price", "/v1/fuel-options?at=50,8&radius_m=30000", "/v1/fuel-options?at=50,8&radius_m=25001", "/v1/fuel-options?at=50,8&limit=26", "/v1/fuel-options?at=50,8&limit=11&radius_m=10001", "/v1/fuel-options?at=50,8&fuel=lpg"} {
		assertProblem(t, do(t, h, http.MethodGet, target, bearer), 400, "invalid-parameter")
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/fuel-options?at=50,8", bearer), 404, "feature-disabled")
	f.err = access.ErrNonePermitted
	assertProblem(t, do(t, h, http.MethodGet, "/v1/fuel-options?at=50,8", bearer), 403, "source-not-permitted")
}

// TestFuelClosedStationsAreTheSitesRuleAlone: a key without the scope site
// (the MCP's) is answered as before api#345, a closed station listed with
// its prices by distance and with the asked grade's by price, and its list
// is asked without HideClosed; the site's key asks with it and is shown the
// closed station with no price.
func TestFuelClosedStationsAreTheSitesRuleAlone(t *testing.T) {
	closed := false
	answer := func() *fakeFeatures {
		f := everyAnswer()
		f.fuel = features.FuelStations{Answer: features.Answer[energy.FuelStation]{Items: []energy.FuelStation{
			{ID: "f1", DistanceM: 300, Hours: openinghours.Hours{AsOf: &fixedNow, Times: []openinghours.OpeningTime{{Text: "Mo", Start: "08:00", End: "09:00"}}},
				Prices: []energy.FuelPrice{{Product: "e5", Price: 1.859, ObservedAt: fixedNow.Add(-10 * time.Minute), Open: &closed}, {Product: "diesel", Price: 1.7, ObservedAt: fixedNow}},
				Family: "src-gamma-energy"},
		}, At: fixedNow}}
		return f
	}
	for _, c := range []struct {
		name       string
		p          auth.Principal
		hide       bool
		byDistance int
		byPrice    int
	}{{"no site", noSiteScopes(), false, 2, 1}, {"site", featureScopes(), true, 0, 0}} {
		f := answer()
		h := featureHandlerAs(t, config.Defaults(), f, nil, c.p)
		data, _ := decode(t, do(t, h, http.MethodGet, "/v1/fuel-options?at=50.1,8.6", bearer))["data"].([]any)
		s0, _ := data[0].(map[string]any)
		if p, _ := s0["prices"].([]any); s0["openingState"] != "closed" || len(p) != c.byDistance || f.gotFuel.HideClosed != c.hide {
			t.Errorf("%s, by distance: %v, asked hiding %v", c.name, s0, f.gotFuel.HideClosed)
		}
		data, _ = decode(t, do(t, h, http.MethodGet, "/v1/fuel-options?at=50.1,8.6&fuel=e5&sort=price", bearer))["data"].([]any)
		s0, _ = data[0].(map[string]any)
		if p, _ := s0["prices"].([]any); s0["openingState"] != "closed" || len(p) != c.byPrice || f.gotFuel.HideClosed != c.hide {
			t.Errorf("%s, by price: %v, asked hiding %v", c.name, s0, f.gotFuel.HideClosed)
		}
	}
}

func TestFuelOpenAtAndWholeDay(t *testing.T) {
	req.Covers(t, "FR-ENERGY-002", "ENV-040")
	f := everyAnswer()
	// The instant the domain resolves open_at to is in Europe/Berlin; the
	// answer states it in UTC.
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 3, 30, 23, 30, 0, 0, berlin)
	f.fuel.OpenAt, f.fuel.DroppedNotWholeDay = &at, 2
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/fuel-options?at=52.52,13.405&open_at=23:30&whole_day=true", bearer)
	if body := w.Body.String(); w.Code != http.StatusOK || f.gotFuel.OpenAt != "23:30" || !f.gotFuel.WholeDay ||
		!strings.Contains(body, `"droppedNotWholeDay":2`) || !strings.Contains(body, `"openAt":"2026-03-30T21:30:00Z"`) {
		t.Errorf("%d asked %+v: %s", w.Code, f.gotFuel, body)
	}
	assertProblem(t, do(t, h, http.MethodGet, "/v1/fuel-options?at=52.52,13.405&open_at=23:30&open_now=true", bearer), 400, "invalid-parameter")
	assertProblem(t, do(t, h, http.MethodGet, "/v1/fuel-options?at=52.52,13.405&open_at=25:00", bearer), 400, "invalid-parameter")
}

// The coverage is stated as the platform's fuel searches state it: held
// without a read when stations are listed, the read's state, stations and,
// on an empty answer, the nearest priced station; the stations without a
// current price, the read's under sort=price, else the listed ones'.
func TestFuelCoverageIsStated(t *testing.T) {
	req.Covers(t, "FR-ENERGY-002")
	f := everyAnswer()
	fresh, old := fixedNow.Add(-10*time.Minute), fixedNow.Add(-2*time.Hour)
	f.fuel = features.FuelStations{Answer: features.Answer[energy.FuelStation]{Items: []energy.FuelStation{
		{ID: "a", Family: "src-gamma-energy", Prices: []energy.FuelPrice{{Product: "e5", Price: 1.8, ObservedAt: fresh}}},
		{ID: "b", Family: "src-gamma-energy", Prices: []energy.FuelPrice{{Product: "e5", Price: 1.8, ObservedAt: old}, {Product: "diesel", Price: 1.7, ObservedAt: fresh}}},
		{ID: "c", Family: "src-gamma-energy"},
	}, At: fixedNow}}
	h := featureHandler(t, config.Defaults(), f, nil)
	query := func(target string) map[string]any {
		t.Helper()
		w := do(t, h, http.MethodGet, target, bearer)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", target, w.Code, w.Body)
		}
		q, _ := meta(t, decode(t, w))["query"].(map[string]any)
		return q
	}
	q := query("/v1/fuel-options?at=50.1,8.6&fuel=e5")
	if g := f.gotFuel; !g.Coverage || g.Fresh != 30*time.Minute {
		t.Errorf("asked %+v", g)
	}
	_, inRadius := q["stationsInRadius"]
	if q["areaCoverage"] != "held" || inRadius || q["stationsWithoutCurrentPrice"] != 2.0 {
		t.Errorf("listed, e5: %v", q)
	}
	if q = query("/v1/fuel-options?at=50.1,8.6"); q["stationsWithoutCurrentPrice"] != 1.0 {
		t.Errorf("listed, any grade: %v", q)
	}
	m := 6234.6
	f.fuel.Coverage = &energy.FuelCoverage{StationsInRadius: 7, NearestPricedM: &m, WithoutCurrent: 3}
	q = query("/v1/fuel-options?at=50.1,8.6&fuel=e5&sort=price")
	_, nearest := q["nearestPricedKm"]
	if q["areaCoverage"] != "held" || q["stationsInRadius"] != 7.0 || q["stationsWithoutCurrentPrice"] != 3.0 || nearest {
		t.Errorf("by price: %v", q)
	}
	f.fuel.Items, f.fuel.Coverage = nil, &energy.FuelCoverage{NearestPricedM: &m}
	if q = query("/v1/fuel-options?at=50.1,8.6"); q["areaCoverage"] != "priced_beyond" || q["stationsInRadius"] != 0.0 || q["nearestPricedKm"] != 6.235 || q["stationsWithoutCurrentPrice"] != 0.0 {
		t.Errorf("empty, priced beyond: %v", q)
	}
	f.fuel.Coverage = &energy.FuelCoverage{}
	_, nearest = query("/v1/fuel-options?at=50.1,8.6")["nearestPricedKm"]
	if q = query("/v1/fuel-options?at=50.1,8.6"); q["areaCoverage"] != "unknown" || nearest {
		t.Errorf("empty, unknown: %v", q)
	}
}

// TestFuelLimitBound: a key without the scope site is answered up to the
// provider's consumer cap (10) and refused one beyond it with a 400 naming
// the parameter and the cap; a key with it (the site's) up to 25 within
// 10 km, refused at 26 or beyond 10 km (api#345). The MCP's key keeps its 10.
func TestFuelLimitBound(t *testing.T) {
	consumer := featureHandlerAs(t, config.Defaults(), everyAnswer(), nil, noSiteScopes())
	site := featureHandler(t, config.Defaults(), everyAnswer(), nil)
	for _, c := range []struct {
		h          http.Handler
		query      string
		code       int
		param, max string
	}{
		{consumer, "limit=1", 200, "", ""},
		{consumer, "limit=10&radius_m=25000", 200, "", ""},
		{consumer, "limit=0", 400, "limit", ""},
		{consumer, "limit=11", 400, "limit", "10"},
		{consumer, "limit=25&radius_m=5000", 400, "limit", "10"},
		{site, "limit=10&radius_m=25000", 200, "", ""},
		{site, "limit=11", 200, "", ""},
		{site, "limit=25&radius_m=10000", 200, "", ""},
		{site, "limit=26", 400, "limit", "25"},
		{site, "limit=11&radius_m=10001", 400, "radius_m", "10000"},
		{site, "limit=100", 400, "limit", "25"},
	} {
		w := do(t, c.h, http.MethodGet, "/v1/fuel-options?at=50.1,8.6&"+c.query, bearer)
		if w.Code != c.code {
			t.Errorf("%s: status %d, want %d: %s", c.query, w.Code, c.code, w.Body)
		}
		if c.code == 400 && (!strings.Contains(w.Body.String(), "query."+c.param) || !strings.Contains(w.Body.String(), c.max)) {
			t.Errorf("%s: the problem names neither the parameter nor the maximum: %s", c.query, w.Body)
		}
	}
}

// TestFuelSiteAreasAreBoundedPerMinute: a key reads at most
// fuel.site_areas_per_minute areas a minute with more than 10 stations; one
// more is refused 429 rate-limited with the wait to the next minute, before
// anything is read, while a list of 10 or fewer is never counted (api#345).
func TestFuelSiteAreasAreBoundedPerMinute(t *testing.T) {
	cfg := config.Defaults()
	cfg.Fuel.SiteAreasPerMinute = 2
	f := everyAnswer()
	h := featureHandler(t, cfg, f, nil)
	for i := range 2 {
		if w := do(t, h, http.MethodGet, "/v1/fuel-options?at=50.1,8.6&limit=25&radius_m=10000", bearer); w.Code != http.StatusOK {
			t.Fatalf("area %d: %d %s", i+1, w.Code, w.Body)
		}
	}
	f.gotFuel = energy.FuelQuery{}
	w := do(t, h, http.MethodGet, "/v1/fuel-options?at=50.1,8.6&limit=11", bearer)
	assertProblem(t, w, http.StatusTooManyRequests, "rate-limited")
	if w.Header().Get("Retry-After") == "" || f.gotFuel.Limit != 0 {
		t.Errorf("refused: Retry-After %q, read %+v", w.Header().Get("Retry-After"), f.gotFuel)
	}
	for _, q := range []string{"limit=10", "limit=5&radius_m=25000"} {
		if w := do(t, h, http.MethodGet, "/v1/fuel-options?at=50.1,8.6&"+q, bearer); w.Code != http.StatusOK {
			t.Errorf("%s past the ceiling: %d", q, w.Code)
		}
	}
}
