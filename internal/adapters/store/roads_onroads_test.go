package store

import (
	"strings"
	"testing"
)

// TestEachBranchKeepsOnlyTheRoadsAsked: the motorway sweeps and the traffic
// messages each keep only the roads asked before a situation is built, so
// a count over a Land's roads anywhere reads no other road (mcp #289 A8).
func TestEachBranchKeepsOnlyTheRoadsAsked(t *testing.T) {
	got := trafficEventsOnRoads("$99", "$2::timestamptz")
	for _, want := range []string{
		"upper(replace(s.road, ' ', '')) = any($99)) x",
		"upper(replace(r.road_number, ' ', '')) = any($99))",
		"where e.deleted_at is null and e.feed_key <> 'autobahn' and upper(replace(e.road_number, ' ', '')) = any($99))",
	} {
		if strings.Count(got, want) != 1 {
			t.Errorf("no filter %q", want)
		}
	}
	if !strings.Contains(situationsInStateList.SQL, "= any("+listedRoads+")") {
		t.Error("the Land's list does not count its listed roads anywhere")
	}
}

// TestAutobahnLocationIsTheStoredPoint: an Autobahn situation's location is
// its stored point (a situation is stored as a geography(Point,4326)), not a
// point on the surface computed for every situation of the newest sweeps
// that a read by radius tests: the same value, without the computation.
func TestAutobahnLocationIsTheStoredPoint(t *testing.T) {
	for _, s := range []stmt{messagesNear, situationsNear} {
		if !strings.Contains(s.SQL, "a.geom::geometry(Point,4326) location,") {
			t.Errorf("%s: the Autobahn location is not the stored point", s.Name)
		}
		if strings.Contains(s.SQL, "st_pointonsurface(a.geom::geometry)::geometry(Point,4326) location") {
			t.Errorf("%s: the Autobahn location is computed for each situation", s.Name)
		}
	}
}

// TestAnAreaReadBuildsOnlyTheMotorwayRowsNearIt: the two reads near a point,
// the list and the lamp's messages, narrow the motorway rows of the newest
// sweeps to the radius's box before a situation is built of them; without
// it every row of the country is built and measured for each position asked.
func TestAnAreaReadBuildsOnlyTheMotorwayRowsNearIt(t *testing.T) {
	for _, s := range []stmt{messagesNear, situationsNear} {
		if strings.Count(s.SQL, "where e.geom && _st_expand(") != 1 {
			t.Errorf("%s builds every motorway row of the country", s.Name)
		}
	}
}
