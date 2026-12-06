package places

import "errors"

// ErrOutsideGermany means a position is no German place: the platform shows
// nothing around it.
var ErrOutsideGermany = errors.New("places: the position is no German place")

// How far the nearest Gemeinde may lie from a position the platform takes
// as inside Germany (place-outside.ts): within InsideNameM when the
// national boundary holds the position, within LegacyInGermanyM when no
// boundary is loaded.
const (
	InsideNameM      = 50_000
	LegacyInGermanyM = 15_000
)

// PositionFacts are what a position is judged by, as the platform reads them
// (positionFacts): whether the national boundary is loaded and holds the
// position, and the distance of the nearest Gemeinde within InsideNameM,
// nil when none is.
type PositionFacts struct {
	Loaded, Inside bool
	NearestM       *float64
}

// InGermany is the platform's judgement of a position (judgePosition's
// inside): held by the boundary with a Gemeinde within InsideNameM, or, with
// no boundary loaded, a Gemeinde within LegacyInGermanyM.
func (f PositionFacts) InGermany() bool {
	switch {
	case f.NearestM == nil:
		return false
	case !f.Loaded:
		return *f.NearestM <= LegacyInGermanyM
	default:
		return f.Inside && *f.NearestM <= InsideNameM
	}
}
