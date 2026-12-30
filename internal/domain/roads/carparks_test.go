package roads

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
)

// The car parks read along a motorway: each once, one per name and rule within
// the same-site reach (the first read kept), then by the junctions' order,
// those a visitor's car may use first, then by distance, each with its
// junction.
func TestFoldCarParksKeepsOnePerSiteInJunctionOrder(t *testing.T) {
	exits := []Junction{{ID: "58:1:1", Name: "Nord"}, {ID: "58:1:2", Name: "Süd"}}
	private := parking.Rule{Who: []string{parking.WhoPrivate}, Closed: true}
	read := CarParksAlong{Exits: exits, CarParks: []JunctionCarPark{
		{Junction: 1, ID: "w1", Name: " Rosengarten ", Metres: 300, AtJunction: 9, At: geo.Point{Lat: 50, Lon: 9}},
		{Junction: 1, ID: "w2", Name: "Rosengarten", Metres: 310, AtJunction: 9, At: geo.Point{Lat: 50.0005, Lon: 9}},
		{Junction: 1, ID: "w3", Name: "Rosengarten", Metres: 10, AtJunction: 9, At: geo.Point{Lat: 50, Lon: 9}, Rule: private},
		{Junction: 0, ID: "w4", Name: "Bahnhof", Metres: 5, AtJunction: 1, At: geo.Point{Lat: 51, Lon: 9}},
		{Junction: 1, ID: "w4", Name: "Bahnhof", Metres: 900, AtJunction: 9, At: geo.Point{Lat: 51, Lon: 9}},
		{Junction: 1, ID: "w5", Name: "Rosengarten", Metres: 200, AtJunction: 9, At: geo.Point{Lat: 50.02, Lon: 9}},
	}}
	got := FoldCarParks(read)
	var ids []string
	for _, p := range got {
		ids = append(ids, p.ID)
	}
	if !slices.Equal(ids, []string{"w4", "w5", "w1", "w3"}) || got[2].Name != "Rosengarten" {
		t.Errorf("folded %v %+v", ids, got)
	}
	if got[0].Exit.Name != "Nord" || got[1].Exit.Name != "Süd" {
		t.Errorf("junctions %+v", got)
	}
	if n := CarParksNotRead(read); n != 4 {
		t.Errorf("%d not read, want 9 + 1 - 6", n)
	}
	if len(FoldCarParks(CarParksAlong{})) != 0 || CarParksNotRead(CarParksAlong{}) != 0 {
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
