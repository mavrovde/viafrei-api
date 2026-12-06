package places

import "github.com/mavrovde/viafrei-api/internal/domain/geo"

// MapTownsMax is the most towns one answer of the map's town layer lists:
// above the BKG gazetteer's 10,956 Gemeinden (2026), so a client may hold the
// national layer, as the platform's map does, and still a bound.
const MapTownsMax = 12000

// MapTownsDefault is how many towns the layer lists when no limit is asked:
// the platform's bound on the labels one map frame weighs.
const MapTownsDefault = 400

// Box is a rectangle in WGS 84 degrees: West < East, South < North.
type Box struct{ West, South, East, North float64 }

// MapTownsQuery asks the map's town layer: the Gemeinden of at least
// MinPopulation people, within Box when it is set, the Limit largest.
type MapTownsQuery struct {
	Box           *Box
	MinPopulation int
	Limit         int
}

// MapTown is a town the platform's maps draw as context: an open Gemeinde
// of the BKG gazetteer with its label point, its key and its place page
// slug (nil when none is assigned). Its population ranks the layer and is
// never answered (the data steward's ruling on the map context).
type MapTown struct {
	AGS  string
	Name string
	Slug *string
	At   geo.Point
}
