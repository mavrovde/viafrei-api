package store

import (
	"strings"
	"testing"
)

// TestAPlacesPointIsItsStoredPoint: every branch of the nearest place reads
// a place's point as its stored point (gazetteer_places.geom is a
// geography(Point,4326)), never a point on the surface computed for each of
// the kind's places it tests.
func TestAPlacesPointIsItsStoredPoint(t *testing.T) {
	if n := strings.Count(nearestPlace.SQL, "cross join lateral (select g.geom::geometry(Point,4326) p) l"); n != 3 {
		t.Errorf("%d of the 3 branches read the stored point", n)
	}
	if strings.Contains(nearestPlace.SQL, "cross join lateral (select st_pointonsurface(") {
		t.Error("a branch computes a place's point on the surface for each place")
	}
}
