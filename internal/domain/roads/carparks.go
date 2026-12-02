package roads

import (
	"slices"
	"strings"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
)

const (
	// CarParkJunctionM is how far from a junction an OpenStreetMap car park
	// is listed at it, as the platform's motorway page reads them.
	CarParkJunctionM = 1000
	// CarParksPerJunction is how many car parks, nearest first, each
	// junction lists, as the platform's motorway page reads them.
	CarParksPerJunction = 3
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
}

// CarParksAlong is the read of a motorway's car parks: its junctions and
// the car parks read at each, by the junctions' location codes, then
// distance.
type CarParksAlong struct {
	Exits    []Junction
	CarParks []JunctionCarPark
}

// PlacedCarPark is a car park listed along a motorway with its junction.
type PlacedCarPark struct {
	JunctionCarPark
	Exit Junction
}

// FoldCarParks lists the car parks read along a motorway as the platform's
// motorway page lists them: in the order read, one per parking name within
// parking.OSMSameSiteM (the first kept), then by the junctions' order and
// name, each with its junction.
func FoldCarParks(read CarParksAlong) []PlacedCarPark {
	var kept []JunctionCarPark
	for _, r := range read.CarParks {
		if !slices.ContainsFunc(kept, func(k JunctionCarPark) bool {
			return parking.SameSite(&k.Name, k.At, &r.Name, r.At)
		}) {
			kept = append(kept, r)
		}
	}
	german := collate.New(language.German)
	slices.SortStableFunc(kept, func(a, b JunctionCarPark) int {
		if a.Junction != b.Junction {
			return a.Junction - b.Junction
		}
		return german.CompareString(strings.TrimSpace(a.Name), strings.TrimSpace(b.Name))
	})
	out := make([]PlacedCarPark, len(kept))
	for i, k := range kept {
		k.Name = strings.TrimSpace(k.Name)
		out[i] = PlacedCarPark{JunctionCarPark: k, Exit: read.Exits[k.Junction]}
	}
	return out
}
