package energy_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

// An ended source's site states no report and no slug, carries the day its
// source last published, and yields 100 m in the order; the rest keep
// theirs, by distance.
func TestEndedSourcesYieldAndStateNoReport(t *testing.T) {
	at := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	slug := "s"
	pts := func() []energy.ChargePoint {
		return []energy.ChargePoint{{ID: "p", Availability: &energy.Availability{Family: "st", State: energy.StateAvailable}}}
	}
	sites := []energy.Site{
		{ID: "a", Family: "old", DistanceM: 10, Points: pts(), Slug: &slug},
		{ID: "b", Family: "op", DistanceM: 109, Points: pts(), Slug: &slug},
		{ID: "c", Family: "op", DistanceM: 110, Points: pts()},
		{ID: "d", Family: "other", DistanceM: 111},
		{ID: "e", Family: "older", DistanceM: 5},
	}
	energy.EndSources(sites, map[string]bool{"old": true, "older": true}, map[string]time.Time{"old": at})
	var order []string
	for _, s := range sites {
		order = append(order, s.ID)
	}
	// a ranks 110, before c (110 too, read after it: a stable order, as the
	// platform's sort) and d (111); e ranks 105
	if want := []string{"e", "b", "a", "c", "d"}; !slices.Equal(order, want) {
		t.Fatalf("order %v, want %v", order, want)
	}
	a, e, b := sites[2], sites[0], sites[1]
	if a.Ended == nil || a.Ended.LastBodyAt == nil || !a.Ended.LastBodyAt.Equal(at) || a.Slug != nil || a.Points[0].Availability != nil {
		t.Errorf("ended %+v", a)
	}
	if e.Ended == nil || e.Ended.LastBodyAt != nil {
		t.Errorf("undated %+v", e)
	}
	if b.Ended != nil || b.Slug == nil || b.Points[0].Availability == nil {
		t.Errorf("current %+v", b)
	}
}

// A bay without a current reading is unknown.
func TestABaysUnknownAreThoseWithoutACurrentReading(t *testing.T) {
	if u := (energy.Bay{Sensors: 5, Free: 1, Occupied: 2}).Unknown(); u != 2 {
		t.Fatalf("unknown %d", u)
	}
}
