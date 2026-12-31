package roads

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/placefacts"
)

// The car parks read along a motorway: each once, one per name and rule within
// the same-site reach (the first read kept), then by the junctions' order,
// those a visitor's car may use first, then by distance, each with its
// junction.
func TestFoldCarParksKeepsOnePerSiteInJunctionOrder(t *testing.T) {
	exits := []Junction{{ID: "58:1:1", Name: "Nord"}, {ID: "58:1:2", Name: "Süd"}}
	private := parking.Rule{Who: []string{parking.WhoPrivate}, Closed: true}
	read := CarParksAlong{Exits: exits, CarParks: []JunctionCarPark{
		{Junction: 1, ID: "w1", Name: ptr(" Rosengarten "), Metres: 300, AtJunction: 9, At: geo.Point{Lat: 50, Lon: 9}},
		{Junction: 1, ID: "w2", Name: ptr("Rosengarten"), Metres: 310, AtJunction: 9, At: geo.Point{Lat: 50.0005, Lon: 9}},
		{Junction: 1, ID: "w3", Name: ptr("Rosengarten"), Metres: 10, AtJunction: 9, At: geo.Point{Lat: 50, Lon: 9}, Rule: private},
		{Junction: 0, ID: "w4", Name: ptr("Bahnhof"), Metres: 5, AtJunction: 1, At: geo.Point{Lat: 51, Lon: 9}},
		{Junction: 1, ID: "w4", Name: ptr("Bahnhof"), Metres: 900, AtJunction: 9, At: geo.Point{Lat: 51, Lon: 9}},
		{Junction: 1, ID: "w5", Name: ptr("Rosengarten"), Metres: 200, AtJunction: 9, At: geo.Point{Lat: 50.02, Lon: 9}},
	}}
	got := FoldCarParks(read)
	var ids []string
	for _, p := range got {
		ids = append(ids, p.ID)
	}
	if !slices.Equal(ids, []string{"w4", "w5", "w1", "w3"}) || *got[2].Name != "Rosengarten" {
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

// A page's car parks without a name say a street near them, their own or the
// one looked up; the spaces along one street of a junction under one rule are
// one entry, and every one carries its own facts.
func TestDetailedSaysWhereACarParkWithoutANameIs(t *testing.T) {
	blank := "  "
	read := CarParksAlong{Exits: []Junction{{ID: "a"}, {ID: "b"}}, CarParks: []JunctionCarPark{
		{ID: "kerb1", Key: 1, Metres: 5, StreetSide: true, At: geo.Point{Lat: 50, Lon: 9}},
		{ID: "kerb2", Key: 2, Metres: 6, StreetSide: true, At: geo.Point{Lat: 50.001, Lon: 9}},
		{ID: "kerb3", Key: 3, Metres: 7, StreetSide: true, At: geo.Point{Lat: 50.002, Lon: 9}, Rule: parking.Rule{Who: []string{parking.WhoResidents}}},
		{ID: "lot", Key: 4, Metres: 90, Name: &blank, Street: ptr("Ring"), At: geo.Point{Lat: 50, Lon: 9}},
		{ID: "named", Key: 5, Metres: 95, Name: ptr("Mitte"), At: geo.Point{Lat: 50, Lon: 9}},
		{Junction: 1, ID: "kerb4", Key: 6, Metres: 5, StreetSide: true, At: geo.Point{Lat: 50, Lon: 9}},
	}}
	page := FoldCarParks(read)
	wanted := StreetsWanted(page)
	if page[0].ID != "lot" || page[0].Name != nil || page[1].ID != "named" || !slices.Equal(wanted, []int{2, 3, 4, 5}) {
		t.Fatalf("page %+v wanted %v", page, wanted)
	}
	hill := ptr("Hügelweg")
	phone := ptr("+49 30 5550100")
	got := Detailed(page, 0, wanted, parking.Details{Streets: []*string{hill, hill, hill, hill}, Stated: map[int64]parking.OfPlace{5: {Facts: placefacts.Facts{Phone: phone}}}})
	var ids []string
	for _, c := range got {
		near := "-"
		if c.NearStreet != nil {
			near = *c.NearStreet
		}
		ids = append(ids, c.ID+" "+near)
	}
	if !slices.Equal(ids, []string{"lot Ring", "named -", "kerb1 Hügelweg", "kerb3 Hügelweg", "kerb4 Hügelweg"}) || got[1].Facts.Phone != phone || got[0].Facts.Phone != nil {
		t.Errorf("detailed %q", ids)
	}
	if page[2].NearStreet != nil {
		t.Error("the list handed in is changed")
	}
	if got := Detailed(page[2:4], 0, []int{0, 1}, parking.Details{Streets: []*string{nil, nil}}); len(got) != 2 {
		t.Errorf("spaces along no known street are joined: %+v", got)
	}
}
