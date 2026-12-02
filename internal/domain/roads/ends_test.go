package roads

import (
	"strings"
	"testing"
)

// A motorway of two pieces with a gap, laid west to east, and a two-point
// connector branching off the western piece: the ends are the outer named
// junctions of the pieces, never the connector's.
func TestEndsOfLaysThePiecesAndPlacesTheSpur(t *testing.T) {
	pts := []LCLPoint{
		// The eastern piece, listed first and coded low: its place is by
		// where it starts along the road, not by its codes.
		{Code: 10, Type: 1, Name: "Ost-Mitte", Next: 11, Lat: 50, Lon: 9.0},
		{Code: 11, Type: 1, Name: " Ostende ", Next: 0, Lat: 50, Lon: 9.5},
		// The western piece, the longest chain: it sets the direction.
		{Code: 20, Type: 1, Name: "Westende", Next: 21, Lat: 50, Lon: 7.0},
		{Code: 21, Type: 2, Name: "", Next: 22, Lat: 50, Lon: 7.5},
		{Code: 22, Type: 1, Name: "West-Mitte", Next: 23, Lat: 50, Lon: 8.0},
		{Code: 23, Type: 1, Name: "Vor der Lücke", Next: 20, Lat: 50, Lon: 8.5}, // a cycle back: never followed twice
		// A connector starting at the western end: a spur, not the road's start.
		{Code: 5, Type: 1, Name: "Flughafen", Next: 6, Lat: 50.004, Lon: 6.999},
		{Code: 6, Type: 1, Name: "Flughafen-Nord", Next: 0, Lat: 50.02, Lon: 6.99},
		{Code: 20, Type: 1, Name: "a repeated code is read once", Lat: 0, Lon: 0},
	}
	e := EndsOf(pts)
	if e == nil || e.From != "Westende" || e.To != "Ostende" {
		t.Fatalf("ends: %+v", e)
	}
	order := RoadOrder(pts)
	var names []string
	for _, p := range order {
		names = append(names, p.Name)
	}
	want := []string{"Westende", "Flughafen", "Flughafen-Nord", "", "West-Mitte", "Vor der Lücke", "Ost-Mitte", " Ostende "}
	if len(names) != len(want) {
		t.Fatalf("order: %q", names)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("order: %q", names)
		}
	}
}

func TestEndsOfNeedsTwoNamedEndsThatDiffer(t *testing.T) {
	for name, pts := range map[string][]LCLPoint{
		"none":      nil,
		"one":       {{Code: 1, Type: 1, Name: "A"}},
		"same name": {{Code: 1, Type: 1, Name: "A", Next: 2}, {Code: 2, Type: 1, Name: "A ", Lon: 1}},
		"unnamed":   {{Code: 1, Type: 1, Name: "A", Next: 2}, {Code: 2, Type: 3, Name: "B", Lon: 1}},
	} {
		if e := EndsOf(pts); e != nil {
			t.Errorf("%s: %+v", name, e)
		}
	}
	// Every point a cycle: it starts at its smallest code.
	if e := EndsOf([]LCLPoint{{Code: 2, Type: 1, Name: "B", Next: 1, Lon: 1}, {Code: 1, Type: 1, Name: "A", Next: 2}}); e == nil || e.From != "A" || e.To != "B" {
		t.Errorf("cycle: %+v", e)
	}
	// Two spurs, each after the nearest of the road's own points (the first
	// of equals), never after a spur placed before it; two pieces starting
	// at one spot are laid by their codes.
	two := []LCLPoint{
		{Code: 30, Type: 1, Name: "B1", Next: 31, Lat: 51, Lon: 7}, {Code: 31, Type: 1, Name: "B2", Next: 32, Lat: 51, Lon: 8}, {Code: 32, Type: 1, Name: "B3", Lat: 51, Lon: 9},
		{Code: 20, Type: 1, Name: "A1", Next: 21, Lat: 51, Lon: 7}, {Code: 21, Type: 1, Name: "A2", Next: 22, Lat: 51, Lon: 8}, {Code: 22, Type: 1, Name: "A3", Lat: 51, Lon: 9},
		{Code: 40, Type: 1, Name: "S1", Lat: 51.001, Lon: 9},
		{Code: 50, Type: 1, Name: "S2", Lat: 51.001, Lon: 9.001},
	}
	var got []string
	for _, p := range RoadOrder(two) {
		got = append(got, p.Name)
	}
	if want := "A1 A2 A3 S2 S1 B1 B2 B3"; strings.Join(got, " ") != want {
		t.Errorf("two spurs: %q, want %q", got, want)
	}
	if got := RoadOrder(nil); len(got) != 0 {
		t.Errorf("empty: %v", got)
	}
}
