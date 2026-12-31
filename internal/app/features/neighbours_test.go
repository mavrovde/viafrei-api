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
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// neighboursFake answers the towns around a place.
type neighboursFake struct {
	*motorwaysFake
	read                    roads.NeighboursRead
	gotAt                   places.Place
	gotQ                    roads.NeighboursQuery
	gotAlong                bool
	gotRoads, gotWarnFamily []string
	neighboursHit           int
	heldAt                  time.Time // the held read answering, if any
}

func (m *neighboursFake) PlaceNeighbours(ctx context.Context, at places.Place, q roads.NeighboursQuery, along bool, fams roads.Families, _ time.Time) (roads.NeighboursRead, error) {
	m.neighboursHit++
	provenance.NoteHeldRead(ctx, m.heldAt)
	m.gotAt, m.gotQ, m.gotAlong, m.gotRoads, m.gotWarnFamily = at, q, along, fams.Roads, fams.Weather
	// A fresh copy each call: the answer judges and orders the towns it reads.
	r := roads.NeighboursRead{Pages: m.read.Pages}
	for _, n := range m.read.Neighbours {
		n.Roads = slices.Clone(n.Roads)
		if !along {
			n.Roads = nil
		}
		r.Neighbours = append(r.Neighbours, n)
	}
	return r, m.err
}

// neighboursOf: Mittel (30,000) 5 km off along the A5 at a closure and the
// A7 at a quiet junction, Gross (500,000) 20 km off along none, Klein
// (none stated) 3 km off.
func neighboursOf() roads.NeighboursRead {
	town := func(id, ags string, pop *int, dist int) places.Place {
		return places.Place{ID: id, OfficialKey: &ags, Population: pop, DistanceM: &dist, Family: places.KreisFamily}
	}
	return roads.NeighboursRead{
		Neighbours: []roads.Neighbour{
			{Place: town("3", "05000003", nil, 3000), Roads: []roads.NeighbourRoad{}},
			{Place: town("1", "05000001", new(30_000), 5000), Roads: []roads.NeighbourRoad{{Road: "A5", Code: 7}, {Road: "A7", Code: 9}}},
			{Place: town("2", "05000002", new(500_000), 20000), Roads: []roads.NeighbourRoad{}},
		},
		Pages: map[roads.JunctionRef]roads.Page{{Road: "A5", Code: 7}: {Messages: []roads.Message{msg(roads.KindClosure, "Vollsperrung")}}},
	}
}

