package transit_test

import (
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func TestACoachLineIsItsNumberWithoutTheBrand(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-003")
	s := func(v string) *string { return &v }
	for _, c := range []struct {
		route, trip *string
		want        string
	}{
		{s("FlixBus N1335"), nil, "N1335"}, {s("FlixTrain FLX10"), s("x 1"), "FLX10"}, {s("075"), nil, "075"},
		{nil, s("Trip 7"), "7"}, {s(" "), s("Trip 7"), "7"}, {s("Night Line"), nil, "Night Line"}, {nil, nil, ""},
	} {
		if got := (transit.CoachDeparture{RouteName: c.route, TripName: c.trip}).Line(); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
}

func TestACoachVehicleFollowsTheRouteType(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-003")
	for typ, want := range map[int]string{3: "coach", 200: "coach", 2: "train", 100: "train", 199: "train", 99: "coach"} {
		if got := (transit.CoachDeparture{RouteType: &typ}).Vehicle(); got != want {
			t.Errorf("%d: %s, want %s", typ, got, want)
		}
	}
	if (transit.CoachDeparture{}).Vehicle() != "coach" {
		t.Error("no type")
	}
}

func TestACoachPredictionIsItsInstantElseItsDelay(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-003")
	planned := time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)
	at, delay := planned.Add(-3*time.Minute), 630
	d := transit.CoachDeparture{Planned: planned}
	if d.Expected() != nil || d.DelayMin() != nil || !d.Leaves().Equal(planned) {
		t.Error("without a prediction")
	}
	d.DelayS = &delay
	if !d.Expected().Equal(planned.Add(630*time.Second)) || *d.DelayMin() != 11 || !d.Leaves().Equal(planned.Add(630*time.Second)) {
		t.Errorf("by delay: %v %v", d.Expected(), *d.DelayMin())
	}
	d.ExpectedAt = &at
	if !d.Expected().Equal(at) || *d.DelayMin() != -3 {
		t.Errorf("by instant: %v", d.Expected())
	}
	d.Cancelled = true
	if d.Expected() != nil || d.DelayMin() != nil || !d.Leaves().Equal(planned) {
		t.Error("cancelled")
	}
}
