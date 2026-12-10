package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/streets"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
)

type mapFake struct {
	*fake
	lines                  []roads.MapLine
	now, frame             map[string]roads.SituationCounts
	linesErr, nowErr       error
	frameErr               error
	gotFams, gotRefs       []string
	gotNow, gotAt          time.Time
	gotFresh               time.Duration
	lineCalls, countsCalls int
	stations               []transit.MapStation
	towns                  []places.MapTown
	gotTowns               places.MapTownsQuery
	streetRows             []streets.Class
	gotFrame               streets.Frame
	districts              []weather.District
	next                   *time.Time
	layerErr               error
	streetsErr             error
	layerCalls             int
	gotLayerFams           []string
	facts                  *places.PositionFacts
	factsErr               error
	gotPosition            geo.Point
	centroid               *geo.Point
	centroidErr            error
	gotAGS                 string
	delays                 []transit.MapDelayStation
	gotChunk               int
}

// GemeindeCentroid answers centroid.
func (m *mapFake) GemeindeCentroid(_ context.Context, ags string) (*geo.Point, error) {
	m.gotAGS = ags
	return m.centroid, m.centroidErr
}

// PositionFacts answers facts, or a position in Germany when none are set.
func (m *mapFake) PositionFacts(_ context.Context, at geo.Point) (places.PositionFacts, error) {
	m.gotPosition = at
	if m.facts != nil {
		return *m.facts, m.factsErr
	}
	near := 1000.0
	return places.PositionFacts{Loaded: true, Inside: true, NearestM: &near}, m.factsErr
}

func (m *mapFake) MapStreets(_ context.Context, f streets.Frame) ([]streets.Class, error) {
	m.layerCalls++
	m.gotFrame = f
	if m.streetsErr != nil {
		return nil, m.streetsErr
	}
	return m.streetRows, m.layerErr
}

func (m *mapFake) MapTowns(_ context.Context, fams []string, q places.MapTownsQuery) ([]places.MapTown, error) {
	m.layerCalls++
	m.gotLayerFams, m.gotTowns = fams, q
	return m.towns, m.layerErr
}

func (m *mapFake) MapRailStations(_ context.Context, fams []string) ([]transit.MapStation, error) {
	m.layerCalls++
	m.gotLayerFams = fams
	return m.stations, m.layerErr
}

func (m *mapFake) MapWeatherDistricts(_ context.Context, fams []string, at time.Time) ([]weather.District, *time.Time, error) {
	m.layerCalls++
	m.gotLayerFams, m.gotNow = fams, at
	return slices.Clone(m.districts), m.next, m.layerErr
}

func (m *mapFake) MotorwayLines(context.Context) ([]roads.MapLine, error) {
	m.lineCalls++
	return m.lines, m.linesErr
}

func (m *mapFake) MotorwayCountsNow(_ context.Context, fams []string, now time.Time, fresh time.Duration) (map[string]roads.SituationCounts, error) {
	m.countsCalls++
	m.gotFams, m.gotNow, m.gotFresh = fams, now, fresh
	return m.now, m.nowErr
}

func (m *mapFake) MotorwayFrame(_ context.Context, refs []string, at time.Time) (map[string]roads.SituationCounts, error) {
	m.countsCalls++
	m.gotRefs, m.gotAt = refs, at
	return m.frame, m.frameErr
}

func newMap(t *testing.T) (*mapFake, *features.Service) {
	t.Helper()
	m := &mapFake{fake: &fake{reg: motorwayRegister}, lines: []roads.MapLine{
		{Road: "A1", Chains: [][]roads.LatLon{{{Lat: 50, Lon: 7}, {Lat: 51, Lon: 7}}}},
		{Road: "A3", Chains: [][]roads.LatLon{{{Lat: 50, Lon: 8}, {Lat: 51, Lon: 8}}}},
	}}
	s := features.New(features.Repositories{Register: m, MapLayers: m}, features.Settings{Language: "en", MotorwaySummaryFresh: 30 * time.Minute}, func() time.Time { return now })
	return m, s
}

