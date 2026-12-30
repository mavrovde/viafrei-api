package roads

import (
	"cmp"
	"slices"
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
)

const (
	// CarParkJunctionM is how far from a junction an OpenStreetMap car park
	// is listed at it, as the platform's motorway page reads them.
	CarParkJunctionM = 1000
)

// JunctionCarPark is an OpenStreetMap car park read at a junction: the
// junction's index among the road's junctions, the car park's name, street,
// house number, point, extract date and its distance from the junction.
type JunctionCarPark struct {
	Junction    int
	ID          string
	Name        string
	Street      *string
	HouseNumber *string
	At          geo.Point
	ExtractDate *string
	Metres      int
	// Rule is who may park there.
	Rule parking.Rule
	// AtJunction is how many car parks lie within reach of the junction.
	AtJunction int
}

// CarParksAlong is the read of a motorway's car parks: its junctions and
// the car parks read at each, by the junctions' location codes, those a
// visitor's car may use first, then by distance.
type CarParksAlong struct {
	Exits    []Junction
	CarParks []JunctionCarPark
}

// PlacedCarPark is a car park listed along a motorway with its junction.
type PlacedCarPark struct {
	JunctionCarPark
	Exit Junction
}

// FoldCarParks lists the car parks read along a motorway, in the order read:
// each once, one per parking name and rule within parking.OSMSameSiteM (the
// first kept), then by the junctions' order, those a visitor's car may use
// first, then by distance, each with its junction.
func FoldCarParks(read CarParksAlong) []PlacedCarPark {
	var kept []JunctionCarPark
	for _, r := range read.CarParks {
		if !slices.ContainsFunc(kept, func(k JunctionCarPark) bool {
			return k.ID == r.ID || parking.SameSite(&k.Name, k.At, k.Rule, &r.Name, r.At, r.Rule)
		}) {
			kept = append(kept, r)
		}
	}
	part := map[bool]int{true: 1}
	slices.SortStableFunc(kept, func(a, b JunctionCarPark) int {
		return cmp.Or(a.Junction-b.Junction, part[a.Rule.Closed]-part[b.Rule.Closed], a.Metres-b.Metres)
	})
	out := make([]PlacedCarPark, len(kept))
	for i, k := range kept {
		k.Name = strings.TrimSpace(k.Name)
		out[i] = PlacedCarPark{JunctionCarPark: k, Exit: read.Exits[k.Junction]}
	}
	return out
}

// CarParksNotRead is how many car parks lie at the junctions beyond those
// read at each.
func CarParksNotRead(read CarParksAlong) int {
	n, seen := -len(read.CarParks), map[int]bool{}
	for _, c := range read.CarParks {
		if !seen[c.Junction] {
			seen[c.Junction] = true
			n += c.AtJunction
		}
	}
	return n
}
