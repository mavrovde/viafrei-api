package httpapi_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/buildinfo"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func (f *fakeFeatures) FuelNational(_ context.Context, key access.Record, window time.Duration, minStations int) (energy.FuelNational, error) {
	f.record(func() { f.gotKey, f.fnWindow, f.fnMin = key, window, minStations })
	return f.fuelNational, f.fuelNatErr
}

// nationalAnswer is a figure of two grades, as energy.BuildFuelNational
// builds it: e10's cheapest station's town names a Gemeinde with a slug,
// e5's names none; diesel was sampled too thinly and is left out.
func nationalAnswer() energy.FuelNational {
	s := func(v string) *string { return &v }
	from, to, seen := fixedNow.Add(-28*time.Minute), fixedNow.Add(-time.Minute), fixedNow.Add(-10*time.Minute)
	rows := []energy.FuelSummaryRow{
		{Product: "diesel", Price: s("1.599"), Median: s("1.659"), StationCount: 99, ObservedAt: &seen, WindowFrom: &from, WindowTo: &to},
		{Product: "e10", Price: s("1.689"), Median: s("1.739"), StationCount: 140, Brand: s("Musterbrand"), Name: s("Muster Tankstelle"), Street: s("Musterstraße"),
			HouseNo: s("1"), Postcode: s("99999"), City: s("Musterstadt"), TownPlaces: []energy.FuelTown{{AGS: "99999999", Name: "Musterstadt"}},
			ObservedAt: &seen, WindowFrom: &from, WindowTo: &to},
		{Product: "e5", Price: s("1.749"), Median: s("1.799"), StationCount: 100, Name: s("Zweite"), City: s("Anderswo"), ObservedAt: &seen, WindowFrom: &from, WindowTo: &to},
	}
	n := energy.BuildFuelNational(rows, 6*time.Hour, 100)
	n.At = fixedNow
	slug := "musterstadt"
	n.Towns()[0].Slug = &slug
	n.Credits = []provenance.Family{
		{Source: access.Source{Family: "tankerkoenig", Domain: "energy", AttributionText: energy.FuelBoardAttribution, Licence: "CC BY 4.0", LicenceURL: "https://creativecommons.org/licenses/by/4.0/"}},
		{Source: access.Source{Family: "bkg_gvisys", Domain: "places", AttributionText: energy.FuelBoardGazetteerText, Licence: "dl-de/by-2-0", LicenceURL: "https://www.govdata.de/dl-de/by-2-0"}},
	}
	return n
}

// nationalKeys are every key the national figure may carry: nothing else
// (no id, position, series, label, Land or ranking).
var nationalKeys = map[string]bool{
	"data": true, "meta": true, "links": true, "self": true,
	"grades": true, "grade": true, "medianEur": true, "cheapestEur": true, "stations": true, "observedFrom": true, "observedTo": true, "windowSeconds": true,
	"cheapest": true, "brand": true, "name": true, "street": true, "houseNo": true, "postcode": true, "city": true, "town": true, "ags": true, "slug": true, "observedAt": true,
	"credits": true, "family": true, "domain": true, "publisher": true, "text": true, "licence": true, "licenceUrl": true, "shareAlike": true,
	"shareAlikeOffer": true, "termsUrl": true, "sourceUrl": true, "creditPlacement": true,
	"requestId": true, "generatedAt": true, "language": true, "attribution": true, "attributionUrl": true, "notes": true, "purpose": true,
}

