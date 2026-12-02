package roads

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// The "Nachbarorte" card's order: the Großstädte (from 100,000), then the
// Mittelstädte (from 20,000), then any other town (a population not stated
// is one), each nearest first, then by key.
func TestTheNeighboursAreOrderedByClassThenDistance(t *testing.T) {
	town := func(ags string, pop *int, dist int) Neighbour {
		return Neighbour{Place: places.Place{OfficialKey: &ags, Population: pop, DistanceM: &dist}}
	}
	ns := []Neighbour{
		town("08", nil, 1000),
		town("07", new(19_999), 900),
		town("06", new(20_000), 9000),
		town("05", new(99_999), 3000),
		town("04", new(100_000), 50000),
		town("03", new(500_000), 20000),
		town("02", new(30_000), 3000),
		{Place: places.Place{Population: new(30_000)}},
	}
	OrderNeighbours(ns)
	var got []string
	for _, n := range ns {
		k := "-"
		if n.Place.OfficialKey != nil {
			k = *n.Place.OfficialKey
		}
		got = append(got, k)
	}
	if want := []string{"03", "04", "-", "02", "05", "06", "07", "08"}; !slices.Equal(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
}

// A town's lamp is the worst of its motorways' lamps judged; none when it
// is along none or none was judged.
func TestATownsLampIsItsWorstMotorways(t *testing.T) {
	l := func(x Lamp) *Lamp { return &x }
	for _, c := range []struct {
		roads []NeighbourRoad
		want  *Lamp
	}{
		{nil, nil},
		{[]NeighbourRoad{{Road: "A1"}}, nil},
		{[]NeighbourRoad{{Road: "A1", Lamp: l(LampGreen)}, {Road: "A2"}}, l(LampGreen)},
		{[]NeighbourRoad{{Road: "A1", Lamp: l(LampAmber)}, {Road: "A2", Lamp: l(LampGreen)}}, l(LampAmber)},
		{[]NeighbourRoad{{Road: "A1", Lamp: l(LampAmber)}, {Road: "A2", Lamp: l(LampRed)}, {Road: "A3", Lamp: l(LampGreen)}}, l(LampRed)},
		{[]NeighbourRoad{{Road: "A1", Lamp: l(LampRed)}, {Road: "A2", Lamp: l(LampAmber)}}, l(LampRed)},
	} {
		got := Neighbour{Roads: c.roads}.Lamp()
		if (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
			t.Errorf("%+v: %v, want %v", c.roads, got, c.want)
		}
	}
}
