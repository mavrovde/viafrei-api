package roads

import (
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
)

// The weather card of a motorway page, as the platform's page reads it:
// the warnings in force, or starting within the look-ahead, whose area
// holds one of the road's points, worst first, at most MotorwayWarningsMax.
const (
	MotorwayWarningsMax = 20
	// JunctionReachM is how far a point of the road may lie from a
	// junction and still be placed at it: the page places a point at its
	// nearest junction within this reach.
	JunctionReachM = 15_000
)

// RoadWarning is a warning with the road's points its area holds, in the
// road's point order.
type RoadWarning struct {
	weather.Warning
	Points []geo.Point
}

// RoadWarnings are the warnings on a road with the road's junctions in
// number order (Motorway.Exits' order).
type RoadWarnings struct {
	Warnings []RoadWarning
	Exits    []Junction
}

// PlacedWarning is a warning on a motorway with the stretch it covers: the
// first and the last junction, in number order, at which a point it holds
// is placed, nil when none is within reach; and the point the page links
// the warning at, the middle one it holds.
type PlacedWarning struct {
	weather.Warning
	From, To *Junction
	At       *geo.Point
}

// NearestJunction is the index in exits of the junction nearest p, at most
// JunctionReachM away, the later one on a tie, as the page places a point;
// -1 when none is.
func NearestJunction(exits []Junction, p geo.Point) int {
	best, bestM := -1, float64(JunctionReachM)
	for i, j := range exits {
		if m := geo.MetresBetween(p, geo.Point{Lat: j.Lat, Lon: j.Lon}); m <= bestM {
			best, bestM = i, m
		}
	}
	return best
}

// PlaceWarnings places each warning on the road, in the given order.
func PlaceWarnings(r RoadWarnings) []PlacedWarning {
	out := make([]PlacedWarning, len(r.Warnings))
	for i, w := range r.Warnings {
		out[i] = PlacedWarning{Warning: w.Warning}
		lo, hi := -1, -1
		for _, p := range w.Points {
			k := NearestJunction(r.Exits, p)
			if k < 0 {
				continue
			}
			if lo < 0 || k < lo {
				lo = k
			}
			hi = max(hi, k)
		}
		if lo >= 0 {
			from, to := r.Exits[lo], r.Exits[hi]
			out[i].From, out[i].To = &from, &to
		}
		if len(w.Points) > 0 {
			at := w.Points[len(w.Points)/2]
			out[i].At = &at
		}
	}
	return out
}