func TestMapMotorwaysDrawsTheListsLines(t *testing.T) {
	m, s := newMap(t)
	ctx := context.Background()
	k := key("commercial", roadsScope, features.CorridorFamily, roads.MotorwayFamily)
	a, err := s.MapMotorways(ctx, k)
	if err != nil || len(a.Lines) != 2 || !slices.Equal(famNames(a.Meta.Families), []string{features.CorridorFamily}) || a.Meta.Partial {
		t.Fatalf("%+v %v", a, err)
	}
	// None drawn: none credited, an empty list.
	m.lines = nil
	if a, err = s.MapMotorways(ctx, k); err != nil || a.Lines == nil || len(a.Lines) != 0 || len(a.Meta.Families) != 0 {
		t.Fatalf("none: %+v %v", a, err)
	}
	m.linesErr = errStore
	if _, err = s.MapMotorways(ctx, k); !errors.Is(err, errStore) {
		t.Fatalf("store: %v", err)
	}
	// A key that may not read the list is refused unread.
	m.linesErr, m.lineCalls = nil, 0
	if _, err = s.MapMotorways(ctx, key("commercial", roadsScope, roads.MotorwayFamily)); !errors.Is(err, access.ErrNonePermitted) || m.lineCalls != 0 {
		t.Fatalf("not permitted: %v after %d reads", err, m.lineCalls)
	}
}

func stateOf(r features.MapMotorwayState) string {
	if r.State == nil {
		return r.Road + ":-"
	}
	return r.Road + ":" + string(*r.State)
}

func TestMapMotorwayStatesNowAreTheSummarys(t *testing.T) {
	m, s := newMap(t)
	ctx := context.Background()
	m.now = map[string]roads.SituationCounts{"A3": {Closures: 1, Roadworks: 1}, "A9": {Jams: 1}}
	k := key("commercial", roadsScope, features.CorridorFamily, roads.MotorwayFamily)
	a, err := s.MapMotorwayStates(ctx, k, nil)
	if err != nil {
		t.Fatal(err)
	}
	states := []string{stateOf(a.Roads[0]), stateOf(a.Roads[1])}
	if a.At != nil || len(a.Roads) != 2 || !slices.Equal(states, []string{"A1:-", "A3:closure"}) || a.Roads[0].Counts != nil || a.Roads[0].Works ||
		!a.Roads[1].Works || *a.Roads[1].Counts != m.now["A3"] {
		t.Fatalf("roads %v %+v", states, a)
	}
	if !m.gotNow.Equal(now) || m.gotFresh != 30*time.Minute || !slices.Contains(m.gotFams, roads.MotorwayFamily) {
		t.Errorf("asked %v %v %v", m.gotFams, m.gotNow, m.gotFresh)
	}
	// 03:30 CEST on the spring day: 00:00, 01:00 and 03:00 on offer, changing at 04:00.
	hours := []int{}
	for _, h := range a.Hours {
		hours = append(hours, h.Hour)
	}
	if !slices.Equal(hours, []int{0, 1, 3}) || !a.ChangesAt.Equal(time.Date(2026, 3, 29, 2, 0, 0, 0, time.UTC)) {
		t.Errorf("hours %v changing at %v", hours, a.ChangesAt)
	}
	if got := famNames(a.Meta.Families); !slices.Equal(got, []string{roads.MotorwayFamily, features.CorridorFamily}) || a.Meta.Partial {
		t.Errorf("credited %v partial %v", got, a.Meta.Partial)
	}
	// No road counted: Autobahn GmbH is not credited.
	m.now = map[string]roads.SituationCounts{"A9": {Jams: 1}}
	if a, err = s.MapMotorwayStates(ctx, k, nil); err != nil || stateOf(a.Roads[1]) != "A3:-" || !slices.Equal(famNames(a.Meta.Families), []string{features.CorridorFamily}) {
		t.Errorf("none counted: %+v %v", a, err)
	}
	m.nowErr = errStore
	if _, err = s.MapMotorwayStates(ctx, k, nil); !errors.Is(err, errStore) {
		t.Errorf("store: %v", err)
	}
}