// The figure states each grade sampled widely enough with its median, its
// cheapest price and station, its sample and window; the credits and the
// MTS-K note each once, the register's strings verbatim; kept by no cache.
func TestFuelNationalAnswer(t *testing.T) {
	req.Covers(t, "FR-ENERGY-008")
	f := everyAnswer()
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/fuel/national", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("%d: %s", w.Code, w.Body.String())
	}
	if cc := w.Header().Get("Cache-Control"); cc != "private, no-store" {
		t.Errorf("Cache-Control %q", cc)
	}
	for _, h := range []string{"ETag", "Last-Modified"} {
		if v, ok := w.Header()[h]; ok {
			t.Errorf("%s %q", h, v)
		}
	}
	if v := w.Header().Values("Vary"); !slices.Equal(v, []string{"Accept-Encoding"}) {
		t.Errorf("Vary %q", v)
	}
	if f.fnWindow != 6*time.Hour || f.fnMin != 100 {
		t.Errorf("window %v, least sample %d: want fuel.national_window and fuel.national_min_stations", f.fnWindow, f.fnMin)
	}
	body := decode(t, w)
	meta, _ := body["meta"].(map[string]any)
	attr, _ := meta["attribution"].([]any)
	if !slices.Equal(attr, []any{"Tankstellenpreise: Tankerkönig.de — MTS-K, CC BY 4.0, bearbeitet", energy.FuelBoardGazetteerText}) ||
		meta["attributionUrl"] != "https://creativecommons.tankerkoenig.de" || meta["generatedAt"] != "2026-03-29T01:30:00Z" {
		t.Errorf("meta %v", meta)
	}
	notes, _ := meta["notes"].(map[string]any)
	if len(notes) != 1 || notes["purpose"] != "Hinweis zu den Kraftstoffpreisdaten (MTS-K): Diese Daten dürfen ausschließlich zum Zweck der Verbraucherinformation verwendet werden; daher ist insbesondere eine Verwendung der Daten zur Information der Mineralölwirtschaft und/oder ihrer IT-Dienstleister nicht erlaubt." {
		t.Errorf("notes %v", notes)
	}
	if n := strings.Count(w.Body.String(), "Verbraucherinformation"); n != 1 {
		t.Errorf("the note is stated %d times", n)
	}
	credits, _ := meta["credits"].([]any)
	if len(credits) != 2 || credits[0].(map[string]any)["family"] != "tankerkoenig" || credits[1].(map[string]any)["family"] != "bkg_gvisys" {
		t.Errorf("credits %v", credits)
	}
	data, _ := body["data"].(map[string]any)
	grades, _ := data["grades"].([]any)
	if len(grades) != 2 || data["windowSeconds"] != 21600.0 {
		t.Fatalf("data %v", data)
	}
	e10, _ := grades[0].(map[string]any)
	cheap, _ := e10["cheapest"].(map[string]any)
	town, _ := cheap["town"].(map[string]any)
	if e10["grade"] != "e10" || e10["medianEur"] != "1.739" || e10["cheapestEur"] != "1.689" || e10["stations"] != 140.0 ||
		e10["observedFrom"] != "2026-03-29T01:02:00Z" || e10["observedTo"] != "2026-03-29T01:29:00Z" ||
		cheap["brand"] != "Musterbrand" || cheap["name"] != "Muster Tankstelle" || cheap["street"] != "Musterstraße" || cheap["houseNo"] != "1" ||
		cheap["postcode"] != "99999" || cheap["city"] != "Musterstadt" || cheap["observedAt"] != "2026-03-29T01:20:00Z" ||
		town["ags"] != "99999999" || town["name"] != "Musterstadt" || town["slug"] != "musterstadt" {
		t.Errorf("e10 %v", e10)
	}
	e5, _ := grades[1].(map[string]any)
	if c5, _ := e5["cheapest"].(map[string]any); e5["grade"] != "e5" || e5["stations"] != 100.0 || c5["town"] != nil || c5["brand"] != nil {
		t.Errorf("e5 %v", e5)
	}
	walkKeys(t, body, nationalKeys)
}

// walkKeys walks an answer for a key outside keys and for a value shaped
// like a uuid or a coordinate, but the request id.
func walkKeys(t *testing.T, v any, keys map[string]bool) {
	t.Helper()
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			if !keys[k] {
				t.Errorf("stray key %q", k)
			}
			if k != "requestId" {
				walkKeys(t, e, keys)
			}
		}
	case []any:
		for _, e := range x {
			walkKeys(t, e, keys)
		}
	case string:
		if uuidShaped.MatchString(x) || coordShaped.MatchString(x) {
			t.Errorf("value %q is shaped like an id or a position", x)
		}
	case float64:
		if x != float64(int64(x)) {
			t.Errorf("number %v is shaped like a position", x)
		}
	}
}

