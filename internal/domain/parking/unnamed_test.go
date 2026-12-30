package parking_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// A car park without a name says a street near it, looked up only where the
// page may show it, and the spaces along one street under one rule are one.
func TestACarParkWithoutANameSaysAStreetNearIt(t *testing.T) {
	req.Covers(t, "FR-PARK-002")
	name, blank, own, hill, dale := "Mitte", " ", "Ring", "Hügelweg", "Talweg"
	residents := parking.Rule{Who: []string{parking.WhoResidents}}
	at := func(lat float64) geo.Point { return geo.Point{Lat: lat, Lon: 9} }
	folded := func() []parking.OSMCarPark {
		return []parking.OSMCarPark{
			{ID: "named", Name: &name, At: at(50)},
			{ID: "own", Name: &blank, Street: &own, At: at(50)},
			{ID: "lot", At: at(50)},
			{ID: "lot2", At: at(50)},
			{ID: "k1", StreetSide: true, At: at(50)},
			{ID: "k2", StreetSide: true, At: at(50.001)},
			{ID: "k3", StreetSide: true, At: at(50.002), Rule: residents},
			{ID: "k4", StreetSide: true, At: at(50.02)},
			{ID: "k5", StreetSide: true, At: at(50), Street: &dale},
			{ID: "k6", StreetSide: true, At: at(50)},
		}
	}
	for _, c := range []struct {
		offset, limit int
		want          []int
	}{
		{0, 1, nil}, {0, 3, []int{2}}, {2, 2, []int{2, 3}}, {3, 1, []int{3}}, {0, 5, []int{2, 3, 4, 5, 6, 7, 9}}, {4, 50, []int{4, 5, 6, 7, 9}},
	} {
		if got := parking.StreetsWanted(folded(), c.offset, c.limit); !slices.Equal(got, c.want) {
			t.Errorf("from %d, %d: %v, want %v", c.offset, c.limit, got, c.want)
		}
	}
	var got []string
	for _, p := range parking.OfStreets(folded(), []int{2, 3, 4, 5, 6, 7, 9}, []*string{&hill, nil, &hill, &hill, &hill, &hill, nil}) {
		got = append(got, fmt.Sprint(p.ID, " ", said(p.NearStreet)))
	}
	want := []string{"named -", "own Ring", "lot Hügelweg", "lot2 -", "k1 Hügelweg", "k3 Hügelweg", "k4 Hügelweg", "k5 Talweg", "k6 -"}
	if !slices.Equal(got, want) {
		t.Errorf("list %q, want %q", got, want)
	}
}
