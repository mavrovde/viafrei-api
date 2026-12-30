package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// townAnswer is a site of two priced points in a town, ordered by price.
func townAnswer() features.Answer[energy.Site] {
	a := chargingAnswer()
	yes, no := true, false
	day := fixedNow.Add(-24 * time.Hour)
	s := &a.Items[0]
	s.Points[0].Prices = &energy.Prices{PerKwh: &energy.Amount{Value: 0.5, Currency: "EUR", TaxIncluded: &no}, UpdatedAt: &day}
	s.Points[1].Prices = &energy.Prices{PerKwh: &energy.Amount{Value: 0.4, Currency: "EUR", TaxIncluded: &yes}, UpdatedAt: &day}
	c := energy.Comparison{Kwh: 30, VATPercent: 19, MaxAge: 90 * 24 * time.Hour, ACKw: 11, DCKw: 50}
	s.RankPrices(c, fixedNow)
	kw := 22.0
	a.InRadiusAll = 7
	a.Area = &features.ChargingArea{
		Town:     &features.EnergyTown{AGS: "05315000", Name: "Köln", At: geo.Point{Lat: 50.94, Lon: 6.96}, Unplaced: true},
		Compared: c, Found: 5,
		AreaTotals: energy.AreaTotals{Sites: 7, Points: 12, MaxPowerKw: &kw, OpenAllDay: 2, Families: []string{"src-alpha-energy"}, Prices: []energy.ClassPrices{
			{Class: energy.ClassAC, Points: 9, Priced: 4, Ranked: 3, Lowest: &energy.Lowest{PerKwh: 0.595, VATAdded: true, PricedAt: day, Family: "src-alpha-energy"}},
			{Class: energy.ClassDC},
		}},
	}
	return a
}

