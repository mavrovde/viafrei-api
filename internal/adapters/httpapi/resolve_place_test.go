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

// The place search says that the text names a place abroad, beside the German
// places whose names hold it.
func TestThePlaceSearchSaysThatAPlaceIsAbroad(t *testing.T) {
	h := featureHandler(t, config.Defaults(), everyAnswer(), nil)
	for q, want := range map[string]bool{"Wien": true, "Z%C3%BCrich": true, "Rom": true, "Wienhausen": false, "Pr%C3%A4g": false, "Rom,%20Deutschland": false, "Salzburg,%20Germany": false,
		"Krakow": false, "Krakow,%20Poland": true, "Krakow,%20Polen": true, "Amsterdam,%20The%20Netherlands": true, "London,%20Great%20Britain": true} {
		w := do(t, h, http.MethodGet, "/v1/places?q="+q, bearer)
		if w.Code != http.StatusOK || meta(t, decode(t, w))["namesAbroad"] != want {
			t.Errorf("%s: %d, want namesAbroad %t: %s", q, w.Code, want, w.Body)
		}
	}
}
