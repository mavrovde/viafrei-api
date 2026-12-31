package roads

import (
	"slices"
	"strconv"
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
	plan := PageOfCarParks(page, 0, len(page), 150)
	if page[0].ID != "lot" || page[0].Name != nil || page[1].ID != "named" || len(plan.At) != 3 || !slices.Equal(plan.Keys, []int64{4, 5, 1, 2, 3, 6}) {
		t.Fatalf("page %+v plan %+v", page, plan)
	}
	hill := ptr("Hügelweg")
	phone := ptr("+49 30 5550100")
	got := plan.Detailed(parking.Details{Streets: []*string{hill, hill, hill, hill}, Stated: map[int64]parking.OfPlace{5: {Facts: placefacts.Facts{Phone: phone}}}})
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
	if got := PageOfCarParks(page, 2, 4, 150).Detailed(parking.Details{Streets: []*string{nil, nil}}); len(got) != 2 {
		t.Errorf("spaces along no known street are joined: %+v", got)
	}
}

// Of a motorway's list at most so many streets are looked up, the first of every
// junction before the second of any, and each car park says the same whatever
// the page.
func TestTheStreetsOfAMotorwayAreBounded(t *testing.T) {
	var list []PlacedCarPark
	for j, n := range []int{4, 1, 3} {
		for i := range n {
			list = append(list, PlacedCarPark{JunctionCarPark: JunctionCarPark{Junction: j, Key: int64(10*j + i), ID: strconv.Itoa(10*j + i), At: geo.Point{Lat: 50 + float64(j) + float64(i)*0.01, Lon: 9}}})
		}
	}
	// beside the first space of the last junction, and takes its street
	list[5].StreetSide = true
	beside := list[5]
	beside.ID, beside.Rule = "beside", parking.Rule{Who: []string{parking.WhoResidents}}
	list = append(list, beside)
	for most, want := range map[int][]string{
		0:  {},
		2:  {"0", "10"},
		3:  {"0", "10", "20", "beside"},
		4:  {"0", "1", "10", "20", "beside"},
		6:  {"0", "1", "2", "10", "20", "21", "beside"},
		99: {"0", "1", "2", "3", "10", "20", "21", "22", "beside"},
	} {
		for _, limit := range []int{1, 3, len(list)} {
			got, asked := []string{}, map[geo.Point]bool{}
			for from := 0; from < len(list); from += limit {
				p := PageOfCarParks(list, from, min(from+limit, len(list)), most)
				d := parking.Details{Streets: make([]*string, len(p.At))}
				for i, at := range p.At {
					d.Streets[i], asked[at] = ptr("Ring"), true
				}
				for _, c := range p.Detailed(d) {
					if c.NearStreet != nil {
						got = append(got, c.ID)
					}
				}
			}
			if !slices.Equal(got, want) || len(asked) > most {
				t.Errorf("at most %d, limit %d: %q of %d look-ups, want %q", most, limit, got, len(asked), want)
			}
		}
	}
	if p := PageOfCarParks(list, 2, 2, 5); len(p.Keys) != 0 || len(p.At) != 0 {
		t.Errorf("no page: %+v", p)
	}
}
