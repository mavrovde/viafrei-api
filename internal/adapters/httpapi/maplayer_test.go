package httpapi_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/streets"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

func (f *fakeFeatures) MapMotorways(_ context.Context, key access.Record) (features.MapMotorwaysAnswer, error) {
	f.record(func() { f.gotKey = key })
	return f.mapLines, f.err
}

func (f *fakeFeatures) MapMotorwayStates(_ context.Context, key access.Record, hour *int) (features.MapMotorwayStatesAnswer, error) {
	f.record(func() { f.gotKey, f.gotHour = key, hour })
	return f.mapStates, f.err
}

func (f *fakeFeatures) MapStreets(_ context.Context, key access.Record, fr streets.Frame) (features.MapStreetsAnswer, error) {
	f.record(func() { f.gotKey, f.gotFrame = key, fr })
	return f.mapStreets, f.err
}

func (f *fakeFeatures) MapTowns(_ context.Context, key access.Record, q places.MapTownsQuery) (features.MapTownsAnswer, error) {
	f.record(func() { f.gotKey, f.gotTowns = key, q })
	return f.mapTowns, f.err
}

func (f *fakeFeatures) MapRailStations(_ context.Context, key access.Record) (features.MapRailStationsAnswer, error) {
	f.record(func() { f.gotKey = key })
	return f.mapStations, f.err
}

func (f *fakeFeatures) MapWeatherDistricts(_ context.Context, key access.Record, hour *int) (features.MapWeatherDistrictsAnswer, error) {
	f.record(func() { f.gotKey, f.gotHour = key, hour })
	return f.mapWeather, f.err
}

var lclFamily = provenance.Family{
	Source:     access.Source{Family: "src-lcl", Domain: "roads", Publisher: "P", AttributionText: "LCL", Licence: "L", LicenceURL: "https://licences.example/l"},
	StaleAfter: 24 * time.Hour, DataAsOf: tp(fixedNow.Add(-time.Hour)), Version: "l1",
}

func mapLinesAnswer() features.MapMotorwaysAnswer {
	return features.MapMotorwaysAnswer{
		Lines: []roads.MapLine{{Road: "A1", Chains: [][]roads.LatLon{{{Lat: 50.1234567, Lon: 7.1}, {Lat: 50.2, Lon: 7.2}}, {{Lat: 51, Lon: 8}, {Lat: 51.1, Lon: 8.1}}}}},
		Meta:  features.Answer[struct{}]{Families: []provenance.Family{lclFamily}, At: fixedNow}}
}

func TestMapMotorwaysIsAFeatureCollectionOfLines(t *testing.T) {
	f := everyAnswer()
	f.mapLines = mapLinesAnswer()
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/map/layers/motorways", bearer)
	body := w.Body.String()
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, body)
	}
	for _, want := range []string{`"data":{"type":"FeatureCollection","features":[{"type":"Feature"`,
		`"geometry":{"type":"MultiLineString","coordinates":[[[7.1,50.123457],[7.2,50.2]],[[8,51],[8.1,51.1]]]}`,
		`"properties":{"road":"A1"}`, `"attribution"`} {
		if !strings.Contains(body, want) {
			t.Errorf("answer lacks %s: %s", want, body)
		}
	}
	f.mapLines = features.MapMotorwaysAnswer{Lines: []roads.MapLine{}}
	if body = do(t, h, http.MethodGet, "/v1/map/layers/motorways", bearer).Body.String(); !strings.Contains(body, `"features":[]`) {
		t.Errorf("none: %s", body)
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/map/layers/motorways", bearer), 404, "feature-disabled")
	f.err = access.ErrNonePermitted
	assertProblem(t, do(t, h, http.MethodGet, "/v1/map/layers/motorways", bearer), 403, "source-not-permitted")
}