func TestMapMotorwayStatesAtAnHourAreTheFrames(t *testing.T) {
	m, s := newMap(t)
	ctx := context.Background()
	k := key("commercial", roadsScope, features.CorridorFamily, roads.MotorwayFamily)
	m.frame = map[string]roads.SituationCounts{"A1": {Jams: 2, Warnings: 1}, "A3": {}}
	h := 3
	a, err := s.MapMotorwayStates(ctx, k, &h)
	at := time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC)
	if err != nil || a.At == nil || !a.At.Equal(at) || !m.gotAt.Equal(at) || !slices.Equal(m.gotRefs, []string{"A1", "A3"}) {
		t.Fatalf("%+v %v asked %v %v", a, err, m.gotRefs, m.gotAt)
	}
	if got := []string{stateOf(a.Roads[0]), stateOf(a.Roads[1])}; !slices.Equal(got, []string{"A1:jam", "A3:free"}) {
		t.Errorf("states %v", got)
	}
	// No sweep then: no road has a state.
	m.frame = nil
	if a, err = s.MapMotorwayStates(ctx, k, &h); err != nil || stateOf(a.Roads[0]) != "A1:-" || len(a.Meta.Families) != 1 {
		t.Errorf("unknown frame: %+v %v", a, err)
	}
	m.frameErr = errStore
	if _, err = s.MapMotorwayStates(ctx, k, &h); !errors.Is(err, errStore) {
		t.Errorf("store: %v", err)
	}
	// The skipped spring hour and one still to come: none read.
	m.countsCalls, m.lineCalls = 0, 0
	for _, h := range []int{2, 4} {
		if _, err = s.MapMotorwayStates(ctx, k, &h); !errors.Is(err, roads.ErrNoSuchHour) {
			t.Errorf("hour %d: %v", h, err)
		}
	}
	if m.countsCalls+m.lineCalls != 0 {
		t.Errorf("read %d times", m.countsCalls+m.lineCalls)
	}
}

func TestMapMotorwayStatesFollowTheKeysFamilies(t *testing.T) {
	m, s := newMap(t)
	ctx := context.Background()
	m.now = map[string]roads.SituationCounts{"A3": {Jams: 1}}
	// Without Autobahn GmbH: the roads, no count read, partial.
	a, err := s.MapMotorwayStates(ctx, key("commercial", roadsScope, features.CorridorFamily), nil)
	if err != nil || len(a.Roads) != 2 || stateOf(a.Roads[1]) != "A3:-" || m.countsCalls != 0 || !a.Meta.Partial ||
		!slices.Equal(famNames(a.Meta.Families), []string{features.CorridorFamily}) {
		t.Fatalf("no autobahn: %+v %v after %d counts", a, err, m.countsCalls)
	}
	// Without the list: no road, nothing read.
	a, err = s.MapMotorwayStates(ctx, key("commercial", roadsScope, roads.MotorwayFamily), nil)
	if err != nil || a.Roads == nil || len(a.Roads) != 0 || m.lineCalls != 1 || m.countsCalls != 0 || len(a.Meta.Families) != 0 {
		t.Fatalf("no list: %+v %v after %d lines", a, err, m.lineCalls)
	}
	// Neither: refused.
	if _, err = s.MapMotorwayStates(ctx, key("commercial", roadsScope, "r1"), nil); !errors.Is(err, access.ErrNonePermitted) {
		t.Fatalf("none: %v", err)
	}
	// No line: no road, nothing counted.
	m.lines = nil
	k := key("commercial", roadsScope, features.CorridorFamily, roads.MotorwayFamily)
	if a, err = s.MapMotorwayStates(ctx, k, nil); err != nil || len(a.Roads) != 0 || m.countsCalls != 0 || len(a.Meta.Families) != 0 {
		t.Fatalf("no lines: %+v %v", a, err)
	}
	m.linesErr = errStore
	if _, err = s.MapMotorwayStates(ctx, k, nil); !errors.Is(err, errStore) {
		t.Fatalf("store: %v", err)
	}
	m.linesErr, m.regErr = nil, errStore
	if _, err = s.MapMotorwayStates(ctx, k, nil); !errors.Is(err, errStore) {
		t.Fatalf("register: %v", err)
	}
}

var layerRegister = append(slices.Clone(motorwayRegister),
	access.Terms{Family: transit.MapStationFamily, Domain: "transit", UseClasses: all, Version: "v1"},
	access.Terms{Family: "w2", Domain: "weather", UseClasses: all, Version: "v1"},
	access.Terms{Family: places.KreisFamily, Domain: "places", UseClasses: all, Version: "v1"})

