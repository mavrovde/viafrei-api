package roads

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// The car parks read along a motorway: one per name within the same-site
// reach (the first read kept), then by the junctions' order and the names
// in German order, trimmed, each with its junction.
func TestFoldCarParksKeepsOnePerSiteInJunctionOrder(t *testing.T) {
	exits := []Junction{{ID: "58:1:1", Name: "Nord"}, {ID: "58:1:2", Name: "Süd"}}
	read := CarParksAlong{Exits: exits, CarParks: []JunctionCarPark{
		{Junction: 1, ID: "w1", Name: " Rosengarten ", At: geo.Point{Lat: 50, Lon: 9}},
		{Junction: 1, ID: "w2", Name: "Rosengarten", At: geo.Point{Lat: 50.0005, Lon: 9}},
		{Junction: 1, ID: "w3", Name: "Ärztehaus", At: geo.Point{Lat: 50.01, Lon: 9}},
		{Junction: 0, ID: "w4", Name: "Bahnhof", At: geo.Point{Lat: 51, Lon: 9}},
		{Junction: 1, ID: "w5", Name: "Rosengarten", At: geo.Point{Lat: 50.02, Lon: 9}},
	}}
	got := FoldCarParks(read)
	var ids, names []string
	for _, p := range got {
		ids, names = append(ids, p.ID), append(names, p.Name)
	}
	if !slices.Equal(ids, []string{"w4", "w3", "w1", "w5"}) || !slices.Equal(names, []string{"Bahnhof", "Ärztehaus", "Rosengarten", "Rosengarten"}) {
		t.Errorf("folded %v %v", ids, names)
	}
	if got[0].Exit.Name != "Nord" || got[1].Exit.Name != "Süd" {
		t.Errorf("junctions %+v", got)
	}
	if len(FoldCarParks(CarParksAlong{})) != 0 {
		t.Error("nothing read lists something")
	}
}

// The line the corridor reads take: every point of the road's chains, in
// their order.
func TestLineOfFlattensTheChains(t *testing.T) {
	l := LineOf([]LCLPoint{
		{Code: 2, Type: 1, Next: 3, Lat: 50.1, Lon: 9.1},
		{Code: 1, Type: 1, Next: 2, Lat: 50, Lon: 9},
		{Code: 3, Type: 1, Lat: 50.2, Lon: 9.2},
	})
	if !slices.Equal(l.Lats, []float64{50, 50.1, 50.2}) || !slices.Equal(l.Lons, []float64{9, 9.1, 9.2}) {
		t.Errorf("line %+v", l)
	}
	if l = LineOf(nil); l.Lats != nil || l.Lons != nil {
		t.Errorf("no points: %+v", l)
	}
}
