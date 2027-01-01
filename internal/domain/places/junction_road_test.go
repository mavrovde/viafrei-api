package places

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// A node's road is every road whose LCL point's name agrees with it, else
// the nearest within 500 m, else none, as today's junctionRoad.
func TestAJunctionNodeLiesOnTheRoadItsNameAgreesWith(t *testing.T) {
	s := func(v string) *string { return &v }
	for _, c := range []struct {
		name string
		near []LCLPoint
		want string
	}{
		{"Kreuz Nürnberg-Hafen", []LCLPoint{{Road: "A6", Name: s("Nürnberg-Süd"), DistanceM: 300}, {Road: "A73", Name: s("AK Nürnberg-Hafen (A73)"), DistanceM: 900},
			{Road: "A73", Name: s("Nürnberg-Hafen"), DistanceM: 950}, {Road: "A6", Name: nil, DistanceM: 990}}, "A73"},
		{"Kreuz Hilden", []LCLPoint{{Road: "A3", Name: s("Hilden"), DistanceM: 100}, {Road: "A46", Name: s("Kreuz Hilden"), DistanceM: 200}}, "A3/A46"},
		{"Steinhausen", []LCLPoint{{Road: "A94", Name: s("München-Ost"), DistanceM: 400}}, "A94"},
		{"Joachimsplatz", []LCLPoint{{Road: "A215", Name: s("Blumenthal"), DistanceM: 800}}, ""},
		{"Joachimsplatz", nil, ""},
		{"", []LCLPoint{{Road: "A1", Name: s("A1"), DistanceM: 600}}, ""},
		{"Hafen", []LCLPoint{{Road: "A1", Name: s(""), DistanceM: 600}}, ""},
	} {
		got := JunctionRoad(c.name, c.near)
		if (got == nil) != (c.want == "") || got != nil && *got != c.want {
			t.Errorf("%s: %v, want %q", c.name, got, c.want)
		}
	}
}

// A node's number is the one the LCL points agreeing with its name give it
// on one motorway; two motorways, two numbers, a road read only from the
// nearest point, or no number state none.
func TestAJunctionNodeTakesTheNumberItsAgreeingPointsGive(t *testing.T) {
	s := func(v string) *string { return &v }
	for _, c := range []struct {
		name string
		near []LCLPoint
		want string
	}{
		{"Köln-Ehrenfeld", []LCLPoint{{Road: "A57", Name: s("Köln-Lövenich"), DistanceM: 200, Number: s("29")},
			{Road: "A57", Name: s("AS Köln-Ehrenfeld"), DistanceM: 300, Number: s(" 30 ")}, {Road: "A57", Name: s("Köln-Ehrenfeld"), DistanceM: 400}}, "30"},
		{"Kreuz Hilden", []LCLPoint{{Road: "A3", Name: s("Hilden"), DistanceM: 100, Number: s("19")}, {Road: "A46", Name: s("Kreuz Hilden"), DistanceM: 200, Number: s("27")}}, ""},
		{"Hilden", []LCLPoint{{Road: "A3", Name: s("Hilden"), DistanceM: 100, Number: s("19")}, {Road: "A3", Name: s("Hilden"), DistanceM: 150, Number: s("19a")}}, ""},
		{"Steinhausen", []LCLPoint{{Road: "A94", Name: s("München-Ost"), DistanceM: 400, Number: s("4")}}, ""},
		{"Hafen", []LCLPoint{{Road: "A1", Name: s("Hafen"), DistanceM: 600}, {Road: "A1", Name: nil, DistanceM: 700, Number: s("5")}}, ""},
		{"", []LCLPoint{{Road: "A1", Name: s("A1"), DistanceM: 600, Number: s("1")}}, ""},
		{"", []LCLPoint{{Road: "A1", Name: s("A1"), DistanceM: 400, Number: s("1")}}, "1"},
		// A name of no letter and no digit agrees with none, and is no missing one.
		{"–", []LCLPoint{{Road: "A1", Name: s("–"), DistanceM: 100, Number: s("1")}}, ""},
		{"Kreuz", []LCLPoint{{Road: "A1", Name: s("Hafen"), DistanceM: 100, Number: s("1")}}, ""},
	} {
		got := JunctionNumber(c.name, c.near)
		if (got == nil) != (c.want == "") || got != nil && *got != c.want {
			t.Errorf("%s: %v, want %q", c.name, got, c.want)
		}
	}
}

// Same-named nodes within the bound are one junction, the first kept; an
// unnamed node is never a twin.
func TestSameNamedJunctionNodesAreOne(t *testing.T) {
	at := func(lat float64) geo.Point { return geo.Point{Lat: lat, Lon: 11} }
	got := FoldSameNamed([]Junction{
		{ID: "a", Name: new("Köln-Süd"), Location: at(50)}, {ID: "b", Name: new("Koeln Sued"), Location: at(50.005)},
		{ID: "c", Name: new("Köln-Süd"), Location: at(50.1)}, {ID: "d", Location: at(50)}, {ID: "e", Location: at(50)},
	}, SameJunctionM)
	var ids string
	for _, j := range got {
		ids += j.ID
	}
	if ids != "acde" {
		t.Errorf("kept %s", ids)
	}
}