func TestMapTownsAreTheGazetteersGemeinden(t *testing.T) {
	m, s := newMap(t)
	m.reg = layerRegister
	ctx := context.Background()
	slug := "koeln"
	m.towns = []places.MapTown{{AGS: "05315000", Name: "Köln", Slug: &slug}}
	q := places.MapTownsQuery{Box: &places.Box{West: 6, South: 50, East: 8, North: 51}, MinPopulation: 100000, Limit: 40}
	k := key("commercial", []access.Scope{"places"}, places.KreisFamily, "w1")
	a, err := s.MapTowns(ctx, k, q)
	if err != nil || len(a.Towns) != 1 || !slices.Equal(m.gotLayerFams, []string{places.KreisFamily}) || m.gotTowns.Limit != 40 || m.gotTowns.Box == nil ||
		!slices.Equal(famNames(a.Meta.Families), []string{places.KreisFamily}) {
		t.Fatalf("%+v %v %v", a, m.gotLayerFams, err)
	}
	// None: none credited, an empty list.
	m.towns = nil
	if a, err = s.MapTowns(ctx, k, q); err != nil || a.Towns == nil || len(a.Towns) != 0 || len(a.Meta.Families) != 0 {
		t.Fatalf("none: %+v %v", a, err)
	}
	m.layerErr = errStore
	if _, err = s.MapTowns(ctx, k, q); !errors.Is(err, errStore) {
		t.Fatalf("store: %v", err)
	}
	m.layerErr, m.layerCalls = nil, 0
	if _, err = s.MapTowns(ctx, key("commercial", []access.Scope{"places"}, "w1"), q); !errors.Is(err, access.ErrNonePermitted) || m.layerCalls != 0 {
		t.Fatalf("not permitted: %v after %d reads", err, m.layerCalls)
	}
}

func TestMapRailStationsAreTheRegistersHubs(t *testing.T) {
	m, s := newMap(t)
	m.reg = layerRegister
	ctx := context.Background()
	m.stations = []transit.MapStation{{Slug: "berlin-hbf", Name: "Berlin Hbf"}}
	k := key("commercial", []access.Scope{"transit"}, transit.MapStationFamily, "w1")
	a, err := s.MapRailStations(ctx, k)
	if err != nil || len(a.Stations) != 1 || !slices.Equal(m.gotLayerFams, []string{transit.MapStationFamily}) ||
		!slices.Equal(famNames(a.Meta.Families), []string{transit.MapStationFamily}) {
		t.Fatalf("%+v %v %v", a, m.gotLayerFams, err)
	}
	// None: none credited, an empty list.
	m.stations = nil
	if a, err = s.MapRailStations(ctx, k); err != nil || a.Stations == nil || len(a.Stations) != 0 || len(a.Meta.Families) != 0 {
		t.Fatalf("none: %+v %v", a, err)
	}
	m.layerErr = errStore
	if _, err = s.MapRailStations(ctx, k); !errors.Is(err, errStore) {
		t.Fatalf("store: %v", err)
	}
	m.layerErr, m.layerCalls = nil, 0
	if _, err = s.MapRailStations(ctx, key("commercial", []access.Scope{"transit"}, "w1")); !errors.Is(err, access.ErrNonePermitted) || m.layerCalls != 0 {
		t.Fatalf("not permitted: %v after %d reads", err, m.layerCalls)
	}
}

