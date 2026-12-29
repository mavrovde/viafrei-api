package httpapi_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

func (f *fakeFeatures) ResolvePlace(_ context.Context, key access.Record, text string) (features.ResolveAnswer, error) {
	f.record(func() { f.gotKey, f.gotResolve = key, text })
	return f.resolved, f.err
}

func TestResolvePlaceAnswer(t *testing.T) {
	f := &fakeFeatures{resolved: features.ResolveAnswer{Lang: "de", Meta: features.Answer[struct{}]{At: time.Date(2026, 3, 29, 1, 30, 0, 0, time.UTC)}, Resolution: places.Resolution{
		Kind: places.ResolvedPoint, Lat: 54.9, Lon: 8.3, Label: "Sylt (Ort), auch: Sylt (Insel)", PlaceKind: "city", Via: "gazetteer", AGS: "01054168",
		Alternatives: []places.Option{{Label: "Sylt (Insel)", Kind: "island"}},
	}}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/places/resolve?q=Sylt", bearer)
	if w.Code != http.StatusOK || f.gotResolve != "Sylt" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status %d (%s): %s", w.Code, f.gotResolve, w.Body)
	}
	data, _ := decode(t, w)["data"].(map[string]any)
	alts, _ := data["alternatives"].([]any)
	if data["name"] != "Sylt (Ort)" || data["districtCode"] != "01054168" || data["kind"] == "" || len(alts) != 1 {
		t.Errorf("data %v", data)
	}
	f.resolved.Resolution = places.Resolution{Kind: places.ResolvedPoint, Lat: 1, Lon: 1, Label: "Fulda-Nord (Anschlussstelle)", PlaceKind: "junction", Via: "poi"}
	data, _ = decode(t, do(t, h, http.MethodGet, "/v1/places/resolve?q=Fulda-Nord", bearer))["data"].(map[string]any)
	if data["districtCode"] != nil {
		t.Errorf("no key: %v", data)
	}
	if why, told := meta(t, decode(t, w))["unresolved"]; !told || why != nil {
		t.Errorf("a place given is unresolved: %v", why)
	}
	for why, r := range map[string]places.Resolution{
		"ambiguous":       {Kind: places.ResolvedCandidates},
		"outside_germany": {Kind: places.ResolvedNone, Reason: "outside_germany"},
		"not_found":       {Kind: places.ResolvedNone, Reason: "not_found"},
	} {
		f.resolved.Resolution = r
		if body := decode(t, do(t, h, http.MethodGet, "/v1/places/resolve?q=Neustadt", bearer)); body["data"] != nil || meta(t, body)["unresolved"] != why {
			t.Errorf("no one place: %v, %v, want %s", body["data"], meta(t, body)["unresolved"], why)
		}
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: access.ErrNonePermitted}, nil), http.MethodGet, "/v1/places/resolve?q=Sylt", bearer), 403, "source-not-permitted")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/places/resolve?q=Sylt", bearer), 404, "feature-disabled")
}

// Where no one place is given, the near ones stand apart as suggestions; a
// town says its Land and Kreis.
func TestResolvePlaceSuggestsAndSaysWhereATownLies(t *testing.T) {
	land, kreis := "Mecklenburg-Vorpommern", "Kreis Ludwigslust-Parchim"
	f := &fakeFeatures{resolved: features.ResolveAnswer{Lang: "de", Resolution: places.Resolution{Kind: places.ResolvedNone, Reason: "not_found",
		Suggestions: []places.Option{{Label: "Wienhausen", Kind: "city", Lat: 52.5, Lon: 10.1, AGS: "03351024"}, {Label: "Wiener Platz", Kind: "stop", Lat: 1, Lon: 2}}}}}
	h := featureHandler(t, config.Defaults(), f, nil)
	body := decode(t, do(t, h, http.MethodGet, "/v1/places/resolve?q=Wien", bearer))
	all, _ := meta(t, body)["suggestions"].([]any)
	if body["data"] != nil || len(all) != 2 {
		t.Fatalf("%v", body)
	}
	town, _ := all[0].(map[string]any)
	stop, _ := all[1].(map[string]any)
	at, _ := town["location"].(map[string]any)
	if town["name"] != "Wienhausen" || town["kind"] != "municipality" || town["districtCode"] != "03351024" || at["lat"] != 52.5 || at["lon"] != 10.1 || stop["kind"] != "stop" || stop["districtCode"] != nil {
		t.Errorf("suggestions %v", all)
	}
	f.resolved.Resolution = places.Resolution{Kind: places.ResolvedPoint, Label: "Rom", PlaceKind: "city", AGS: "13076120", LandName: &land, Kreis: &kreis}
	body = decode(t, do(t, h, http.MethodGet, "/v1/places/resolve?q=Rom", bearer))
	data, _ := body["data"].(map[string]any)
	if none, _ := meta(t, body)["suggestions"].([]any); data["state"] != land || data["kreis"] != kreis || none == nil || len(none) != 0 {
		t.Errorf("a town: %v", body)
	}
}

// The place search marks each row as bearing the name or only similar to it,
// and searches by the name without the home country.
func TestThePlaceSearchMarksWhatBearsTheName(t *testing.T) {
	f := everyAnswer()
	f.places = features.Answer[places.Place]{Items: []places.Place{{ID: "1", Name: "Rom", Kind: "municipality"}, {ID: "2", Name: "Rommerz", Kind: "municipality"}}}
	h := featureHandler(t, config.Defaults(), f, nil)
	for _, q := range []string{"rom", "Rom,%20Deutschland"} {
		body := decode(t, do(t, h, http.MethodGet, "/v1/places?q="+q, bearer))
		data, _ := body["data"].([]any)
		if len(data) != 2 || data[0].(map[string]any)["match"] != "exact" || data[1].(map[string]any)["match"] != "similar" {
			t.Errorf("%s: %v", q, data)
		}
	}
	if f.gotPlaces.Text != "Rom" {
		t.Errorf("searched by %q", f.gotPlaces.Text)
	}
}
