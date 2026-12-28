package catalogue_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
)

// at is a named junction of key in the Gemeinde ags.
func at(code int, key, name, ags string) catalogue.RoadPoint {
	p := catalogue.RoadPoint{Code: code, Key: key, Name: name, Junction: true}
	if ags != "" {
		town := "Ort " + ags
		p.AGS, p.Town = &ags, &town
	}
	return p
}

// The number of a Land's road is another road in each Land: each section
// group of it is the road of the Land most of its points lie in, the lower
// key of two alike; a federal road is one page through every Land.
func TestARoadPageIsItsRoadInItsLand(t *testing.T) {
	in := func(group int, p catalogue.RoadPoint) catalogue.RoadPoint { p.Group = group; return p }
	got := map[string][]int{}
	for slug, ps := range catalogue.RoadsOf([]catalogue.RoadPoint{
		in(1, at(1, "L1", "a", "05111000")), in(1, at(2, "L1", "b", "05112000")), in(1, at(3, "L1", "c", "07111000")),
		in(2, at(4, "L1", "d", "07111000")),
		in(3, at(5, "L1", "e", "08111000")), in(3, at(6, "L1", "f", "06111000")),
		in(4, at(7, "L1", "g", "")), in(5, at(8, "L1", "h", "0")),
		in(6, at(9, "B96A", "i", "12111000")), in(7, at(10, "B96A", "j", "14111000")),
		in(8, at(11, "K1", "k", "05111000")),
	}) {
		for _, p := range ps {
			got[slug] = append(got[slug], p.Code)
		}
	}
	if want := map[string][]int{"nw/l1": {1, 2, 3}, "rp/l1": {4}, "he/l1": {5, 6}, "b96a": {9, 10}}; !reflect.DeepEqual(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
	if s := (catalogue.RoadPage{Key: "L249", Land: "01"}).Slug(); s != "sh/l249" {
		t.Errorf("slug %q", s)
	}
}

// A road holds something lasting with enough named junctions in enough
// Gemeinden and something to use at it; a motorway junction decides before
// a car park, that before a charging site, the first family by name.
func TestALastingRoadHasACourseAndSomethingToUse(t *testing.T) {
	rule := catalogue.LastingRule{Junctions: 3, Towns: 2}
	road := func(change func(ps []catalogue.RoadPoint)) []catalogue.RoadPoint {
		ps := []catalogue.RoadPoint{at(1, "B1", "a", "05111000"), at(2, "B1", "b", "05111000"), at(3, "B1", "c", "05112000")}
		change(ps)
		return ps
	}
	f1, f2, f3 := "p1", "p2", "c1"
	for _, c := range []struct {
		name   string
		points []catalogue.RoadPoint
		family string
		ok     bool
	}{
		{"a motorway", road(func(ps []catalogue.RoadPoint) { ps[0].Motorway, ps[1].Parking = true, &f1 }), "", true},
		{"a car park", road(func(ps []catalogue.RoadPoint) { ps[0].Parking, ps[1].Parking, ps[2].Charging = &f2, &f1, &f3 }), "p1", true},
		{"a charging site", road(func(ps []catalogue.RoadPoint) { ps[2].Charging = &f3 }), "c1", true},
		{"nothing to use", road(func([]catalogue.RoadPoint) {}), "", false},
		{"two of one name", road(func(ps []catalogue.RoadPoint) { ps[0].Motorway, ps[1].Name = true, "a" }), "", false},
		{"a landmark", road(func(ps []catalogue.RoadPoint) { ps[0].Motorway, ps[1].Junction = true, false }), "", false},
		{"no name", road(func(ps []catalogue.RoadPoint) { ps[0].Motorway, ps[1].Name = true, "" }), "", false},
		{"one Gemeinde", road(func(ps []catalogue.RoadPoint) { ps[0].Motorway, ps[2].AGS = true, ps[0].AGS }), "", false},
	} {
		if family, ok := rule.Holds(c.points); family != c.family || ok != c.ok {
			t.Errorf("%s: %q %t, want %q %t", c.name, family, ok, c.family, c.ok)
		}
	}
	all := append(road(func(ps []catalogue.RoadPoint) { ps[0].Motorway = true }), at(9, "B2", "x", "05111000"))
	for _, p := range road(func(ps []catalogue.RoadPoint) { ps[0].Parking = &f1 }) {
		p.Key, p.Code = "B10", p.Code+20
		all = append(all, p)
	}
	got := rule.LastingRoads(all, nil)
	if !slices.Equal(got, []catalogue.LastingRoad{{Slug: "b1"}, {Slug: "b10", Family: "p1"}}) {
		t.Errorf("listed %v", got)
	}
	if c := got[0].Credits(); !slices.Equal(c, []string{"bkg_gvisys", "bast_lcl"}) {
		t.Errorf("credits %v", c)
	}
	if c := got[1].Credits(); !slices.Equal(c, []string{"bkg_gvisys", "bast_lcl", "p1"}) {
		t.Errorf("credits %v", c)
	}
}

// A stored message that gives a place makes its road lasting, in its source's
// Land; one without a place, one of a source no road page reads and one on a
// motorway make none, and a road's course decides before its messages.
func TestAStoredMessageWithAPlaceMakesItsRoadLast(t *testing.T) {
	rule, ags := catalogue.LastingRule{Junctions: 1, Towns: 1}, "09111000"
	on := func(family, key string, ags *string) catalogue.RoadMessage {
		return catalogue.RoadMessage{Family: family, Key: key, AGS: ags}
	}
	course := at(1, "B1", "a", ags)
	course.Motorway = true
	got := rule.LastingRoads([]catalogue.RoadPoint{course}, []catalogue.RoadMessage{
		on("roadworks_bayern", "B1", &ags), on("roadworks_mv", "B2", &ags), on("roadworks_bayern", "B2", &ags), on("roadworks_bayern", "L7", &ags),
		on("roadworks_bayern", "L8", nil), on("charge", "B3", &ags), on("roadworks_bayern", "A9", &ags)})
	want := []catalogue.LastingRoad{{Slug: "b1"}, {Slug: "b2", Family: "roadworks_bayern", Told: true}, {Slug: "by/l7", Family: "roadworks_bayern", Told: true}}
	if !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
	if c := got[1].Credits(); !slices.Equal(c, []string{"bkg_gvisys", "roadworks_bayern"}) {
		t.Errorf("credits %v", c)
	}
}

// The Gemeinden of the places of a road's messages follow those of its
// points, by name, each once; a message without a place names none.
func TestTheMessagesOfARoadNameItsGemeindenToo(t *testing.T) {
	message := func(ags, town string) catalogue.RoadMessage {
		return catalogue.RoadMessage{AGS: &ags, Town: &town, Motorways: []catalogue.RoadMotorway{{Road: "A1", Name: town}}}
	}
	ms := []catalogue.RoadMessage{message("07111000", "Zell"), {}, message("05111000", "Ort 05111000"), message("06111000", "Au")}
	got := catalogue.RoadFactsOf([]catalogue.RoadPoint{at(1, "B1", "a", "05111000")}, ms)
	var towns []string
	for _, v := range got.Towns {
		towns = append(towns, v.Name)
	}
	if !slices.Equal(towns, []string{"Ort 05111000", "Au", "Zell"}) || !slices.Equal(got.Lands, []string{"05", "06", "07"}) || len(got.Motorways) != 3 || got.From != "a" || got.To != "a" || len(got.Messages) != 4 {
		t.Errorf("%+v", got)
	}
}

// The points follow the list's links within each section, the sections in
// the list's order; a link out of the road ends a chain, a ring starts at
// its lowest code, and a point that names itself is no ring.
func TestThePointsAreInRoadOrder(t *testing.T) {
	to := func(group, code int, next ...int) catalogue.RoadPoint {
		p := catalogue.RoadPoint{Group: group, Code: code}
		if len(next) > 0 {
			p.Next = &next[0]
		}
		return p
	}
	var got []int
	for _, p := range catalogue.InRoadOrder([]catalogue.RoadPoint{
		to(2, 10, 12), to(2, 11), to(2, 12, 11),
		to(1, 30, 20), to(1, 20, 99),
		to(3, 41, 40), to(3, 40, 42), to(3, 42, 41),
		to(4, 50, 50),
	}) {
		got = append(got, p.Code)
	}
	if want := []int{30, 20, 10, 12, 11, 50, 40, 42, 41}; !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
}

// The facts are the points' in road order, each Land, Gemeinde and
// motorway junction once; a Gemeinde without a stored slug has its name's.
func TestTheFactsOfARoadAreItsPoints(t *testing.T) {
	next := func(p catalogue.RoadPoint, n int) catalogue.RoadPoint { p.Next = &n; return p }
	stored := "ort-eins"
	first := next(at(3, "B1", "Anfang", "05111000"), 2)
	first.TownSlug = &stored
	first.Motorways = []catalogue.RoadMotorway{{Road: "A1", No: "77", Name: "Münster-Süd"}}
	second := next(at(2, "B1", "Mitte", "05111000"), 1)
	second.Motorways = []catalogue.RoadMotorway{{Road: "A1", No: "77", Name: "Münster-Süd"}, {Road: "A43", Name: "Münster-Süd"}}
	landmark := at(4, "B1", "Rathaus", "")
	landmark.Junction, landmark.Group = false, 1
	got := catalogue.RoadFactsOf([]catalogue.RoadPoint{at(1, "B1", "Ende", "07111000"), second, first, landmark}, nil)
	want := catalogue.RoadFacts{Lands: []string{"05", "07"}, Junctions: 3, From: "Anfang", To: "Ende",
		Towns:     []catalogue.RoadTown{{AGS: "05111000", Name: "Ort 05111000", Slug: "ort-eins"}, {AGS: "07111000", Name: "Ort 07111000", Slug: "ort-07111000"}},
		Motorways: []catalogue.RoadMotorway{{Road: "A1", No: "77", Name: "Münster-Süd"}, {Road: "A43", Name: "Münster-Süd"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%+v\nwant %+v", got, want)
	}
	if s := got.Motorways[0].Slug(); s != "a1/exit-77-muenster-sued" {
		t.Errorf("exit page %q", s)
	}
}
