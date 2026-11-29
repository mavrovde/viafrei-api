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
		"where e.deleted_at is null and upper(replace(e.road_number, ' ', '')) = any($99))",
	} {
		if strings.Count(got, want) != 1 {
			t.Errorf("no filter %q", want)
		}
	}
	if !strings.Contains(situationsInStateList.SQL, "= any("+listedRoads+")") {
		t.Error("the Land's list does not count its listed roads anywhere")
	}
}
