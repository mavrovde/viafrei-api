package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

func TestTheTimelineStatesEveryHourOfToday(t *testing.T) {
	sub := "Köln -> Frankfurt"
	start := time.Date(2026, 3, 28, 23, 0, 0, 0, time.UTC)
	f := &fakeFeatures{timeline: features.TimelineAnswer{Timeline: roads.Timeline{Road: "A3", Day: "2026-03-29", Hours: []roads.TimelineHour{
		{Start: start, Hour: 0, Reached: true, Observed: true, Jams: 2, Items: []roads.TimelineJam{{Headline: "A3 | Stau", Subtitle: &sub}, {Headline: "Stau", HeadlineBy: roads.HeadlineByViaFrei}}},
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
		first["kind"] != "jam" || first["subtitle"] != sub || first["headlineBy"] != nil || items[1].(map[string]any)["subtitle"] != nil || items[1].(map[string]any)["headlineBy"] != "viafrei" ||
		h1["observed"] != false || h1["hour"] != 1.0 || len(h1["items"].([]any)) != 0 {
		t.Errorf("answer %v", data)
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: roads.ErrUnknownRoad}, nil), http.MethodGet, "/v1/motorways/A999/timeline", bearer), 404, "not-found")
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/B8/timeline", bearer), 400, "invalid-parameter")
}

func TestALandsTimelineStatesEveryHourOfToday(t *testing.T) {
	start := time.Date(2026, 3, 28, 23, 0, 0, 0, time.UTC)
	f := &fakeFeatures{timeline: features.TimelineAnswer{Timeline: roads.Timeline{Road: "16", Day: "2026-03-29", Hours: []roads.TimelineHour{
		{Start: start, Hour: 0, Reached: true, Observed: true, Jams: 1, Items: []roads.TimelineJam{{Headline: "A9 | Stau"}}},
	}}}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/states/16/timeline", bearer)
	if w.Code != http.StatusOK || f.states.gotLand != "16" {
		t.Fatalf("status %d, asked %q: %s", w.Code, f.states.gotLand, w.Body)
	}
	data := decode(t, w)["data"].(map[string]any)
	h0 := data["hours"].([]any)[0].(map[string]any)
	if data["state"] != "16" || data["day"] != "2026-03-29" || h0["jams"] != 1.0 || h0["observed"] != true || h0["items"].([]any)[0].(map[string]any)["headline"] != "A9 | Stau" {
		t.Errorf("answer %v", data)
	}
	assertProblem(t, do(t, h, http.MethodGet, "/v1/states/17/timeline", bearer), 400, "invalid-parameter")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/states/16/timeline", bearer), 404, "feature-disabled")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: access.ErrNonePermitted}, nil), http.MethodGet, "/v1/states/16/timeline", bearer), 403, "source-not-permitted")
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

func TestTheRoadWeatherCardStatesEachStationWithItsJunctionAndHours(t *testing.T) {
	ran, cls, air, rain := time.Date(2026, 3, 30, 9, 0, 0, 0, time.UTC), 4, -1.5, 0.2
	j := roads.Junction{ID: "58:1:1", Name: "Köln-Ost", Kind: "junction", Lat: 50.9, Lon: 7.0}
	f := &fakeFeatures{mwRoad: features.MotorwayRoadWeatherAnswer{Road: "A3", RoadWeather: roads.RoadWeather{RunAt: &ran, Stale: true, Available: true,
		Stations: []roads.PlacedStation{{Junction: &j, RoadStation: weather.RoadStation{ID: "S1", Name: "Probebrücke", Family: "rw", ForecastFamily: "rw_f",
			Location: geo.Point{Lat: 50.91, Lon: 7.01}, DistanceM: 40,
			Hours: []weather.RoadHour{{ValidAt: ran.Add(2 * time.Hour), RunAt: ran, Class: &cls, AirTempC: &air, RainMm: &rain}}}}}}}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/motorways/a3/road-weather", bearer)
	if w.Code != http.StatusOK || f.gotMotorway != "A3" {
		t.Fatalf("status %d, asked %q: %s", w.Code, f.gotMotorway, w.Body)
	}
	data := decode(t, w)["data"].(map[string]any)
	st := data["stations"].([]any)[0].(map[string]any)
	hour := st["hours"].([]any)[0].(map[string]any)
	if data["road"] != "A3" || data["stale"] != true || data["available"] != true || data["runAt"] != "2026-03-30T09:00:00Z" || st["id"] != "S1" || st["junction"].(map[string]any)["name"] != "Köln-Ost" ||
		st["distanceM"] != 40.0 || st["sourceFamily"] != "rw" || hour["roadCondition"] != 4.0 || hour["airTempC"] != -1.5 || hour["rainMm"] != 0.2 ||
		hour["validAtLocal"] != "2026-03-30T13:00:00+02:00" {
		t.Errorf("answer %v", data)
	}
	if v, ok := hour["snowMm"]; !ok || v != nil {
		t.Errorf("no snow: %v", hour)
	}
	f.mwRoad.Stations[0].Junction = nil
	st = decode(t, do(t, h, http.MethodGet, "/v1/motorways/A3/road-weather", bearer))["data"].(map[string]any)["stations"].([]any)[0].(map[string]any)
	if v, ok := st["junction"]; !ok || v != nil {
		t.Errorf("no junction: %v", st)
	}
	f.mwRoad = features.MotorwayRoadWeatherAnswer{Road: "A3", RoadWeather: roads.RoadWeather{Stations: []roads.PlacedStation{}}}
	data = decode(t, do(t, h, http.MethodGet, "/v1/motorways/A3/road-weather", bearer))["data"].(map[string]any)
	if v, ok := data["runAt"]; !ok || v != nil || len(data["stations"].([]any)) != 0 || data["available"] != false {
		t.Errorf("not offered: %v", data)
	}
	f.mwRoad.Available = true
	if data = decode(t, do(t, h, http.MethodGet, "/v1/motorways/A3/road-weather", bearer))["data"].(map[string]any); data["available"] != true || len(data["stations"].([]any)) != 0 {
		t.Errorf("no station along: %v", data)
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: roads.ErrUnknownRoad}, nil), http.MethodGet, "/v1/motorways/A999/road-weather", bearer), 404, "not-found")
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/B8/road-weather", bearer), 400, "invalid-parameter")
}

func TestTheCrossingsCardStatesEachMeetingMotorwayWithItsLamp(t *testing.T) {
	km, red, no := 12.5, roads.LampRed, "85"
	f := &fakeFeatures{mwCrossings: features.CrossingsAnswer{Road: "A3", Crossings: []roads.Crossing{{
		Junction: roads.Junction{ID: "58:1:1", Number: &no, Name: "Frankfurter Kreuz", Kind: "interchange", Lat: 50.05, Lon: 8.6}, Km: &km,
		Roads: []roads.CrossingRoad{
			{Road: "A5", Code: 7, At: roads.Junction{ID: "58:1:7", Name: "Frankfurter Kreuz", Kind: "interchange"}, Lamp: &red},
			{Road: "A66", Code: 8, At: roads.Junction{ID: "58:1:8", Kind: "triangle"}},
		}}},
		Related: []roads.Related{{Kind: roads.RelatedJoins, Road: "A5", Here: &roads.RelatedJunction{Code: 100, Lat: 50.09, Lon: 9},
			There: &roads.RelatedJunction{Code: 500, No: &no, Name: "Anfang"}, Lamp: &red}}}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/motorways/a3/crossings", bearer)
	// The road's related motorways are in meta, in the around answer's shape.
	if !strings.Contains(w.Body.String(), `"related":[{"kind":"joins","road":"A5","exitId":"58:1:100","lamp":"red","location":{"lat":50.09,"lon":9},"otherExit":{"exitId":"58:1:500","number":"85","name":"Anfang"},"lampStale":false,"gap":null}]`) {
		t.Errorf("related: %s", w.Body)
	}
	if w.Code != http.StatusOK || f.gotMotorway != "A3" {
		t.Fatalf("status %d, asked %q: %s", w.Code, f.gotMotorway, w.Body)
	}
	data := decode(t, w)["data"].([]any)
	c := data[0].(map[string]any)
	five, six := c["roads"].([]any)[0].(map[string]any), c["roads"].([]any)[1].(map[string]any)
	if len(data) != 1 || c["km"] != 12.5 || c["junction"].(map[string]any)["number"] != "85" || c["junction"].(map[string]any)["kind"] != "interchange" ||
		five["road"] != "A5" || five["lamp"] != "red" || five["junction"].(map[string]any)["id"] != "58:1:7" ||
		six["road"] != "A66" || six["junction"].(map[string]any)["name"] != "" {
		t.Errorf("answer %v", data)
	}
	if v, ok := six["lamp"]; !ok || v != nil {
		t.Errorf("no lamp: %v", six)
	}
	f.mwCrossings.Crossings[0].Km = nil
	c = decode(t, do(t, h, http.MethodGet, "/v1/motorways/A3/crossings", bearer))["data"].([]any)[0].(map[string]any)
	if v, ok := c["km"]; !ok || v != nil {
		t.Errorf("no km: %v", c)
	}
	f.mwCrossings = features.CrossingsAnswer{Road: "A3"}
	if w := do(t, h, http.MethodGet, "/v1/motorways/A3/crossings", bearer); len(decode(t, w)["data"].([]any)) != 0 || !strings.Contains(w.Body.String(), `"related":[]`) {
		t.Errorf("empty: %s", w.Body)
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: roads.ErrUnknownRoad}, nil), http.MethodGet, "/v1/motorways/A999/crossings", bearer), 404, "not-found")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: access.ErrNonePermitted}, nil), http.MethodGet, "/v1/motorways/A3/crossings", bearer), 403, "source-not-permitted")
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/B8/crossings", bearer), 400, "invalid-parameter")
}

