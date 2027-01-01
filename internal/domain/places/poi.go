package places

import (
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/placefacts"
)

// PoiCategories are the OpenStreetMap families a place of interest is
// searched in, as on the platform.
var PoiCategories = []string{"office", "amenity", "shop", "tourism", "healthcare", "leisure", "industrial", "historic", "natural", "building"}

// PoiReach is how far a search pages: the platform lists at most 50 matches.
const PoiReach = 50

// Poi is a place of interest OpenStreetMap maps.
type Poi struct {
	// Key is the platform's own stable id of the place of interest, as its
	// place search keys it (poi:<id>).
	Key           int64
	ID            string
	Name          *string
	Category      string
	CategoryValue *string
	Brand         *string
	Operator      *string
	Street        *string
	HouseNumber   *string
	Postcode      *string
	Place         *string
	Location      geo.Point
	// DistanceM is the distance from the position asked; nil when none was.
	DistanceM *int
	DataAsOf  *time.Time
	Family    string
	// Rule is who may park there and with what, for a car park; nil for a
	// place of any other kind.
	Rule *parking.Rule
	// NearStreet, for a place without a name, is its own street or one of
	// the nearest to it; nil when none is known.
	NearStreet *string
	// Facts are what it states of itself.
	Facts placefacts.Facts
}

// PoiQuery asks for the places of interest whose name or brand (in a town and near a point, its
// operator too) holds Name:
// in the town In, or within RadiusM of At, or anywhere; in Category when
// set; Limit of them from Offset, best match first.
type PoiQuery struct {
	Name     string
	In       string
	At       *geo.Point
	RadiusM  int
	Category string
	Limit    int
	Offset   int
}

// PoiPick is a place of interest picked by its key, as the platform's
// pick resolves it: the place and its town, the one it maps (Place) or,
// when it maps none, the nearest Gemeinde within PostcodeTownReachM of it,
// whose family TownFamily is (empty when the place names its own); Town
// nil when neither names one.
type PoiPick struct {
	Poi
	Town       *string
	TownFamily string
}