func TestTheTownsAroundAPlaceCarryTheirMotorwaysLamps(t *testing.T) {
	r := &roadFake{road: roads.Road{Ref: "A3"}, fake: &fake{place: places.Place{ID: "42", Name: "Hier", Family: places.KreisFamily}}}
	m := &neighboursFake{motorwaysFake: &motorwaysFake{}, read: neighboursOf()}
	r.reg = append(slices.Clone(motorwayRegister), access.Terms{Family: places.KreisFamily, Domain: "places", UseClasses: all, Version: "v1"},
		access.Terms{Family: "p1", Domain: "places", UseClasses: all, Version: "v1"})
	s := features.New(features.Repositories{Register: r, Roads: r, Places: r, Motorways: m}, features.Settings{Language: "en"}, func() time.Time { return now })
	ctx := context.Background()
	q := roads.NeighboursQuery{MinPopulation: 20000, RadiusM: 60000, Limit: 6}
	k := key("commercial", []access.Scope{"places", "roads", "weather"}, places.KreisFamily, roads.MotorwayFamily, features.CorridorFamily, "r1", "w1")
	a, err := s.PlaceNeighbours(ctx, k, "hier", q)
	if err != nil || m.gotAt.ID != "42" || m.gotQ != (roads.NeighboursQuery{MinPopulation: 20000, RadiusM: 60000, Limit: 7}) || !m.gotAlong || !slices.Equal(m.gotRoads, []string{roads.MotorwayFamily, features.CorridorFamily, "r1"}) ||
		!slices.Equal(m.gotWarnFamily, []string{"w1"}) {
		t.Fatalf("asked %+v: %v", m, err)
	}
	// Towns of a held read are answered as of it.
	m.heldAt = now.Add(-20 * time.Second)
	if held, err := s.PlaceNeighbours(ctx, k, "hier", q); err != nil || !held.Meta.At.Equal(m.heldAt) || !a.Meta.At.Equal(now) {
		t.Errorf("held at %v, read at %v, %v", held.Meta.At, a.Meta.At, err)
	}
	m.heldAt = time.Time{}
	if a.Place.ID != "42" || len(a.Neighbours) != 3 || a.Meta.Partial || a.Meta.HasMore || !a.Meta.At.Equal(now) {
		t.Fatalf("answer %+v", a)
	}
	var order []string
	for _, n := range a.Neighbours {
		order = append(order, n.Place.ID)
	}
	// the Großstadt first, then the Mittelstadt, then the rest
	if !slices.Equal(order, []string{"2", "1", "3"}) {
		t.Fatalf("order %v", order)
	}
	mittel := a.Neighbours[1]
	if a5, a7 := mittel.Roads[0].Lamp, mittel.Roads[1].Lamp; a5 == nil || *a5 != roads.LampRed || a7 == nil || *a7 == roads.LampRed || *mittel.Lamp() != roads.LampRed {
		t.Fatalf("Mittel's lamps %+v", mittel.Roads)
	}
	if a.Neighbours[0].Lamp() != nil {
		t.Fatalf("a town along none has a lamp")
	}
	if !slices.Equal(famNames(a.Meta.Families), []string{roads.MotorwayFamily, features.CorridorFamily, places.KreisFamily, "r1", "w1"}) {
		t.Fatalf("families %v", famNames(a.Meta.Families))
	}
	// one more than the limit: the nearest two, ordered, and more
	if a, err = s.PlaceNeighbours(ctx, k, "hier", roads.NeighboursQuery{Limit: 2}); err != nil || !a.Meta.HasMore || len(a.Neighbours) != 2 ||
		a.Neighbours[0].Place.ID != "1" || a.Neighbours[1].Place.ID != "3" || m.gotQ.Limit != 3 {
		t.Fatalf("more: %+v %v", a, err)
	}
	// no town along a motorway: the gazetteer alone
	m.read.Neighbours = m.read.Neighbours[:1]
	if a, err = s.PlaceNeighbours(ctx, k, "hier", q); err != nil || !slices.Equal(famNames(a.Meta.Families), []string{places.KreisFamily}) {
		t.Fatalf("along none: %v %v", famNames(a.Meta.Families), err)
	}
	m.read = neighboursOf()
	// a key of the list alone: its lamps judged on the list's sight, partial
	if a, err = s.PlaceNeighbours(ctx, key("commercial", []access.Scope{"places", "roads"}, places.KreisFamily, features.CorridorFamily), "hier", q); err != nil ||
		!a.Meta.Partial || !slices.Equal(m.gotRoads, []string{features.CorridorFamily}) || a.Neighbours[1].Roads[0].Lamp == nil || len(m.gotWarnFamily) != 0 {
		t.Fatalf("the list alone: %+v %v", a, err)
	}
	// a key that may not read the location list: no motorway read
	if a, err = s.PlaceNeighbours(ctx, key("commercial", []access.Scope{"places", "roads"}, places.KreisFamily, "r1"), "hier", q); err != nil ||
		!a.Meta.Partial || m.gotAlong || len(m.gotRoads) != 0 || !slices.Equal(famNames(a.Meta.Families), []string{places.KreisFamily}) {
		t.Fatalf("no list: %+v %v", a.Meta, err)
	}
	// without the gazetteer nothing is read
	m.neighboursHit = 0
	if _, err = s.PlaceNeighbours(ctx, key("commercial", []access.Scope{"places", "roads"}, features.CorridorFamily), "hier", q); !errors.Is(err, access.ErrNonePermitted) || m.neighboursHit != 0 {
		t.Fatalf("no gazetteer: %v, %d reads", err, m.neighboursHit)
	}
	if _, err = s.PlaceNeighbours(ctx, key("commercial", []access.Scope{"places", "roads"}, "p1", features.CorridorFamily), "hier", q); !errors.Is(err, access.ErrNonePermitted) || m.neighboursHit != 0 {
		t.Fatalf("another gazetteer: %v, %d reads", err, m.neighboursHit)
	}
	if _, err = s.PlaceNeighbours(ctx, key("commercial", []access.Scope{"roads"}, features.CorridorFamily), "hier", q); !errors.Is(err, access.ErrNonePermitted) || m.neighboursHit != 0 {
		t.Fatalf("no places: %v, %d reads", err, m.neighboursHit)
	}
	r.plErr = places.ErrNotFound
	if _, err = s.PlaceNeighbours(ctx, k, "nowhere", q); !errors.Is(err, places.ErrNotFound) || m.neighboursHit != 0 {
		t.Fatalf("unknown place: %v", err)
	}
	r.plErr, m.err = nil, errStore
	if _, err = s.PlaceNeighbours(ctx, k, "hier", q); !errors.Is(err, errStore) {
		t.Fatalf("store: %v", err)
	}
	m.err = nil
	for _, d := range []provenance.Dataset{provenance.DatasetRoadEvents, provenance.DatasetWarnings} {
		r.feedErr, r.feedErrOn = errStore, d
		if _, err = s.PlaceNeighbours(ctx, k, "hier", q); !errors.Is(err, errStore) {
			t.Fatalf("feeding %v: %v", d, err)
		}
	}
	r.feedErr, r.provErr = nil, errStore
	if _, err = s.PlaceNeighbours(ctx, k, "hier", q); !errors.Is(err, errStore) {
		t.Fatalf("provenance: %v", err)
	}
	r.provErr, r.regErr = nil, errStore
	if _, err = s.PlaceNeighbours(ctx, k, "hier", q); !errors.Is(err, errStore) {
		t.Fatalf("register: %v", err)
	}
}

