package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// statesFake is what the fake answers for one Land's sections.
type statesFake struct {
	warnings []weather.StateWarning
	alerts   features.StateAlertsAnswer
	facts    features.StateFactsAnswer
	meta     features.Answer[struct{}]
	gotLand  string
	gotLimit int
}

func (f *fakeFeatures) StateWarnings(_ context.Context, _ access.Record, land string) ([]weather.StateWarning, features.Answer[struct{}], error) {
	f.record(func() { f.states.gotLand = land })
	return f.states.warnings, f.states.meta, f.err
}

func (f *fakeFeatures) StateAlerts(_ context.Context, _ access.Record, land string, limit int) (features.StateAlertsAnswer, error) {
	f.record(func() { f.states.gotLand, f.states.gotLimit = land, limit })
	return f.states.alerts, f.err
}

func (f *fakeFeatures) StateFacts(_ context.Context, _ access.Record, state string) (features.StateFactsAnswer, error) {
	f.record(func() { f.states.gotLand = state })
	return f.states.facts, f.err
}

func TestStateFactsStateTheLandAndItsTownsWithTheirLamps(t *testing.T) {
	area, pop, slug, delay := 34112.65, 1084000, "koeln", 1800
	f := everyAnswer()
	f.states.facts = features.StateFactsAnswer{State: "05", AreaKm2: &area, Neighbours: []string{"03", "06", "07"}, Situations: features.TownSituationsRead,
		Capitals: []places.LandCapital{{Capital: places.Capital{Name: "Düsseldorf", AGS: "05111000"}, ID: "7", Slug: &slug},
			{Capital: places.Capital{Name: "Fernstadt", AGS: "05999000"}}},
		Towns: []places.LandTown{
			{ID: "1", AGS: "05315000", Name: "Köln", Population: &pop, Slug: &slug, Counts: &places.TownCounts{Closures: 0, Jams: 2, Roadworks: 18, WorstJamDelayS: &delay}},
			{ID: "2", AGS: "05111000", Name: "Düsseldorf", Counts: &places.TownCounts{}},
			{ID: "3", AGS: "05913000", Name: "Dortmund"},
		},
		Extent: &places.LandExtent{Lat0: 50.3, Lon0: 5.9, Lat1: 52.5, Lon1: 9.4}}
	body := decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/states/05/facts", bearer))
	data, _ := body["data"].(map[string]any)
	caps, _ := data["capitals"].([]any)
	cities, _ := data["cities"].([]any)
	if f.states.gotLand != "05" || data["state"] != "05" || data["areaKm2"] != 34112.65 || len(caps) != 2 || len(cities) != 3 || data["citySituations"] != "read" ||
		strings.Join(func() (o []string) {
			for _, n := range data["neighbours"].([]any) {
				o = append(o, n.(string))
			}
			return o
		}(), ",") != "03,06,07" {
		t.Fatalf("data %v", data)
	}
	if e, _ := data["extent"].(map[string]any); e["lat0"] != 50.3 || e["lon0"] != 5.9 || e["lat1"] != 52.5 || e["lon1"] != 9.4 {
		t.Errorf("extent %v", data["extent"])
	}
	c0, c1 := caps[0].(map[string]any), caps[1].(map[string]any)
	if c0["id"] != "7" || c0["slug"] != "koeln" || c0["name"] != "Düsseldorf" || c1["id"] != nil || c1["slug"] != nil || c1["ags"] != "05999000" {
		t.Errorf("capitals %v", caps)
	}
	koeln, dus, dort := cities[0].(map[string]any), cities[1].(map[string]any), cities[2].(map[string]any)
	counts, _ := koeln["counts"].(map[string]any)
	if koeln["lamp"] != "red" || koeln["population"] != 1084000.0 || counts["jams"] != 2.0 || counts["roadworks"] != 18.0 || koeln["slug"] != "koeln" {
		t.Errorf("Köln %v", koeln)
	}
	if dus["lamp"] != "green" || dus["population"] != nil || dus["slug"] != nil {
		t.Errorf("Düsseldorf %v", dus)
	}
	// Not read: null, never left out.
	for _, k := range []string{"lamp", "counts"} {
		if v, ok := dort[k]; !ok || v != nil {
			t.Errorf("Dortmund %s: %v", k, dort)
		}
	}
	f.states.facts = features.StateFactsAnswer{State: "05", Situations: features.TownSituationsNotFresh}
	data, _ = decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/states/05/facts", bearer))["data"].(map[string]any)
	if v, ok := data["extent"]; !ok || v != nil {
		t.Errorf("no extent: %v", data)
	}
	if v, ok := data["areaKm2"]; !ok || v != nil || data["citySituations"] != "not_fresh" || len(data["cities"].([]any)) != 0 || len(data["capitals"].([]any)) != 0 || len(data["neighbours"].([]any)) != 0 {
		t.Errorf("withheld %v", data)
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/states/17/facts", bearer), 400, "invalid-parameter")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/states/05/facts", bearer), 404, "feature-disabled")
	f.err = access.ErrNonePermitted
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/states/05/facts", bearer), 403, "source-not-permitted")
}