// The motorway page's reads beside its conditions are refused with the
// features off.
func TestTheMotorwayPagesReadsAreRefusedWithTheFeaturesOff(t *testing.T) {
	off := featureHandler(t, config.Defaults(), nil, nil)
	for _, card := range []string{"timeline", "weather", "road-weather", "crossings", "plans"} {
		assertProblem(t, do(t, off, http.MethodGet, "/v1/motorways/A3/"+card, bearer), 404, "feature-disabled")
	}
}

func TestTheTownsCardStatesEachTownWithItsExitAndLamps(t *testing.T) {
	km, order, red, ags, pop, slug, site, region := 12.5, 3, roads.LampRed, "06412000", 750_000, "frankfurt-am-main", "https://frankfurt.de", "06"
	f := &fakeFeatures{mwPlaces: features.PlacesAlongAnswer{Road: "A3", Places: []roads.AlongPlace{{
		Place: places.Place{ID: "7", Name: "Frankfurt am Main", Kind: "municipality", Location: geo.Point{Lat: 50.1, Lon: 8.7}, Family: places.KreisFamily,
			OfficialKey: &ags, RegionCode: &region, Population: &pop, Slug: &slug},
		Exit:  roads.Junction{ID: "58:1:9", Name: "Frankfurt-Süd", Kind: "junction", Lat: 50.05, Lon: 8.6, Km: &km, Order: &order},
		ExitM: 4200, Website: &site,
		Roads: []roads.NeighbourRoad{{Road: "A3", Code: 9}, {Road: "A5", Code: 7, Lamp: &red}},
	}}}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/motorways/a3/places", bearer)
	if w.Code != http.StatusOK || f.gotMotorway != "A3" {
		t.Fatalf("status %d, asked %q: %s", w.Code, f.gotMotorway, w.Body)
	}
	data := decode(t, w)["data"].([]any)
	c := data[0].(map[string]any)
	e, ms := c["exit"].(map[string]any), c["motorways"].([]any)
	if len(data) != 1 || c["id"] != "7" || c["class"] != "big" || c["ags"] != ags || c["slug"] != slug || c["website"] != site || c["exitM"] != 4200.0 ||
		c["lamp"] != "red" || e["id"] != "58:1:9" || e["km"] != 12.5 || e["order"] != 3.0 || len(ms) != 2 ||
		ms[0].(map[string]any)["lamp"] != nil || ms[1].(map[string]any)["lamp"] != "red" {
		t.Errorf("answer %v", c)
	}
	f.mwPlaces.Places[0].Website, f.mwPlaces.Places[0].Roads = nil, []roads.NeighbourRoad{}
	c = decode(t, do(t, h, http.MethodGet, "/v1/motorways/A3/places", bearer))["data"].([]any)[0].(map[string]any)
	if v, ok := c["website"]; !ok || v != nil {
		t.Errorf("no website: %v", c)
	}
	if v, ok := c["lamp"]; !ok || v != nil {
		t.Errorf("no lamp: %v", c)
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: roads.ErrUnknownRoad}, nil), http.MethodGet, "/v1/motorways/A999/places", bearer), 404, "not-found")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: access.ErrNonePermitted}, nil), http.MethodGet, "/v1/motorways/A3/places", bearer), 403, "source-not-permitted")
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/B8/places", bearer), 400, "invalid-parameter")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/motorways/A3/places", bearer), 404, "feature-disabled")
}