// The lines' validator is the location code list's version: a repeat is a
// 304 until the list is reloaded.
func TestMapMotorwaysRevalidatesByTheListsVersion(t *testing.T) {
	r := newCacheRig(t, config.Defaults(), "v1")
	r.versions.change(func(v *fakeVersions) { v.vs["src-lcl"] = "l1" })
	r.features.mapLines = mapLinesAnswer()
	url := "/v1/map/layers/motorways"
	etag := revalidates(t, r, url)
	r.clock.add(2 * time.Second)
	r.versions.change(func(v *fakeVersions) { v.vs["src-lcl"] = "l2" })
	r.features.mu.Lock()
	r.features.mapLines.Meta.Families[0].Version = "l2"
	r.features.mu.Unlock()
	answersAnew(t, r, url, etag, "a reloaded list")
}

func mapStatesAnswer() features.MapMotorwayStatesAnswer {
	jam, free := roads.MapJam, roads.MapFree
	at := time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC)
	return features.MapMotorwayStatesAnswer{
		Hours:     []roads.FrameHour{{Hour: 0, At: time.Date(2026, 3, 28, 23, 0, 0, 0, time.UTC)}, {Hour: 1, At: at}},
		ChangesAt: fixedNow.Truncate(time.Hour).Add(time.Hour),
		Roads: []features.MapMotorwayState{
			{Road: "A1", State: &jam, Works: true, Counts: &roads.SituationCounts{Jams: 2, Roadworks: 1}},
			{Road: "A2", State: &free, Counts: &roads.SituationCounts{}},
			{Road: "A3"},
		},
		Meta: features.Answer[struct{}]{Families: []provenance.Family{lclFamily}, At: fixedNow}}
}

func TestMotorwayStatesNowAndAtAnHour(t *testing.T) {
	f := everyAnswer()
	f.mapStates = mapStatesAnswer()
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/map/motorway-states", bearer)
	body := w.Body.String()
	if w.Code != http.StatusOK || f.gotHour != nil {
		t.Fatalf("status %d hour %v: %s", w.Code, f.gotHour, body)
	}
	for _, want := range []string{`"at":null`,
		`"hours":[{"hour":0,"at":"2026-03-28T23:00:00Z"},{"hour":1,"at":"2026-03-29T00:00:00Z"}]`,
		`{"road":"A1","state":"jam","works":true,"counts":{"closures":0,"jams":2,"warnings":0,"roadworks":1}}`,
		`{"road":"A2","state":"free","works":false,"counts":{"closures":0,"jams":0,"warnings":0,"roadworks":0}}`,
		`{"road":"A3","state":null,"works":false,"counts":null}`} {
		if !strings.Contains(body, want) {
			t.Errorf("answer lacks %s: %s", want, body)
		}
	}
	at := time.Date(2026, 3, 29, 0, 0, 0, 0, time.FixedZone("CET", 3600))
	f.mapStates.At = &at
	w = do(t, h, http.MethodGet, "/v1/map/motorway-states?hour=0", bearer)
	if body = w.Body.String(); w.Code != http.StatusOK || f.gotHour == nil || *f.gotHour != 0 || !strings.Contains(body, `"data":{"at":"2026-03-28T23:00:00Z"`) {
		t.Errorf("hour 0: %d %v %s", w.Code, f.gotHour, body)
	}
	for _, bad := range []string{"24", "-1", "x"} {
		assertProblem(t, do(t, h, http.MethodGet, "/v1/map/motorway-states?hour="+bad, bearer), 400, "invalid-parameter")
	}
	f.err = roads.ErrNoSuchHour
	assertProblem(t, do(t, h, http.MethodGet, "/v1/map/motorway-states?hour=5", bearer), 404, "not-found")
	f.err = access.ErrNonePermitted
	assertProblem(t, do(t, h, http.MethodGet, "/v1/map/motorway-states", bearer), 403, "source-not-permitted")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/map/motorway-states", bearer), 404, "feature-disabled")
}

