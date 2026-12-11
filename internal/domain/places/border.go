package places

import (
	"cmp"
	"slices"
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// BorderQuery asks what a position that may lie outside Germany is told
// about Germany near it, as the platform's place page heads such a position
// ("Außerhalb Deutschlands — nächster deutscher Ort: Kehl, 4 km"):
// the nearest German Gemeinde within NearM and, when asked, the motorway
// border crossings near the position.
type BorderQuery struct {
	// NearM is how far the nearest German Gemeinde may lie; 0 reads none.
	NearM float64
	// Crossings asks the motorway border crossings.
	Crossings bool
	// CrossingsMax is the most crossings listed, CrossingsNearM how far
	// from the position one may lie, Candidates how many of the motorway
	// points nearest the position are judged, and LineM how near the
	// national boundary line a point must lie to be a crossing.
	CrossingsMax, Candidates int
	CrossingsNearM, LineM    float64
}

// BorderGemeinde is the German Gemeinde nearest a position abroad: its
// centroid's distance, as the platform measures it (nearestGemeinde).
type BorderGemeinde struct {
	Code, Name string
	At         geo.Point
	Metres     float64
	Family     string
	// Slug is its place slug; nil when it has no place page.
	Slug *string
}

// BorderCrossing is a motorway crossing the national border near a
// position: the road, the location code list's name of its point there
// (empty when it names none) and the point's distance.
type BorderCrossing struct {
	Road, Name string
	Metres     float64
}

// CrossingCandidate is one of the motorway points nearest a position, as
// the candidates' read returns them, nearest first.
type CrossingCandidate struct {
	Road   string
	Name   *string
	At     geo.Point
	Metres float64
}

// PickCrossings are the crossings to list, as the platform picks them
// (pickCrossings): of the candidates the boundary judged near its line
// (near, their 1-based positions), nearest first, one per motorway (its
// nearest such point), at most most, within nearM; nearest first, a tie by
// road.
func PickCrossings(candidates []CrossingCandidate, near []int, most int, nearM float64) []BorderCrossing {
	out := []BorderCrossing{}
	roads := map[string]bool{}
	for _, i := range slices.Sorted(slices.Values(near)) {
		if i < 1 || i > len(candidates) || len(out) == most {
			continue
		}
		c := candidates[i-1]
		if c.Metres > nearM || roads[c.Road] {
			continue
		}
		roads[c.Road] = true
		out = append(out, BorderCrossing{Road: c.Road, Name: *cmp.Or(c.Name, new(string)), Metres: c.Metres})
	}
	slices.SortStableFunc(out, func(a, b BorderCrossing) int {
		return cmp.Or(cmp.Compare(a.Metres, b.Metres), strings.Compare(a.Road, b.Road))
	})
	return out
}
