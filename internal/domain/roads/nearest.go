package roads

import "github.com/mavrovde/viafrei-api/internal/domain/geo"

// The motorways nearest a position, as the platform's place page lists
// them on its motorway card: each by its nearest junction of the location
// code list (an Anschlussstelle, Kreuz or Dreieck), nearest first, one a
// motorway, with no radius, so the nearest motorway is named even where
// none is close. NearestJunctionsRead junctions are read nearest first
// before they are folded to one a motorway, NearestMotorwaysMax motorways
// at most.
const (
	NearestJunctionsRead = 400
	NearestMotorwaysMax  = 6
)

// NearestMotorway is a motorway near a position by its nearest junction:
// the junction's location code, number and name, its point and distance.
type NearestMotorway struct {
	Road      string
	Code      int
	Number    *string
	Name      *string
	At        geo.Point
	DistanceM int
}