func TestMapWeatherDistrictsNowAndAtAnHour(t *testing.T) {
	m, s := newMap(t)
	m.reg = layerRegister
	ctx := context.Background()
	next := now.Add(time.Hour)
	m.next = &next
	m.districts = []weather.District{
		{AGS: "09162", Level: 5, Events: []string{"HITZE"}, Families: []string{"w1"}},
		{AGS: "11000", Level: 2, Events: []string{"FROST"}, Families: []string{"w2"}},
	}
	k := key("commercial", weatherScope, "w1", "w2", transit.MapStationFamily)
	a, err := s.MapWeatherDistricts(ctx, k, nil)
	if err != nil || a.At != nil || len(a.Districts) != 2 || a.Districts[0].Level != weather.DistrictLevelMax || a.Districts[1].Level != 2 ||
		a.ChangesAt != &next || !m.gotNow.Equal(now) || !slices.Equal(famNames(a.Meta.Families), []string{"w1", "w2"}) {
		t.Fatalf("%+v %v", a, err)
	}
	if slices.Contains(m.gotLayerFams, transit.MapStationFamily) || !slices.Contains(m.gotLayerFams, "w1") {
		t.Errorf("read %v", m.gotLayerFams)
	}
	// None in force: an empty layer, none credited, its next start kept.
	m.districts = nil
	if a, err = s.MapWeatherDistricts(ctx, k, nil); err != nil || a.Districts == nil || len(a.Districts) != 0 || len(a.Meta.Families) != 0 || a.ChangesAt != &next {
		t.Fatalf("none: %+v %v", a, err)
	}
	// A past hour: empty and uncredited, unread; it changes at the next full
	// hour.
	m.layerCalls = 0
	hour := 1
	a, err = s.MapWeatherDistricts(ctx, k, &hour)
	f, _ := roads.FrameHourOf(now, 1)
	if err != nil || a.At == nil || !a.At.Equal(f.At) || len(a.Districts) != 0 || a.Districts == nil || len(a.Meta.Families) != 0 || m.layerCalls != 0 ||
		a.ChangesAt == nil || !a.ChangesAt.Equal(now.Truncate(time.Hour).Add(time.Hour)) {
		t.Fatalf("past hour: %+v %v after %d reads", a, err, m.layerCalls)
	}
	hour = 23
	if _, err = s.MapWeatherDistricts(ctx, k, &hour); !errors.Is(err, roads.ErrNoSuchHour) {
		t.Fatalf("an hour to come: %v", err)
	}
	m.layerErr = errStore
	if _, err = s.MapWeatherDistricts(ctx, k, nil); !errors.Is(err, errStore) {
		t.Fatalf("store: %v", err)
	}
	m.layerErr = nil
	if _, err = s.MapWeatherDistricts(ctx, key("commercial", weatherScope, transit.MapStationFamily), nil); !errors.Is(err, access.ErrNonePermitted) {
		t.Fatalf("not permitted: %v", err)
	}
}

func TestMapStreetsAreTheDrawableClassesOfTheFrame(t *testing.T) {
	m, s := newMap(t)
	m.reg = append(slices.Clone(layerRegister), access.Terms{Family: streets.Family, Domain: "places", UseClasses: all, Version: "v1"})
	ctx := context.Background()
	d := "M 1 2 L 3 4"
	m.streetRows = []streets.Class{{Class: 3, Ways: 2, D: &d, Bytes: len(d)}, {Class: 2, Ways: 5, D: &d, Bytes: len(d)}}
	f := streets.Frame{X: 95, Y: 445, W: 11.5, H: 11.5}
	k := key("commercial", []access.Scope{"site"}, streets.Family, places.KreisFamily)
	a, err := s.MapStreets(ctx, k, f)
	if err != nil || m.gotFrame != f || a.Band.Name != "place" || len(a.Classes) != 2 || a.Classes[0].Class != 2 ||
		!slices.Equal(famNames(a.Meta.Families), []string{streets.Family}) {
		t.Fatalf("%+v %v", a, err)
	}
	// No street drawn: none credited, so no credit or offer is stated.
	m.streetRows = []streets.Class{{Class: 2, D: nil, Bytes: 200_000}}
	if a, err = s.MapStreets(ctx, k, streets.Frame{W: 300, H: 10}); err != nil || a.Classes == nil || len(a.Classes) != 0 || len(a.Meta.Families) != 0 || a.Band.Name != "road" {
		t.Fatalf("none: %+v %v", a, err)
	}
	m.layerErr = errStore
	if _, err = s.MapStreets(ctx, k, f); !errors.Is(err, errStore) {
		t.Fatalf("store: %v", err)
	}
	m.layerErr, m.layerCalls = nil, 0
	if _, err = s.MapStreets(ctx, key("commercial", []access.Scope{"site"}, places.KreisFamily), f); !errors.Is(err, access.ErrNonePermitted) || m.layerCalls != 0 {
		t.Fatalf("not permitted: %v after %d reads", err, m.layerCalls)
	}
}
