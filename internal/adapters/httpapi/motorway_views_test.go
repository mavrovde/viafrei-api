package httpapi_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

func TestTheTimelineStatesEveryHourOfToday(t *testing.T) {
	sub := "Köln -> Frankfurt"
	start := time.Date(2026, 3, 28, 23, 0, 0, 0, time.UTC)
	f := &fakeFeatures{timeline: features.TimelineAnswer{Timeline: roads.Timeline{Road: "A3", Day: "2026-03-29", Hours: []roads.TimelineHour{
		{Start: start, Hour: 0, Reached: true, Observed: true, Jams: 2, Items: []roads.TimelineJam{{Headline: "A3 | Stau", Subtitle: &sub}, {Headline: "A3 | Stau 2"}}},
		{Start: start.Add(time.Hour), Hour: 1, Reached: true, Items: []roads.TimelineJam{}},
	}}}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/motorways/a%203/timeline", bearer)
	if w.Code != http.StatusOK || f.gotMotorway != "A3" {
		t.Fatalf("status %d, asked %q: %s", w.Code, f.gotMotorway, w.Body)
	}
	data := decode(t, w)["data"].(map[string]any)
	hours := data["hours"].([]any)
	h0, h1 := hours[0].(map[string]any), hours[1].(map[string]any)
	items := h0["items"].([]any)
	first := items[0].(map[string]any)
	if data["road"] != "A3" || data["day"] != "2026-03-29" || h0["jams"] != 2.0 || h0["observed"] != true || h0["start"] != "2026-03-28T23:00:00Z" ||
		first["kind"] != "jam" || first["subtitle"] != sub || items[1].(map[string]any)["subtitle"] != nil ||
		h1["observed"] != false || h1["hour"] != 1.0 || len(h1["items"].([]any)) != 0 {
		t.Errorf("answer %v", data)
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: roads.ErrUnknownRoad}, nil), http.MethodGet, "/v1/motorways/A999/timeline", bearer), 404, "not-found")
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/B8/timeline", bearer), 400, "invalid-parameter")
}

func TestTheWeatherCardStatesEachWarningWithItsStretch(t *testing.T) {
	f := &fakeFeatures{mwWeather: motorwayWeatherAnswer()}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/motorways/a3/weather", bearer)
	if w.Code != http.StatusOK || f.gotMotorway != "A3" {
		t.Fatalf("status %d, asked %q: %s", w.Code, f.gotMotorway, w.Body)
	}
	data := decode(t, w)["data"].(map[string]any)
	ws := data["warnings"].([]any)
	first := ws[0].(map[string]any)
	warning, stretch, at := first["warning"].(map[string]any), first["stretch"].(map[string]any), first["location"].(map[string]any)
	if data["road"] != "A3" || len(ws) != 1 || warning["id"] != "dwd:1" || warning["hazard"] != "ice" || warning["level"] != 2.0 ||
		stretch["from"].(map[string]any)["name"] != "Köln-Ost" || stretch["to"].(map[string]any)["kind"] != "interchange" || at["lat"] != 50.96 {
		t.Errorf("answer %v", data)
	}
	f.mwWeather.Warnings[0].From, f.mwWeather.Warnings[0].To, f.mwWeather.Warnings[0].At = nil, nil, nil
	first = decode(t, do(t, h, http.MethodGet, "/v1/motorways/A3/weather", bearer))["data"].(map[string]any)["warnings"].([]any)[0].(map[string]any)
	if v, ok := first["stretch"]; !ok || v != nil {
		t.Errorf("no stretch: %v", first)
	}
	if v, ok := first["location"]; !ok || v != nil {
		t.Errorf("no location: %v", first)
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: roads.ErrUnknownRoad}, nil), http.MethodGet, "/v1/motorways/A999/weather", bearer), 404, "not-found")
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/B8/weather", bearer), 400, "invalid-parameter")
}
