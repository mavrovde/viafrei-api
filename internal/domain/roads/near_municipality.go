package roads

import (
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// NearMunicipality is the municipality of a point, as the description of a
// position names it: the one the nearest address names as its town (Inside), else
// the one whose centre is nearest. The register gives a centre and no boundary,
// so of the second the point is said to lie near it, never in it.
type NearMunicipality struct {
	Town
	Inside bool
	// AddressFamily is the family of the address that named it; "" for none.
	AddressFamily string
	// District is the name of its district, as the register writes it; nil when
	// it names none.
	District  *string
	DistanceM int
}

// Unplaced are the points of items that no stretch between junctions places:
// each point once, in their order, at most limit.
func Unplaced(items []Situation, limit int) []geo.Point {
	var out []geo.Point
	seen := map[geo.Point]bool{}
	for _, v := range items {
		if len(out) == limit {
			break
		}
		if v.Location != nil && !v.Place.Placed() && !seen[*v.Location] {
			seen[*v.Location] = true
			out = append(out, *v.Location)
		}
	}
	return out
}

// SetNear sets the municipality of each of items that Unplaced asks for, and
// returns the addresses' families that named one and whether one has any. A
// nearest centre in another Land than the situation's own, or beside one whose
// Land is unknown, is a neighbour's and names none: Reinbek is nearer to the
// east of Hamburg than Hamburg's own centre is.
func SetNear(items []Situation, near map[geo.Point]NearMunicipality) (addresses []string, some bool) {
	seen := map[string]bool{}
	for i := range items {
		v := &items[i]
		if v.Location == nil || v.Place.Placed() {
			continue
		}
		m, ok := near[*v.Location]
		if !ok || !m.Inside && (v.State == nil || !strings.HasPrefix(m.AGS, *v.State)) {
			continue
		}
		v.Near, some = &m, true
		if m.Inside && !seen[m.AddressFamily] {
			seen[m.AddressFamily] = true
			addresses = append(addresses, m.AddressFamily)
		}
	}
	return addresses, some
}
