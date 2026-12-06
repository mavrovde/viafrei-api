package places_test

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// A position is German as the platform judges it: in the boundary with a
// Gemeinde within 50 km, or with no boundary loaded a Gemeinde within 15 km.
func TestAPositionIsGermanAsThePlatformJudgesIt(t *testing.T) {
	m := func(v float64) *float64 { return &v }
	for _, c := range []struct {
		f    places.PositionFacts
		want bool
	}{
		{places.PositionFacts{Loaded: true, Inside: true, NearestM: m(50_000)}, true},
		{places.PositionFacts{Loaded: true, Inside: true, NearestM: m(50_001)}, false},
		{places.PositionFacts{Loaded: true, Inside: true}, false},
		{places.PositionFacts{Loaded: true, NearestM: m(10)}, false},
		{places.PositionFacts{NearestM: m(15_000)}, true},
		{places.PositionFacts{NearestM: m(15_001)}, false},
		{places.PositionFacts{}, false},
	} {
		if got := c.f.InGermany(); got != c.want {
			t.Errorf("%+v: %v", c.f, got)
		}
	}
}