// The states change with the clock at the next full hour, when the hours on
// offer move: a stored answer is not replayed past it.
func TestMotorwayStatesChangeAtTheNextFullHour(t *testing.T) {
	r := newCacheRig(t, config.Defaults(), "v1")
	r.versions.change(func(v *fakeVersions) { v.vs["src-lcl"] = "l1" })
	r.features.mapStates = mapStatesAnswer()
	url := "/v1/map/motorway-states"
	etag := revalidates(t, r, url)
	r.clock.add(31 * time.Minute) // fixedNow is 01:30 UTC: past 02:00
	r.features.mu.Lock()
	r.features.mapStates.ChangesAt = r.clock.now().Truncate(time.Hour).Add(time.Hour)
	r.features.mapStates.Hours = append(r.features.mapStates.Hours, roads.FrameHour{Hour: 3, At: time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC)})
	r.features.mu.Unlock()
	answersAnew(t, r, url, etag, "the next full hour")
}

// The rail-station layer revalidates by the register's version.
func TestMapRailStationsRevalidatesByTheRegistersVersion(t *testing.T) {
	r := newCacheRig(t, config.Defaults(), "v1")
	r.versions.change(func(v *fakeVersions) { v.vs["src-lcl"] = "l1" })
	r.features.mapStations = features.MapRailStationsAnswer{Stations: []transit.MapStation{{Slug: "berlin-hbf", Name: "Berlin Hbf", At: geo.Point{Lat: 52.5, Lon: 13.4}}},
		Meta: features.Answer[struct{}]{Families: []provenance.Family{lclFamily}, At: fixedNow}}
	url := "/v1/map/layers/rail-stations"
	etag := revalidates(t, r, url)
	r.clock.add(2 * time.Second)
	r.versions.change(func(v *fakeVersions) { v.vs["src-lcl"] = "l2" })
	r.features.mu.Lock()
	r.features.mapStations.Meta.Families[0].Version = "l2"
	r.features.mu.Unlock()
	answersAnew(t, r, url, etag, "a reloaded register")
}

func TestMapRailStationsIsAFeatureCollectionOfPoints(t *testing.T) {
	f := everyAnswer()
	f.mapStations = features.MapRailStationsAnswer{Stations: []transit.MapStation{{Slug: "berlin-hbf", Name: "Berlin Hbf", At: geo.Point{Lat: 52.5250839, Lon: 13.369402}}},
		Meta: features.Answer[struct{}]{Families: []provenance.Family{lclFamily}, At: fixedNow}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/map/layers/rail-stations", bearer)
	body := w.Body.String()
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, body)
	}
	for _, want := range []string{`"data":{"type":"FeatureCollection","features":[{"type":"Feature"`,
		`"geometry":{"type":"Point","coordinates":[13.369402,52.525084]}`,
		`"properties":{"slug":"berlin-hbf","name":"Berlin Hbf"}`, `"attribution"`} {
		if !strings.Contains(body, want) {
			t.Errorf("answer lacks %s: %s", want, body)
		}
	}
	f.mapStations = features.MapRailStationsAnswer{Stations: []transit.MapStation{}}
	if body = do(t, h, http.MethodGet, "/v1/map/layers/rail-stations", bearer).Body.String(); !strings.Contains(body, `"features":[]`) {
		t.Errorf("none: %s", body)
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/map/layers/rail-stations", bearer), 404, "feature-disabled")
	f.err = access.ErrNonePermitted
	assertProblem(t, do(t, h, http.MethodGet, "/v1/map/layers/rail-stations", bearer), 403, "source-not-permitted")
}

func mapWeatherAnswer() features.MapWeatherDistrictsAnswer {
	next := fixedNow.Add(20 * time.Minute)
	return features.MapWeatherDistrictsAnswer{ChangesAt: &next,
		Districts: []weather.District{{AGS: "09162", Level: 3, Events: []string{"FROST", "GLÄTTE"}}, {AGS: "11000", Level: 1, Events: []string{}}},
		Meta:      features.Answer[struct{}]{Families: []provenance.Family{lclFamily}, At: fixedNow}}
}

