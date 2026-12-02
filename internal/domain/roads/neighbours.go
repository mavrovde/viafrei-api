package roads

import (
	"cmp"
	"slices"

	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// The town classes of the platform's motorway pages: a Großstadt from
// BigTownPopulation, a Mittelstadt from MidTownPopulation, each "along" a
// motorway with a junction within its reach of its point.
const (
	BigTownPopulation = 100_000
	MidTownPopulation = 20_000
	BigTownReachM     = 15_000
	MidTownReachM     = 8_000
	SmallTownReachM   = 3_000
)

// NeighboursQuery asks for the towns around a place: those of at least
// MinPopulation within RadiusM metres of it, at most Limit, nearest first.
type NeighboursQuery struct {
	MinPopulation int
	RadiusM       int
	Limit         int
}

// NeighbourRoad is a motorway a town is along, at its nearest junction
// (Code, a location code, in the Land State; nil when none is placed), with
// the lamp of that junction's one-junction view (nil when not judged).
type NeighbourRoad struct {
	Road  string
	Code  int
	State *string
	Lamp  *Lamp
}

// Neighbour is a town around a place with the motorways it is along,
// nearest first; Roads is nil when they were not read.
type Neighbour struct {
	Place places.Place
	Roads []NeighbourRoad
}

// NeighboursRead is the towns around a place and the lamp page of every
// junction their motorways are read at.
type NeighboursRead struct {
	Neighbours []Neighbour
	Pages      map[JunctionRef]Page
}

// townRank is the class rank of a population: a Großstadt first, then a
// Mittelstadt, then any other town.
func townRank(population *int) int {
	n := 0
	if population != nil {
		n = *population
	}
	switch {
	case n >= BigTownPopulation:
		return 0
	case n >= MidTownPopulation:
		return 1
	}
	return 2
}

// OrderNeighbours orders the towns as the platform's "Nachbarorte" card
// does: the Großstädte first, then the Mittelstädte, then any other, each
// nearest first, then by official key.
func OrderNeighbours(ns []Neighbour) {
	key := func(p places.Place) string {
		if p.OfficialKey == nil {
			return ""
		}
		return *p.OfficialKey
	}
	dist := func(p places.Place) int {
		if p.DistanceM == nil {
			return 0
		}
		return *p.DistanceM
	}
	slices.SortStableFunc(ns, func(a, b Neighbour) int {
		return cmp.Or(cmp.Compare(townRank(a.Place.Population), townRank(b.Place.Population)),
			cmp.Compare(dist(a.Place), dist(b.Place)), cmp.Compare(key(a.Place), key(b.Place)))
	})
}

// lampRank orders the lamps from the best.
var lampRank = map[Lamp]int{LampGreen: 1, LampAmber: 2, LampRed: 3}

// Lamp is the worst lamp of the town's motorways that were judged; nil when
// it is along none or none was judged.
func (n Neighbour) Lamp() *Lamp {
	var worst *Lamp
	for _, r := range n.Roads {
		if r.Lamp != nil && (worst == nil || lampRank[*r.Lamp] > lampRank[*worst]) {
			worst = r.Lamp
		}
	}
	return worst
}
