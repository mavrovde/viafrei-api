package roads

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

func TestSegmentsJoinTheConsecutivePointsOfEachChain(t *testing.T) {
	pt := func(code, next int, lon float64) LCLPoint { return LCLPoint{Code: code, Next: next, Lat: 50, Lon: lon} }
	// a chain of three, a lone point, and a chain of two after a gap; a
	// repeated code is read once
	s := SegmentsOf([]LCLPoint{pt(1, 2, 9.0), pt(2, 3, 9.1), pt(3, 0, 9.2), pt(3, 0, 7.0), pt(5, 0, 9.4), pt(7, 8, 9.6), pt(8, 0, 9.7)})
	if !slices.Equal(s.Lon1, []float64{9.0, 9.1, 9.4, 9.6}) || !slices.Equal(s.Lon2, []float64{9.1, 9.2, 9.4, 9.7}) ||
		!slices.Equal(s.Lat1, []float64{50, 50, 50, 50}) || !slices.Equal(s.Lat2, []float64{50, 50, 50, 50}) {
		t.Errorf("segments %+v", s)
	}
	if s := SegmentsOf(nil); len(s.Lon1) != 0 {
		t.Errorf("none %+v", s)
	}
}

func TestPlaceCamerasPlacesEachAtItsNearestJunctionInReach(t *testing.T) {
	exits := []Junction{{ID: "j1", Lat: 50.0, Lon: 8.0}, {ID: "j2", Lat: 50.1, Lon: 8.0}}
	out := PlaceCameras([]SpeedCamera{{ID: "a", Location: &geo.Point{Lat: 50.09, Lon: 8.0}}, {ID: "b"}, {ID: "c", Location: &geo.Point{Lat: 51, Lon: 8.0}}}, exits)
	if len(out) != 3 || out[0].ID != "a" || out[0].Junction == nil || out[0].Junction.ID != "j2" || out[1].Junction != nil || out[2].Junction != nil {
		t.Errorf("placed %+v", out)
	}
}
