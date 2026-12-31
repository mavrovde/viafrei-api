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
	seen, named := map[string]bool{}, []int{} // the places kept, and the numbers of those with a name
	for _, r := range read.CarParks {
		if seen[r.ID] || r.Name != nil && slices.ContainsFunc(named, func(n int) bool {
			k := &kept[n]
			return parking.SameSite(k.Name, k.At, k.Rule, r.Name, r.At, r.Rule)
		}) {
			continue
		}
		if seen[r.ID] = true; r.Name != nil {
			named = append(named, len(kept))
		}
		kept = append(kept, r)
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

// CarParkPage is a page of the list of FoldCarParks to be told what its car
// parks state (Detailed).
type CarParkPage struct {
	// At are the points whose streets say where the car parks without a name and
	// a street are, Keys the places of the page.
	At   []geo.Point
	Keys []int64
	// all is the page behind the before spaces along streets that stand before it
	// at its first junction: one of them may be the entry a space of the page
	// belongs to. of is the number in At of each, -1 for none.
	all    []PlacedCarPark
	before int
	of     []int
}

// PageOfCarParks is the page of list from the entry from up to to. Of the whole
// list at most so many streets are looked up: the first of every junction, then
// the second of every junction and so on, so a car park says the same on every
// page.
func PageOfCarParks(list []PlacedCarPark, from, to, most int) (p CarParkPage) {
	if from >= to {
		return p
	}
	of := streetPoints(list, most)
	add := func(i int) {
		at := -1
		if of[i] != nil {
			if at = slices.Index(p.At, *of[i]); at < 0 {
				at, p.At = len(p.At), append(p.At, *of[i])
			}
		}
		p.all, p.of = append(p.all, list[i]), append(p.of, at)
	}
	first := from
	for first > 0 && list[first-1].Junction == list[from].Junction {
		first--
	}
	for i := first; i < from; i++ {
		if list[i].StreetSide {
			add(i)
		}
	}
	p.before = len(p.all)
	for i := from; i < to; i++ {
		add(i)
		p.Keys = append(p.Keys, list[i].Key)
	}
	return p
}

// streetPoints is, for each car park of the list, the point whose street says
// where it is (parking.StreetPoints of its junction), nil for one that has a name
// or a street of its own and beyond the bound (PageOfCarParks).
func streetPoints(list []PlacedCarPark, most int) []*geo.Point {
	at, nth := map[int]*parking.StreetPoints{}, make([]int, len(list))
	var wanted []int // how many junctions want an nth look-up
	for i, c := range list {
		if nth[i] = -1; c.Name != nil || c.Street != nil {
			continue
		}
		points := at[c.Junction]
		if points == nil {
			points = parking.NewStreetPoints(len(list))
			at[c.Junction] = points
		}
		held := len(points.At)
		if nth[i] = points.Of(c.At, c.StreetSide); len(points.At) > held {
			if len(wanted) == held {
				wanted = append(wanted, 0)
			}
			wanted[held]++
		}
	}
	left := make([]int, len(wanted)) // of the nth look-ups, how many are made
	for n, w := range wanted {
		left[n] = min(w, most)
		most -= left[n]
	}
	out, made := make([]*geo.Point, len(list)), map[[2]int]bool{}
	for i, c := range list {
		n := nth[i]
		if n < 0 {
			continue
		}
		key := [2]int{c.Junction, n}
		if _, seen := made[key]; !seen {
			made[key] = left[n] > 0
			left[n]--
		}
		if made[key] {
			out[i] = &at[c.Junction].At[n]
		}
	}
	return out
}

// Detailed are the car parks of the page with what each states of itself and the
// street of each without a name, its own or the one looked up. The spaces along
// one street of one junction under one rule are joined into the first, which is
// on one page alone.
func (p CarParkPage) Detailed(d parking.Details) []PlacedCarPark {
	first, page := []PlacedCarPark{}, []PlacedCarPark{}
	for i, c := range p.all {
		c.Facts = d.Stated[c.Key].Facts
		switch {
		case c.Name != nil:
		case c.Street != nil:
			c.NearStreet = c.Street
		case p.of[i] >= 0:
			c.NearStreet = d.Streets[p.of[i]]
		}
		if c.StreetSide {
			if slices.ContainsFunc(first, func(k PlacedCarPark) bool {
				return k.Junction == c.Junction && parking.SameKerb(k.NearStreet, k.At, k.Rule, c.NearStreet, c.At, c.Rule)
			}) {
				continue
			}
			first = append(first, c)
		}
		if i >= p.before {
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
