package roads

import "github.com/mavrovde/viafrei-api/internal/domain/geo"

// NearMunicipality is the municipality whose centre is nearest to a point. The
// register gives a centre and no boundary, so the point is said to lie near it,
// never in it.
type NearMunicipality struct {
	Town
	// District is the name of its district, as the register writes it; nil when
	// it names none.
	District  *string
	DistanceM int
}

// Unplaced are the points of items that no stretch between junctions places:
// each point once, in their order.
func Unplaced(items []Situation) []geo.Point {
	var out []geo.Point
	seen := map[geo.Point]bool{}
	for _, v := range items {
		if v.Location != nil && !v.Place.Placed() && !seen[*v.Location] {
			seen[*v.Location] = true
			out = append(out, *v.Location)
		}
	}
	return out
}

// SetNear sets the municipality near each of items that Unplaced asks for, and
// says whether one has any.
func SetNear(items []Situation, near map[geo.Point]NearMunicipality) bool {
	some := false
	for i := range items {
		v := &items[i]
		if v.Location == nil || v.Place.Placed() {
			continue
		}
		if m, ok := near[*v.Location]; ok {
			v.Near, some = &m, true
		}
	}
	return some
}
