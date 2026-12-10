package catalogue

import (
	"errors"
	"slices"
	"testing"
	"time"
)

// A road page is a B, L or S road key, upper-cased; a Land's road is asked
// with a known Land, a federal road without one.
func TestRoadPageOf(t *testing.T) {
	for _, c := range []struct {
		road, land string
		want       RoadPage
		err        error
	}{
		{"b51", "", RoadPage{Key: "B51"}, nil},
		{"B96n", "", RoadPage{Key: "B96N"}, nil},
		{"l249", "05", RoadPage{Key: "L249", Land: "05"}, nil},
		{"S84", "14", RoadPage{Key: "S84", Land: "14"}, nil},
		{"A1", "", RoadPage{}, ErrUnknownRoadPage},
		{"K12", "05", RoadPage{}, ErrUnknownRoadPage},
		{"B51", "05", RoadPage{}, ErrRoadLand},
		{"L249", "", RoadPage{}, ErrRoadLand},
		{"L249", "17", RoadPage{}, ErrRoadLand},
	} {
		got, err := RoadPageOf(c.road, c.land)
		if got != c.want || !errors.Is(err, c.err) {
			t.Errorf("%s %s: %+v %v", c.road, c.land, got, err)
		}
	}
}

// A federal road reads every road page family permitted, a Land's road its
// Land's alone; any other family is not read.
func TestRoadPageFeeds(t *testing.T) {
	permitted := []string{"traffic_sh", "roadworks_ald_ni", "autobahn", "roadworks_nlstbv", "traffic_sh"}
	if got := (RoadPage{Key: "B1"}).Families(permitted); !slices.Equal(got, []string{"roadworks_ald_ni", "roadworks_nlstbv", "traffic_sh"}) {
		t.Errorf("federal %v", got)
	}
	if got := (RoadPage{Key: "L1", Land: "03"}).Families(permitted); !slices.Equal(got, []string{"roadworks_ald_ni", "roadworks_nlstbv"}) {
		t.Errorf("Land %v", got)
	}
	if got := (RoadPage{Key: "L1", Land: "10"}).Families(permitted); len(got) != 0 {
		t.Errorf("none %v", got)
	}
}

// The road page's groups: now in force with a fresh source, ended within
// seven days of 24 hours, soon while a fresh source still publishes it, else
// not shown.
func TestRoadSituationGroup(t *testing.T) {
	at := time.Date(2026, 3, 29, 12, 0, 0, 0, time.UTC)
	edge, past := at.Add(-7*24*time.Hour), at.Add(-7*24*time.Hour-time.Second)
	closed := at.Add(-time.Hour)
	for _, c := range []struct {
		r    RoadSituationRow
		want string
	}{
		{RoadSituationRow{InForce: true, Fresh: true}, RoadGroupNow},
		{RoadSituationRow{InForce: true, Fresh: false}, ""},
		{RoadSituationRow{EndedAt: &edge}, RoadGroupEnded},
		{RoadSituationRow{EndedAt: &past, Fresh: true}, ""},
		{RoadSituationRow{Fresh: true}, RoadGroupSoon},
		{RoadSituationRow{Fresh: true, ClosedAt: &closed}, ""},
	} {
		if got := c.r.Group(at); got != c.want {
			t.Errorf("%+v: %q", c.r, got)
		}
	}
}
