package roads

import (
	"slices"
	"testing"
)

// fuelRegister is a line of five named junctions (Nord, Mitte, Süd and two
// beyond) with a named service area beside Mitte, an unnamed one beside
// Süd, a plain point between, and a service area near no junction.
func fuelRegister() Register {
	return RegisterOf([]LCLPoint{
		{Code: 1, Type: 1, Subtype: 3, Name: "Nord", Next: 2, Lat: 50, Lon: 9.0},
		{Code: 2, Type: 1, Subtype: 3, Name: "Mitte", Next: 3, Lat: 50, Lon: 9.1},
		{Code: 3, Type: 3, Subtype: 3, Name: "Rasthof Mitte", Next: 4, Lat: 50, Lon: 9.101},
		{Code: 4, Type: 3, Subtype: 4, Name: "Parkplatz", Next: 5, Lat: 50, Lon: 9.15},
		{Code: 5, Type: 1, Subtype: 3, Name: "Süd", Next: 6, Lat: 50, Lon: 9.2},
		{Code: 6, Type: 3, Subtype: 3, Next: 7, Lat: 50, Lon: 9.201},
		{Code: 7, Type: 3, Subtype: 3, Name: "Rasthof Fern", Next: 8, Lat: 50, Lon: 9.6},
		{Code: 8, Type: 1, Subtype: 3, Name: "Ost", Next: 9, Lat: 50, Lon: 10.0},
		{Code: 9, Type: 1, Subtype: 3, Name: "Ende", Lat: 50, Lon: 10.1},
	})
}

// The register marks every service area of the line, named or not.
func TestRegisterOfMarksTheServiceAreasOnTheLine(t *testing.T) {
	var marked []int
	for _, p := range fuelRegister().Line[0] {
		if p.Service {
			marked = append(marked, p.Code)
		}
	}
	if !slices.Equal(marked, []int{3, 6, 7}) {
		t.Errorf("%v", marked)
	}
}

// The anchors are every junction and service area in road order, each
// with its radius and its place on the line; a service area is in a
// stretch by its nearest junction, and one near none is in no stretch.
// fuelReach is the default reach of the roads.motorway_fuel_* settings,
// the platform's FUEL_SERVICE_AREA_M and FUEL_JUNCTION_M.
var fuelReach = FuelReach{ServiceAreaM: 400, JunctionM: 1500}

func TestFuelAnchorsAreTheJunctionsAndServiceAreas(t *testing.T) {
	r := fuelRegister()
	a := FuelAnchorsOf(r, nil, fuelReach)
	if !slices.Equal(a.Codes, []int{1, 2, 3, 5, 6, 7, 8, 9}) || !slices.Equal(a.Ord, []int{1, 2, 3, 5, 6, 7, 8, 9}) ||
		!slices.Equal(a.Radius, []float64{1500, 1500, 400, 1500, 400, 400, 1500, 1500}) ||
		!slices.Equal(a.Service, []bool{false, false, true, false, true, true, false, false}) || a.Lons[2] != 9.101 || a.Lats[2] != 50 {
		t.Fatalf("%+v", a)
	}
	if len(a.ServiceNames) != 2 || a.ServiceNames[3] != "Rasthof Mitte" || a.ServiceNames[7] != "Rasthof Fern" {
		t.Errorf("names %v", a.ServiceNames)
	}
	st, err := StretchOf(r, StretchQuery{From: "58:1:2", To: "58:1:5"})
	if err != nil {
		t.Fatal(err)
	}
	if s := FuelAnchorsOf(r, st, fuelReach); !slices.Equal(s.Codes, []int{2, 3, 5, 6}) || len(s.ServiceNames) != 1 {
		t.Errorf("stretch %+v", s)
	}
	if s := FuelAnchorsOf(Register{}, nil, fuelReach); len(s.Ord) != 0 || s.ServiceNames == nil {
		t.Errorf("no line %+v", s)
	}
}

// A station's code is its junction's place, or none for a service area.
func TestFuelAlongPlacesAJunctionByItsCode(t *testing.T) {
	a := FuelAlong{Junctions: fuelRegister().Junctions}
	if a.JunctionAt(5) != 2 || a.JunctionAt(1) != 0 || a.JunctionAt(3) != -1 {
		t.Errorf("%d %d %d", a.JunctionAt(5), a.JunctionAt(1), a.JunctionAt(3))
	}
}