func TestMapWeatherDistrictsNowAndAtAnHour(t *testing.T) {
	f := everyAnswer()
	f.mapWeather = mapWeatherAnswer()
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/map/layers/weather-districts", bearer)
	body := w.Body.String()
	if w.Code != http.StatusOK || f.gotHour != nil {
		t.Fatalf("status %d hour %v: %s", w.Code, f.gotHour, body)
	}
	for _, want := range []string{`"data":{"type":"FeatureCollection","at":null,"features":[`,
		`{"type":"Feature","id":"09162","geometry":null,"properties":{"level":3,"events":["FROST","GLÄTTE"]}}`,
		`{"type":"Feature","id":"11000","geometry":null,"properties":{"level":1,"events":[]}}`, `"attribution"`} {
		if !strings.Contains(body, want) {
			t.Errorf("answer lacks %s: %s", want, body)
		}
	}
	at := time.Date(2026, 3, 29, 0, 0, 0, 0, time.FixedZone("CET", 3600))
	f.mapWeather = features.MapWeatherDistrictsAnswer{At: &at, Districts: []weather.District{}}
	w = do(t, h, http.MethodGet, "/v1/map/layers/weather-districts?hour=0", bearer)
	if body = w.Body.String(); w.Code != http.StatusOK || f.gotHour == nil || *f.gotHour != 0 ||
		!strings.Contains(body, `"data":{"type":"FeatureCollection","at":"2026-03-28T23:00:00Z","features":[]}`) {
		t.Errorf("hour 0: %d %v %s", w.Code, f.gotHour, body)
	}
	for _, bad := range []string{"24", "-1", "x"} {
		assertProblem(t, do(t, h, http.MethodGet, "/v1/map/layers/weather-districts?hour="+bad, bearer), 400, "invalid-parameter")
	}
	f.err = roads.ErrNoSuchHour
	assertProblem(t, do(t, h, http.MethodGet, "/v1/map/layers/weather-districts?hour=5", bearer), 404, "not-found")
	f.err = access.ErrNonePermitted
	assertProblem(t, do(t, h, http.MethodGet, "/v1/map/layers/weather-districts", bearer), 403, "source-not-permitted")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/map/layers/weather-districts", bearer), 404, "feature-disabled")
}

// The weather layer changes with the clock when a warning starts or ends: a
// stored answer is not replayed past it, and a revalidation after it with
// the same data versions but another layer answers anew.
func TestMapWeatherDistrictsChangeWhenAWarningEnds(t *testing.T) {
	r := newCacheRig(t, config.Defaults(), "v1")
	r.versions.change(func(v *fakeVersions) { v.vs["src-lcl"] = "l1" })
	r.features.mapWeather = mapWeatherAnswer()
	url := "/v1/map/layers/weather-districts"
	etag := revalidates(t, r, url)
	r.clock.add(21 * time.Minute)
	r.features.mu.Lock()
	// The severe warning ended; a weather warning stays in the Kreis.
	r.features.mapWeather.Districts = slices.Clone(r.features.mapWeather.Districts)
	r.features.mapWeather.Districts[0].Level = 1
	r.features.mapWeather.ChangesAt = nil
	r.features.mu.Unlock()
	answersAnew(t, r, url, etag, "a warning's end")
}