// The walk refuses what it is there to refuse.
func TestWalkKeysRefusesIdsAndPositions(t *testing.T) {
	for _, v := range []any{
		map[string]any{"id": "x"},
		[]any{"0b1e8c52-5d3c-4b8e-9a4e-2f3c4d5e6f70"},
		map[string]any{"city": "50.1109"},
		map[string]any{"stations": 8.6821},
	} {
		inner := &testing.T{}
		walkKeys(inner, v, nationalKeys)
		if !inner.Failed() {
			t.Errorf("%v passed the walk", v)
		}
	}
}

// No grade sampled widely enough: an empty list, never an estimate, and the
// least sample is the setting's.
func TestFuelNationalStatesNoThinGrade(t *testing.T) {
	req.Covers(t, "FR-ENERGY-008")
	f := everyAnswer()
	f.fuelNational = energy.FuelNational{At: fixedNow, WindowS: 1800, Grades: []energy.FuelNationalGrade{}}
	cfg := config.Defaults()
	cfg.Fuel.NationalMinStations = 250
	cfg.Fuel.NationalWindow = 90 * time.Minute
	w := do(t, featureHandler(t, cfg, f, nil), http.MethodGet, "/v1/fuel/national", bearer)
	data, _ := decode(t, w)["data"].(map[string]any)
	if g, ok := data["grades"].([]any); w.Code != 200 || !ok || len(g) != 0 || f.fnMin != 250 || f.fnWindow != 90*time.Minute {
		t.Errorf("%d %v min %d window %v", w.Code, data, f.fnMin, f.fnWindow)
	}
}

// The figure takes nothing: a parameter or a body is refused 400, another
// method 405, another spelling of the path 404.
func TestFuelNationalTakesNothing(t *testing.T) {
	req.Covers(t, "FR-ENERGY-008")
	h := featureHandler(t, config.Defaults(), everyAnswer(), nil)
	for _, q := range []string{"?grade=e5", "?land=01", "?" + access.AcceptParameter + "=x", "?lang=de", "?limit=1"} {
		assertProblem(t, do(t, h, http.MethodGet, "/v1/fuel/national"+q, bearer), 400, "invalid-parameter")
	}
	r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/fuel/national", strings.NewReader("{}"))
	for k, vs := range bearer {
		r.Header[k] = vs
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	assertProblem(t, w, 400, "invalid-parameter")
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		assertProblem(t, do(t, h, m, "/v1/fuel/national", bearer), 405, "method-not-allowed")
	}
	for _, p := range []string{"/v1/fuel/national/", "/v1/Fuel/National", "/v1/fuel/NATIONAL"} {
		assertProblem(t, do(t, h, http.MethodGet, p, bearer), 404, "not-found")
	}
}

// No key or an unknown one is refused 401; a key the figure is not for 403
// source-not-permitted, never an empty 200; with the features off it is not
// served.
func TestFuelNationalRefusals(t *testing.T) {
	req.Covers(t, "FR-ENERGY-008", "SEC-030")
	for _, c := range []struct {
		err  error
		slug string
	}{{access.ErrMissing, "missing-key"}, {access.ErrInvalid, "invalid-key"}} {
		f := everyAnswer()
		h, err := httpapi.NewHandler(httpapi.Deps{Config: config.Defaults(), Build: buildinfo.Info{Version: "t", Commit: "c"}, ContractVersion: "0.1",
			Now: func() time.Time { return fixedNow }, Auth: &fakeAuth{err: c.err}, Sources: &fakeSources{register: fixtureRegister}, Features: f})
		if err != nil {
			t.Fatal(err)
		}
		assertProblem(t, do(t, h, http.MethodGet, "/v1/fuel/national", bearer), 401, c.slug)
		if f.fnMin != 0 {
			t.Errorf("%s: the figure was read", c.slug)
		}
	}
	f := everyAnswer()
	f.fuelNatErr = access.ErrNonePermitted
	h := featureHandlerAs(t, config.Defaults(), f, nil, noSiteScopes())
	assertProblem(t, do(t, h, http.MethodGet, "/v1/fuel/national", bearer), 403, "source-not-permitted")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/fuel/national", bearer), 404, "feature-disabled")
}
