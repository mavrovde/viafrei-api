package roads

import (
	"slices"
	"testing"
)

func TestCompareMotorwaysByNumberThenText(t *testing.T) {
	got := []string{"A100", "B9", "A7", "A10", "A2", "Ax", "A7"}
	slices.SortStableFunc(got, CompareMotorways)
	if !slices.Equal(got, []string{"A2", "A7", "A7", "A10", "A100", "Ax", "B9"}) {
		t.Errorf("order %v", got)
	}
}

// The interchange an exit is: an AK or AD with a name, its named points of
// two or more motorways by the motorways' numbers then codes, the first
// canonical and naming it; the exit's own point with its register number
// and name; an unnamed point or a repeated one left out.
func TestInterchangeOfPlacesTheExitsInterchange(t *testing.T) {
	no := strp("12")
	j := RegisterJunction{Code: 70002, No: no, Name: "Kreuz Neun", Type: "AK"}
	points := []InterchangePoint{
		{Road: "A7", Code: 70002, Name: "Kreuz Neun (alt)"},
		{Road: "A10", Code: 100001, Name: " Kreuz Neun "},
		{Road: "A10", Code: 100001, Name: " Kreuz Neun "},
		{Road: "A5", Code: 50009, Name: "Kreuz Neun"},
		{Road: "A5", Code: 50001, Name: "Kreuz Neun"},
		{Road: "A3", Code: 30001, Name: ""},
	}
	x := InterchangeOf("A7", j, points)
	if x == nil || x.Kind != "AK" || x.Name != "Kreuz Neun" {
		t.Fatalf("interchange %+v", x)
	}
	var got []string
	for _, p := range x.Points {
		got = append(got, p.Road+":"+p.Name)
	}
	if !slices.Equal(got, []string{"A5:Kreuz Neun", "A5:Kreuz Neun", "A7:Kreuz Neun", "A10: Kreuz Neun "}) || x.Points[0].Code != 50001 || x.Points[2].No != no {
		t.Errorf("points %v %+v", got, x.Points)
	}
	if points[0].Name != "Kreuz Neun (alt)" {
		t.Error("the input changed")
	}
	// the canonical point names it
	if x := InterchangeOf("A10", RegisterJunction{Code: 100001, Name: "Neun", Type: "AD"}, points[:3]); x == nil || x.Kind != "AD" || x.Name != "Kreuz Neun (alt)" {
		t.Errorf("triangle %+v", x)
	}
	for name, c := range map[string]struct {
		j      RegisterJunction
		points []InterchangePoint
	}{
		"an exit":            {RegisterJunction{Code: 70002, Name: "Kreuz Neun", Type: "AS"}, points},
		"unnamed":            {RegisterJunction{Code: 70002, Name: " ", Type: "AK"}, points},
		"one motorway":       {j, []InterchangePoint{{Road: "A7", Code: 70002}, {Road: "A3", Code: 30001}, {Road: "A7", Code: 70009, Name: "Kreuz Neun"}}},
		"not among the read": {j, points[1:]},
	} {
		if x := InterchangeOf("A7", c.j, c.points); x != nil {
			t.Errorf("%s: %+v", name, x)
		}
	}
}