func TestATownsChargingAnswer(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	f := everyAnswer()
	f.charging = townAnswer()
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/charging-options?ags=05315000&sort=price&power_class=ac&cursor=20&limit=10", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if q := f.gotCharge; q.AGS != "05315000" || q.Sort != energy.SortPrice || q.Class != energy.ClassAC || !q.Paged || q.Offset != 20 || q.Limit != 10 {
		t.Errorf("asked %+v", q)
	}
	body := w.Body.String()
	for _, want := range []string{
		`"area":{"town":{"ags":"05315000","name":"Köln","location":{"lat":50.94,"lon":6.96}},"matched":5,"sites":7,"points":12,"maxPowerKw":22,"openAroundTheClock":2,"sourceFamilies":["src-alpha-energy"],"leavesOut":["no_town_confirmed"],`,
		`{"powerClass":"ac","points":9,"priced":4,"ranked":3,"lowest":{"perKwh":0.595,"vatAddedByUs":true,"updatedAt":"2026-03-28T01:30:00Z","sourceFamily":"src-alpha-energy"}}`,
		`{"powerClass":"dc_below_150","points":0,"priced":0,"ranked":0,"lowest":null}`,
		`"comparison":{"kwh":30,"vatPercent":19,"maxAgeDays":90,"adHoc":true}`,
		`"ranking":{"powerClass":"ac","ranked":true,"reason":null,"perKwh":0.595,"vatAddedByUs":true}`,
		`"ranking":{"powerClass":null,"ranked":false,"reason":"class_not_stated","perKwh":null,"vatAddedByUs":false}`,
		`"bestPrice":{"chargePointId":"cp-1","powerClass":"ac","perKwh":0.595,"published":{"amount":0.5,`,
		`"nextCursor":"30"`, `"total":7`, `"at":{"lat":50.94,"lon":6.96},"radiusM":0`, `"ags":"05315000"`, `"sort":"price"`, `"powerClass":"ac"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("answer lacks %s: %s", want, body)
		}
	}
	// The last page has no next, nor has an answer of free points alone.
	f.charging.HasMore = false
	if body = do(t, h, http.MethodGet, "/v1/charging-options?ags=05315000", bearer).Body.String(); !strings.Contains(body, `"nextCursor":null`) {
		t.Errorf("the last page: %s", body)
	}
	f.charging.HasMore = true
	if body = do(t, h, http.MethodGet, "/v1/charging-options?ags=05315000&only_available=true", bearer).Body.String(); !strings.Contains(body, `"nextCursor":null`) {
		t.Errorf("free points alone: %s", body)
	}
	// A circle by power has no town and leaves nothing out; a key of commercial
	// use gets no prices.
	f.charging.Area.Town, f.charging.Area.Prices, f.charging.Area.Families = nil, nil, nil
	body = do(t, h, http.MethodGet, "/v1/charging-options?at=52.52,13.405&sort=power", bearer).Body.String()
	if !strings.Contains(body, `"area":{"matched":5,`) || !strings.Contains(body, `"sourceFamilies":[],"leavesOut":[],"comparison"`) || !strings.Contains(body, `"radiusM":2000`) {
		t.Errorf("a circle: %s", body)
	}
	// The answer around a position says none of it.
	f.charging = chargingAnswer()
	body = do(t, h, http.MethodGet, "/v1/charging-options?at=52.52,13.405", bearer).Body.String()
	for _, no := range []string{`"area"`, `"ranking"`, `"bestPrice"`, `"ags"`, `"powerClass"`} {
		if strings.Contains(body, no) {
			t.Errorf("the default answer has %s", no)
		}
	}
	if !strings.Contains(body, `"nextCursor":null`) {
		t.Error("the default answer has a cursor")
	}
}

func TestATownOrAPositionIsAsked(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004", "FR-ENERGY-002")
	f := everyAnswer()
	h := featureHandler(t, config.Defaults(), f, nil)
	const at, town = "at=52.52,13.405", "ags=05315000"
	for _, q := range []string{
		"charging-options", "charging-options?" + at + "&" + town, "charging-options?" + town + "&radius_m=500", "charging-options?ags=5315", "charging-options?at=91,0",
		"charging-options?" + town + "&sort=price", "charging-options?" + town + "&sort=cheap", "charging-options?" + town + "&power_class=slow",
		"charging-options?" + town + "&cursor=0&only_available=true", "charging-options?" + town + "&cursor=x",
		"charging-options?" + town + "&group=place", "charging-options?" + at + "&sort=power&access=all", "charging-options?" + at + "&power_class=ac&group=place",
		"fuel-options", "fuel-options?" + at + "&" + town, "fuel-options?" + town + "&radius_m=5000", "fuel-options?" + town + "&limit=11",
	} {
		if w := do(t, h, http.MethodGet, "/v1/"+q, bearer); w.Code != http.StatusBadRequest && w.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d", q, w.Code)
		}
	}
	for _, q := range []string{town, at + "&sort=distance&group=place", town + "&access=public", at + "&cursor=0", at + "&sort=price&power_class=from_150"} {
		if w := do(t, h, http.MethodGet, "/v1/charging-options?"+q, bearer); w.Code != http.StatusOK {
			t.Errorf("%s: %d %s", q, w.Code, w.Body)
		}
	}
	if !f.gotCharge.Paged && f.gotCharge.Sort != energy.SortPrice {
		t.Errorf("asked %+v", f.gotCharge)
	}
}

func TestWhatTheIndexCannotAnswer(t *testing.T) {
	f := everyAnswer()
	h := featureHandler(t, config.Defaults(), f, nil)
	for _, c := range []struct {
		err    error
		status int
		slug   string
	}{
		{energy.ErrIndexNotComputed, http.StatusServiceUnavailable, "not-ready"},
		{energy.ErrUnknownTown, http.StatusNotFound, "not-found"},
		{features.ErrCommercialUse, http.StatusForbidden, "source-not-permitted"},
	} {
		f.err = c.err
		for _, path := range []string{"/v1/charging-options?ags=05315000", "/v1/fuel-options?ags=05315000", "/v1/catalogue/charging?min_kw=150"} {
			w := do(t, h, http.MethodGet, path, bearer)
			assertProblem(t, w, c.status, c.slug)
			if got := w.Header().Get("Retry-After"); (got != "") != (c.status == http.StatusServiceUnavailable) {
				t.Errorf("%s: Retry-After %q", c.slug, got)
			}
		}
	}
}

func TestATownsFuelAnswer(t *testing.T) {
	req.Covers(t, "FR-ENERGY-002")
	f := everyAnswer()
	f.fuel = features.FuelStations{Answer: features.Answer[energy.FuelStation]{Items: []energy.FuelStation{{ID: "f1", Family: "src-gamma-energy"}}, Families: []provenance.Family{fresh}, At: fixedNow},
		Town: &features.FuelTownAnswer{EnergyTown: features.EnergyTown{AGS: "05315000", Name: "Köln", At: geo.Point{Lat: 50.94, Lon: 6.96}}, Stations: 105, Families: []string{"src-gamma-energy"}}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/fuel-options?ags=05315000&limit=10", bearer)
	if w.Code != http.StatusOK || f.gotFuel.AGS != "05315000" || f.gotFuel.Limit != 10 {
		t.Fatalf("status %d asked %+v: %s", w.Code, f.gotFuel, w.Body)
	}
	for _, want := range []string{
		`"town":{"ags":"05315000","name":"Köln","location":{"lat":50.94,"lon":6.96},"stations":105,"sourceFamilies":["src-gamma-energy"],"leavesOut":[]}`,
		`"at":{"lat":50.94,"lon":6.96},"radiusM":0,"ags":"05315000"`, `"osmWithoutPrice":[]`,
	} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("answer lacks %s: %s", want, w.Body)
		}
	}
	f.fuel.Town = nil
	if body := do(t, h, http.MethodGet, "/v1/fuel-options?at=50.1,8.6", bearer).Body.String(); strings.Contains(body, `"town"`) || strings.Contains(body, `"ags"`) {
		t.Errorf("around a position: %s", body)
	}
}

func TestTheCatalogueOfStrongSitesAndTownCounts(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	f := everyAnswer()
	n, m := 851, 0
	f.objects.page = catalogue.Page{Total: 1, Items: []catalogue.Entry{{Slug: "koeln", ChargingSites: &n, FuelStations: &m}, {Slug: "leer"}}}
	h := featureHandler(t, config.Defaults(), f, nil)
	if w := do(t, h, http.MethodGet, "/v1/catalogue/charging?min_kw=150&min_points=8&limit=5", bearer); w.Code != http.StatusOK || f.objects.gotPage != (catalogue.Query{Kind: catalogue.Charging, Limit: 5, MinKw: 150, MinPoints: 8}) {
		t.Errorf("asked %+v: %d", f.objects.gotPage, w.Code)
	}
	body := do(t, h, http.MethodGet, "/v1/catalogue/places", bearer).Body.String()
	if !strings.Contains(body, `"chargingSites":851,"fuelStations":0`) || strings.Count(body, `"chargingSites"`) != 1 {
		t.Errorf("places: %s", body)
	}
	for _, path := range []string{"/v1/catalogue/places?min_kw=150", "/v1/catalogue/fuel?min_points=0", "/v1/catalogue/charging?min_kw=-1", "/v1/catalogue/charging?min_points=1001"} {
		if w := do(t, h, http.MethodGet, path, bearer); w.Code != http.StatusBadRequest && w.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
}

// Where a source's terms say that the credit stands at the data, each of its
// attribution lines says so, and the list of sources with the words.
func TestACreditSaysWhereItHasToStand(t *testing.T) {
	req.Covers(t, "LIC-010")
	defer answers.Use(answers.Use(answerseed.Set(answers.Registered{Source: "src-alpha-energy", Answers: []byte(`{"credit_placement": "at_data", "credit_placement_basis": "in unmittelbarer Nähe"}`)})))
	f := everyAnswer()
	f.sources = []features.ListedSource{{Shown: true, Family: provenance.Family{NeverStale: true, Source: access.Source{Family: "src-alpha-energy", Licence: "x", LicenceURL: "https://example.org/x"}}}}
	f.sourcesMeta = features.Answer[struct{}]{At: fixedNow}
	f.charging.Families = []provenance.Family{{Source: access.Source{Family: "src-alpha-energy", Licence: "x", LicenceURL: "https://example.org/x"}}, {Source: access.Source{Family: "src-beta-energy", Licence: "x", LicenceURL: "https://example.org/x"}}}
	h := featureHandler(t, config.Defaults(), f, nil)
	if body := do(t, h, http.MethodGet, "/v1/sources", bearer).Body.String(); !strings.Contains(body, `"creditPlacement":"at_data","creditPlacementBasis":"in unmittelbarer Nähe"`) {
		t.Errorf("sources: %s", body)
	}
	body := do(t, h, http.MethodGet, "/v1/charging-options?at=52.52,13.405", bearer).Body.String()
	if strings.Count(body, `"creditPlacement":"at_data"`) != 1 || strings.Count(body, `"creditPlacement":null`) != 1 {
		t.Errorf("attribution: %s", body)
	}
}