func TestMapTownsIsAFeatureCollectionOfPoints(t *testing.T) {
	f := everyAnswer()
	slug := "koeln"
	f.mapTowns = features.MapTownsAnswer{Towns: []places.MapTown{{AGS: "05315000", Name: "Köln", Slug: &slug, At: geo.Point{Lat: 50.9375001, Lon: 6.9602786}},
		{AGS: "05315999", Name: "Ohne", At: geo.Point{Lat: 50.9, Lon: 6.9}}},
		Meta: features.Answer[struct{}]{Families: []provenance.Family{lclFamily}, At: fixedNow}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/map/layers/towns", bearer)
	body := w.Body.String()
	if w.Code != http.StatusOK || f.gotTowns.Limit != places.MapTownsDefault || f.gotTowns.Box != nil || f.gotTowns.MinPopulation != 0 {
		t.Fatalf("status %d, asked %+v: %s", w.Code, f.gotTowns, body)
	}
	for _, want := range []string{`"data":{"type":"FeatureCollection","features":[{"type":"Feature"`,
		`"geometry":{"type":"Point","coordinates":[6.960279,50.9375]}`,
		`"properties":{"ags":"05315000","name":"Köln","slug":"koeln"}`, `"properties":{"ags":"05315999","name":"Ohne","slug":null}`, `"attribution"`} {
		if !strings.Contains(body, want) {
			t.Errorf("answer lacks %s: %s", want, body)
		}
	}
	if strings.Contains(body, "population") {
		t.Errorf("the population is answered: %s", body)
	}
	w = do(t, h, http.MethodGet, "/v1/map/layers/towns?bbox=6.5,50.5,7.5,51.2&min_population=100000&limit=12000", bearer)
	if w.Code != http.StatusOK || f.gotTowns.Limit != 12000 || f.gotTowns.MinPopulation != 100000 ||
		*f.gotTowns.Box != (places.Box{West: 6.5, South: 50.5, East: 7.5, North: 51.2}) {
		t.Fatalf("status %d, asked %+v: %s", w.Code, f.gotTowns, w.Body)
	}
	for _, q := range []string{"bbox=7.5,50.5,6.5,51.2", "bbox=6.5,51.2,7.5,50.5", "bbox=-181,50,7,51", "bbox=6,50,181,51", "bbox=6,-91,7,51", "bbox=6,50,7,91",
		"bbox=6,50,7", "bbox=a,b,c,d", "limit=0", "limit=12001", "min_population=-1"} {
		assertProblem(t, do(t, h, http.MethodGet, "/v1/map/layers/towns?"+q, bearer), 400, "invalid-parameter")
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/map/layers/towns", bearer), 404, "feature-disabled")
	f.err = access.ErrNonePermitted
	assertProblem(t, do(t, h, http.MethodGet, "/v1/map/layers/towns", bearer), 403, "source-not-permitted")
}

func TestMapStreetsAreTheFramesClasses(t *testing.T) {
	f := everyAnswer()
	d := "M 95.1 -445.2 L 96 -446"
	f.mapStreets = features.MapStreetsAnswer{Band: streets.Bands[0], Classes: []streets.Class{{Class: 2, Ways: 3, D: &d, Bytes: len(d)}},
		Meta: features.Answer[struct{}]{Families: []provenance.Family{lclFamily}, At: fixedNow}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/map/layers/streets?x=95&y=445&w=11.5&h=11.5", bearer)
	body := w.Body.String()
	if w.Code != http.StatusOK || f.gotFrame != (streets.Frame{X: 95, Y: 445, W: 11.5, H: 11.5}) {
		t.Fatalf("status %d, asked %+v: %s", w.Code, f.gotFrame, body)
	}
	for _, want := range []string{`"data":{"band":"place","classes":[{"class":2,"ways":3,"d":"M 95.1 -445.2 L 96 -446"}]}`, `"attribution"`} {
		if !strings.Contains(body, want) {
			t.Errorf("answer lacks %s: %s", want, body)
		}
	}
	f.mapStreets = features.MapStreetsAnswer{Band: streets.Bands[3], Classes: []streets.Class{}}
	if body := do(t, h, http.MethodGet, "/v1/map/layers/streets?x=0&y=0&w=640&h=870", bearer).Body.String(); !strings.Contains(body, `"data":{"band":"road","classes":[]}`) {
		t.Errorf("none: %s", body)
	}
	for _, q := range []string{"x=0&y=0&w=0&h=1", "x=0&y=0&w=1&h=1001", "x=-1001&y=0&w=1&h=1", "x=0&y=2001&w=1&h=1", "y=0&w=1&h=1", "x=a&y=0&w=1&h=1"} {
		assertProblem(t, do(t, h, http.MethodGet, "/v1/map/layers/streets?"+q, bearer), 400, "invalid-parameter")
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: access.ErrNonePermitted}, nil), http.MethodGet, "/v1/map/layers/streets?x=0&y=0&w=1&h=1", bearer), 403, "source-not-permitted")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/map/layers/streets?x=0&y=0&w=1&h=1", bearer), 404, "feature-disabled")
}