// Around a position: a German place as the platform judges one, read as a
// place of no Gemeinde of its own at the position; a position abroad, a
// failed judgement or a key without the gazetteer reads no town.
func TestTheTownsAroundAPositionAreAGermanPlacesTowns(t *testing.T) {
	r := &roadFake{road: roads.Road{Ref: "A3"}, fake: &fake{}}
	m := &neighboursFake{motorwaysFake: &motorwaysFake{}, read: neighboursOf()}
	r.reg = append(slices.Clone(motorwayRegister), access.Terms{Family: places.KreisFamily, Domain: "places", UseClasses: all, Version: "v1"},
		access.Terms{Family: "p1", Domain: "places", UseClasses: all, Version: "v1"})
	ml := &mapFake{}
	s := features.New(features.Repositories{Register: r, Roads: r, Places: r, Motorways: m, MapLayers: ml}, features.Settings{Language: "en"}, func() time.Time { return now })
	ctx := context.Background()
	q := roads.NeighboursQuery{MinPopulation: 20000, RadiusM: 60000, Limit: 6}
	k := key("commercial", []access.Scope{"places", "roads", "weather"}, places.KreisFamily, roads.MotorwayFamily, features.CorridorFamily, "r1", "w1")
	at := geo.Point{Lat: 51.31, Lon: 12.3525}
	a, err := s.PlaceNeighboursAt(ctx, k, at, q)
	if err != nil || m.gotAt.ID != "" || m.gotAt.Location != at || ml.gotPosition != at || len(a.Neighbours) != 3 || a.Neighbours[1].Roads[0].Lamp == nil {
		t.Fatalf("asked %+v, answered %+v: %v", m.gotAt, a, err)
	}
	m.neighboursHit = 0
	ml.facts = &places.PositionFacts{Loaded: true}
	if _, err = s.PlaceNeighboursAt(ctx, k, at, q); !errors.Is(err, places.ErrOutsideGermany) || m.neighboursHit != 0 {
		t.Fatalf("abroad: %v", err)
	}
	ml.factsErr = errStore
	if _, err = s.PlaceNeighboursAt(ctx, k, at, q); !errors.Is(err, errStore) || m.neighboursHit != 0 {
		t.Fatalf("judgement: %v", err)
	}
	ml.facts, ml.factsErr = nil, nil
	if _, err = s.PlaceNeighboursAt(ctx, key("commercial", []access.Scope{"places", "roads"}, features.CorridorFamily), at, q); !errors.Is(err, access.ErrNonePermitted) || m.neighboursHit != 0 {
		t.Fatalf("no gazetteer: %v", err)
	}
	if _, err = s.PlaceNeighboursAt(ctx, key("commercial", []access.Scope{"places", "roads"}, "p1", features.CorridorFamily), at, q); !errors.Is(err, access.ErrNonePermitted) || m.neighboursHit != 0 {
		t.Fatalf("another gazetteer: %v", err)
	}
	r.regErr = errStore
	if _, err = s.PlaceNeighboursAt(ctx, k, at, q); !errors.Is(err, errStore) {
		t.Fatalf("register: %v", err)
	}
}
