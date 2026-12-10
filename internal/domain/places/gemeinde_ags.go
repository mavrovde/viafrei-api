package places

import "github.com/mavrovde/viafrei-api/internal/domain/geo"

// AgsGemeinde is a Gemeinde read by its official key, as the platform names
// one by it (GEMEINDE_BY_AGS_SQL): its gazetteer name and point, and the
// slug of its place page, the one stored for its key (StoredSlug, nil when
// none is) else its name made a slug, as the platform links it
// (placeSlugOf).
type AgsGemeinde struct {
	AGS        string
	Name       string
	Location   geo.Point
	StoredSlug *string
	Family     string
}

// LandOf is the Land the two-digit key an official key starts with names
// (Laender); false for a key of none.
func LandOf(ags string) (AgsLand, bool) {
	if len(ags) < 2 {
		return AgsLand{}, false
	}
	for _, l := range Laender {
		if l.AGS == ags[:2] {
			return l, true
		}
	}
	return AgsLand{}, false
}
