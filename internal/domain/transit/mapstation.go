package transit

import "github.com/mavrovde/viafrei-api/internal/domain/geo"

// MapStationCategoryMax is the lowest-ranked StaDa category the live map
// draws: categories 1 to 3, the long-distance hubs, as the platform's map
// draws them.
const MapStationCategoryMax = 3

// MapStationFamily is the family of the live map's railway stations: DB
// InfraGO's station register (StaDa).
const MapStationFamily = "db_stada"

// MapStation is a railway station on the live map: its page slug, its name
// and its position.
type MapStation struct {
	Slug string
	Name string
	At   geo.Point
}
