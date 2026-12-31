package roads

import (
	"cmp"
	"slices"
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/placefacts"
)

const (
	// CarParkJunctionM is how far from a junction an OpenStreetMap car park
	// is listed at it, as the platform's motorway page reads them.
	CarParkJunctionM = 1000
)

// JunctionCarPark is an OpenStreetMap car park read at a junction: the
// junction's index among the road's junctions, the car park's name (nil when it
// has none), street, house number, point, extract date and its distance from
// the junction.
type JunctionCarPark struct {
	Junction int
	// Key is the place's key, by which its facts are read.
	Key         int64
	ID          string
	Name        *string
	Street      *string
	HouseNumber *string
	At          geo.Point
	ExtractDate *string
	Metres      int
	// Rule is who may park there.
	Rule parking.Rule
	// StreetSide, NearStreet and Facts are as parking.OSMCarPark's.
	StreetSide bool
	NearStreet *string
	Facts      placefacts.Facts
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
// first and in each part the spaces along streets last, then by distance, each
// with its junction.
func FoldCarParks(read CarParksAlong) []PlacedCarPark {
	var kept []JunctionCarPark
	for _, r := range read.CarParks {
		if !slices.ContainsFunc(kept, func(k JunctionCarPark) bool {
			return k.ID == r.ID || parking.SameSite(k.Name, k.At, k.Rule, r.Name, r.At, r.Rule)
		}) {
			kept = append(kept, r)
		}
	}
	part := map[bool]int{true: 1}
	slices.SortStableFunc(kept, func(a, b JunctionCarPark) int {
		return cmp.Or(a.Junction-b.Junction, part[a.Rule.Closed]-part[b.Rule.Closed], part[a.StreetSide]-part[b.StreetSide], a.Metres-b.Metres)
	})
	out := make([]PlacedCarPark, len(kept))
	for i, k := range kept {
		if parking.Unnamed(k.Name) {
			k.Name = nil
		} else {
			name := strings.TrimSpace(*k.Name)
			k.Name = &name
		}
		out[i] = PlacedCarPark{JunctionCarPark: k, Exit: read.Exits[k.Junction]}
	}
	return out
}

// StreetsWanted are the numbers of the car parks of page whose street is to be
// looked up: those without a name or a street.
func StreetsWanted(page []PlacedCarPark) (out []int) {
	for i, c := range page {
		if c.Name == nil && c.Street == nil {
			out = append(out, i)
		}
	}
	return out
}

// KerbsBefore are the spaces along streets that stand in list before from, at
// from's own junction: one of them may be the entry a space of the page that
// begins at from belongs to.
func KerbsBefore(list []PlacedCarPark, from int) (out []PlacedCarPark) {
	for i := from - 1; i >= 0 && list[i].Junction == list[from].Junction; i-- {
		if list[i].StreetSide {
			out = append(out, list[i])
		}
	}
	slices.Reverse(out)
	return out
}

// Detailed is a page of the list, behind the before car parks that stand before
// it (KerbsBefore), with what each car park states of itself and the street of
// each without a name, its own or the one looked up (by the numbers wanted). The
// spaces along one street of one junction under one rule are joined into the
// first, which is on one page alone.
func Detailed(all []PlacedCarPark, before int, wanted []int, d parking.Details) []PlacedCarPark {
	all = slices.Clone(all)
	for i, c := range all {
		all[i].Facts = d.Stated[c.Key].Facts
		if c.Name == nil {
			all[i].NearStreet = c.Street
		}
	}
	for i, n := range wanted {
		all[n].NearStreet = d.Streets[i]
	}
	first, page := []PlacedCarPark{}, []PlacedCarPark{}
	for i, c := range all {
		if slices.ContainsFunc(first, func(k PlacedCarPark) bool {
			return k.Junction == c.Junction && parking.SameKerb(k.NearStreet, k.At, k.Rule, c.NearStreet, c.At, c.Rule)
		}) && c.StreetSide {
			continue
		}
		if c.StreetSide {
			first = append(first, c)
		}
		if i >= before {
			page = append(page, c)
		}
	}
	return page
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