func TestStateWeatherWarnings(t *testing.T) {
	f := everyAnswer()
	ev := "STURMBÖEN"
	until := time.Date(2026, 3, 30, 14, 0, 0, 0, time.FixedZone("x", 7200))
	f.states.warnings = []weather.StateWarning{{Event: &ev, Level: 3, Notices: 2, Cells: 5, Until: &until, Families: []string{"f"}}, {Level: 1, Notices: 1, Cells: 1}}
	f.states.meta = features.Answer[struct{}]{Families: []provenance.Family{fresh}, At: fixedNow}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/states/09/weather", bearer)
	body := w.Body.String()
	if w.Code != http.StatusOK || f.states.gotLand != "09" {
		t.Fatalf("status %d land %q: %s", w.Code, f.states.gotLand, body)
	}
	for _, want := range []string{`"state":"09"`, `{"event":"STURMBÖEN","level":3,"notices":2,"cells":5,"until":"2026-03-30T12:00:00Z"}`, `{"event":null,"level":1,"notices":1,"cells":1,"until":null}`} {
		if !strings.Contains(body, want) {
			t.Errorf("answer lacks %s: %s", want, body)
		}
	}
	f.states.warnings = nil
	if w := do(t, h, http.MethodGet, "/v1/states/09/weather", bearer); !strings.Contains(w.Body.String(), `"events":[]`) {
		t.Errorf("none: %s", w.Body.String())
	}
	assertProblem(t, do(t, h, http.MethodGet, "/v1/states/de/weather", bearer), 400, "invalid-parameter")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/states/09/weather", bearer), 404, "feature-disabled")
	f.err = access.ErrNonePermitted
	assertProblem(t, do(t, h, http.MethodGet, "/v1/states/09/weather", bearer), 403, "source-not-permitted")
}

func TestStateServiceAlerts(t *testing.T) {
	f := everyAnswer()
	until := time.Date(2026, 3, 30, 14, 0, 0, 0, time.FixedZone("x", 3600))
	f.states.alerts = features.StateAlertsAnswer{
		Alerts: []transit.StateAlert{{Header: "Störung", Lines: []string{"S 1", "S 2"}, Until: &until, CarriedBy: []string{"sa", "sx"}}, {Header: "Streik", Lines: []string{}, CarriedBy: []string{"sa"}}},
		Total:  7, Meta: features.Answer[struct{}]{Families: []provenance.Family{fresh}, At: fixedNow},
	}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/states/05/service-alerts", bearer)
	body := w.Body.String()
	if w.Code != http.StatusOK || f.states.gotLand != "05" || f.states.gotLimit != 5 {
		t.Fatalf("status %d land %q limit %d: %s", w.Code, f.states.gotLand, f.states.gotLimit, body)
	}
	for _, want := range []string{`"state":"05"`, `"total":7`, `{"header":"Störung","lines":["S 1","S 2"],"until":"2026-03-30T13:00:00Z","sourceFamilies":["sa","sx"]}`, `{"header":"Streik","lines":[],"until":null,"sourceFamilies":["sa"]}`} {
		if !strings.Contains(body, want) {
			t.Errorf("answer lacks %s: %s", want, body)
		}
	}
	if do(t, h, http.MethodGet, "/v1/states/05/service-alerts?limit=20", bearer); f.states.gotLimit != 20 {
		t.Errorf("limit %d", f.states.gotLimit)
	}
	assertProblem(t, do(t, h, http.MethodGet, "/v1/states/5/service-alerts", bearer), 400, "invalid-parameter")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/states/05/service-alerts", bearer), 404, "feature-disabled")
	f.err = access.ErrNonePermitted
	assertProblem(t, do(t, h, http.MethodGet, "/v1/states/05/service-alerts", bearer), 403, "source-not-permitted")
}

// TestEveryLandParameterTakesTheSixteenLaender (#152): a code that is no
// Land (00, 17, 99), or a region key that does not start with one, is refused
// with a 400 naming the parameter on every operation that takes a Land or a
// region key, never a believable all-clear; 01 and 16, the first and the last
// Land, are answered, and de where road-conditions takes the whole country.
func TestEveryLandParameterTakesTheSixteenLaender(t *testing.T) {
	h := featureHandler(t, config.Defaults(), watchAnswer(), nil)
	for _, c := range []struct {
		target    func(code string) string
		parameter string
		bad, good []string
	}{
		{func(c string) string { return "/v1/states/" + c + "/weather" }, "path.state", []string{"00", "17", "99", "1", "016", "de"}, []string{"01", "16"}},
		{func(c string) string { return "/v1/states/" + c + "/service-alerts" }, "path.state", []string{"00", "17", "99", "1", "016", "de"}, []string{"01", "16"}},
		{func(c string) string { return "/v1/states/" + c + "/road-conditions" }, "path.state", []string{"00", "17", "99", "1", "016"}, []string{"01", "16", "de"}},
		{func(c string) string { return "/v1/motorways?state=" + c }, "query.state", []string{"00", "17", "99", "1", "016"}, []string{"01", "16"}},
		{func(c string) string { return "/v1/transit-disruptions?area=" + c }, "query.area", []string{"00", "17", "99", "00315", "17000"}, []string{"01", "16", "05315"}},
		{func(c string) string { return "/v1/watch?kind=region&target=" + c }, "query.target", []string{"00", "17", "99", "00315", "17000"}, []string{"01", "16", "05315"}},
	} {
		for _, code := range c.bad {
			w := do(t, h, http.MethodGet, c.target(code), bearer)
			if assertProblem(t, w, http.StatusBadRequest, "invalid-parameter"); !strings.Contains(w.Body.String(), `"parameter":"`+c.parameter+`"`) {
				t.Errorf("%s: %s", c.target(code), w.Body)
			}
		}
		for _, code := range c.good {
			if w := do(t, h, http.MethodGet, c.target(code), bearer); w.Code != http.StatusOK {
				t.Errorf("%s: %d %s", c.target(code), w.Code, w.Body)
			}
		}
	}
}
