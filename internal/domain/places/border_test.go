package places_test

import (
	"reflect"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// Of the candidates near the line, nearest first, one per motorway, within
// the distance, at most the most asked; a nameless point's name is empty
// and a position out of range is skipped.
func TestPickCrossingsKeepsTheNearestOfEachMotorway(t *testing.T) {
	name := "Grenze"
	cs := []places.CrossingCandidate{
		{Road: "A5", Name: &name, Metres: 900},
		{Road: "A5", Metres: 1200},
		{Road: "A35", Metres: 1500},
		{Road: "A1", Metres: 70000},
		{Road: "A6", Metres: 1500},
		{Road: "A8", Metres: 2500},
	}
	got := places.PickCrossings(cs, []int{6, 2, 1, 3, 4, 5, 9, 0}, 3, 60000)
	want := []places.BorderCrossing{{Road: "A5", Name: "Grenze", Metres: 900}, {Road: "A35", Metres: 1500}, {Road: "A6", Metres: 1500}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("picked %+v", got)
	}
	if got := places.PickCrossings(cs, nil, 3, 60000); got == nil || len(got) != 0 {
		t.Errorf("none near %+v", got)
	}
	if got := places.PickCrossings(cs, []int{2}, 3, 60000); !reflect.DeepEqual(got, []places.BorderCrossing{{Road: "A5", Metres: 1200}}) {
		t.Errorf("nameless %+v", got)
	}
}
