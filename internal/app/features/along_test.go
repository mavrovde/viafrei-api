package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// alongOf3 is two towns along the A3: one along it and the A5 (closed at
// the town's junction of it), one along the A3 alone.
func alongOf3() roads.AlongRead {
	return roads.AlongRead{
		Places: []roads.AlongPlace{
			{Place: places.Place{ID: "1", Name: "Eins"}, ExitCode: 10, Roads: []roads.NeighbourRoad{{Road: "A3", Code: 10}, {Road: "A5", Code: 7}}},
			{Place: places.Place{ID: "2", Name: "Zwei"}, ExitCode: 11, Roads: []roads.NeighbourRoad{{Road: "A3", Code: 11}}},
		},
		Pages: map[roads.JunctionRef]roads.Page{{Road: "A5", Code: 7}: {Messages: []roads.Message{msg(roads.KindClosure, "Vollsperrung")}}},
	}
}

func TestTheTownsCardLightsEachTownsMotorways(t *testing.T) {
	r, m := &roadFake{road: roads.Road{Ref: "A3"}}, &motorwaysFake{along: alongOf3()}
	s := motorwayViews(r, m)
	r.reg = append(slices.Clone(motorwayRegister), access.Terms{Family: places.KreisFamily, Domain: "places", UseClasses: all, Version: "v1"})
	ctx := context.Background()
	k := key("commercial", []access.Scope{"places", "roads", "weather"}, places.KreisFamily, roads.MotorwayFamily, features.CorridorFamily, "r1", "w1")
	a, err := s.MotorwayPlaces(ctx, k, "a3")
	if err != nil || m.gotRoad != "A3" || !m.gotNow.Equal(now) || !slices.Equal(m.gotWeather, []string{"w1"}) {
		t.Fatalf("asked %+v: %v", m, err)
	}
	if a.Road != "A3" || len(a.Places) != 2 || a.Meta.Partial || !a.Meta.At.Equal(now) {
		t.Fatalf("answer %+v", a)
	}
	one, two := a.Places[0], a.Places[1]
	if *one.Roads[1].Lamp != roads.LampRed || *one.Neighbour().Lamp() != roads.LampRed || *two.Neighbour().Lamp() == roads.LampRed {
		t.Fatalf("lamps %+v %+v", one, two)
	}
	if !slices.Equal(famNames(a.Meta.Families), []string{roads.MotorwayFamily, features.CorridorFamily, places.KreisFamily, "r1", "w1"}) {
		t.Fatalf("families %v", famNames(a.Meta.Families))
	}
	// a town along no motorway read: the gazetteer and the list credited, no lamp
	m.along = roads.AlongRead{Places: []roads.AlongPlace{{Place: places.Place{ID: "3"}, Roads: []roads.NeighbourRoad{}}}}
	if a, err = s.MotorwayPlaces(ctx, k, "A3"); err != nil || !slices.Equal(famNames(a.Meta.Families), []string{features.CorridorFamily, places.KreisFamily}) {
		t.Fatalf("unjudged: %v %v", famNames(a.Meta.Families), err)
	}
	// no town: nothing credited
	m.along = roads.AlongRead{}
	if a, err = s.MotorwayPlaces(ctx, k, "A3"); err != nil || len(a.Places) != 0 || len(a.Meta.Families) != 0 {
		t.Fatalf("none: %+v %v", a, err)
	}
	// a partial key's lamps say so
	m.along = alongOf3()
	if a, err = s.MotorwayPlaces(ctx, key("commercial", []access.Scope{"roads", "places"}, places.KreisFamily, features.CorridorFamily), "A3"); err != nil || !a.Meta.Partial {
		t.Fatalf("partial: %+v %v", a.Meta, err)
	}
	// a key that may not read the list or the gazetteer reads none
	m.alongHit = 0
	for _, fams := range [][]string{{places.KreisFamily, "r1"}, {features.CorridorFamily, "r1"}} {
		if _, err = s.MotorwayPlaces(ctx, key("commercial", []access.Scope{"roads", "places"}, fams...), "A3"); !errors.Is(err, access.ErrNonePermitted) || m.alongHit != 0 {
			t.Fatalf("%v: %v, %d reads", fams, err, m.alongHit)
		}
	}
	m.err = errStore
	if _, err = s.MotorwayPlaces(ctx, k, "A3"); !errors.Is(err, errStore) {
		t.Fatalf("store: %v", err)
	}
	m.err = nil
	for _, d := range []provenance.Dataset{provenance.DatasetRoadEvents, provenance.DatasetWarnings} {
		r.feedErr, r.feedErrOn = errStore, d
		if _, err = s.MotorwayPlaces(ctx, k, "A3"); !errors.Is(err, errStore) {
			t.Fatalf("feeding %v: %v", d, err)
		}
	}
	r.feedErr, r.provErr = nil, errStore
	if _, err = s.MotorwayPlaces(ctx, k, "A3"); !errors.Is(err, errStore) {
		t.Fatalf("provenance: %v", err)
	}
	r.provErr, r.regErr = nil, errStore
	if _, err = s.MotorwayPlaces(ctx, k, "A3"); !errors.Is(err, errStore) {
		t.Fatalf("register: %v", err)
	}
	// a register whose list answers no roads question: no roads family to read
	r.regErr = nil
	r.reg = []access.Terms{{Family: features.CorridorFamily, Domain: "places", UseClasses: all, Version: "v1"},
		{Family: places.KreisFamily, Domain: "places", UseClasses: all, Version: "v1"}}
	hits := m.alongHit
	if _, err = s.MotorwayPlaces(ctx, key("commercial", []access.Scope{"roads", "places"}, features.CorridorFamily, places.KreisFamily), "A3"); err == nil || m.alongHit != hits {
		t.Fatalf("no roads family: %v", err)
	}
	r.roadErr = roads.ErrUnknownRoad
	if _, err = s.MotorwayPlaces(ctx, k, "A999"); !errors.Is(err, roads.ErrUnknownRoad) || m.alongHit != hits {
		t.Fatalf("unknown road: %v", err)
	}
}
