package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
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
