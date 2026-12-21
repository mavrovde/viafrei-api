package store

import (
	"testing"
	"time"
)

// TestASnapshotRowIsTheAreasAnswer (#507): an area with no current row
// answers no punctuality; its previous window is kept only when it observed
// a trip, as before the snapshot.
func TestASnapshotRowIsTheAreasAnswer(t *testing.T) {
	if p := (punctualityRow{}).punctuality(); p != nil {
		t.Fatalf("no current row answered %+v", p)
	}
	s := func(v string) *string { return &v }
	n := func(v int) *int { return &v }
	at := time.Date(2026, 12, 21, 7, 0, 0, 0, time.UTC)
	r := punctualityRow{level: s("kreis"), code: s("05362"), name: s("Rhein-Erft-Kreis"), family: s("tripupdates"),
		observed: n(10), late: n(3), skipping: n(1), untimed: n(2), median: n(240), stops: n(17), newest: &at,
		prevObserved: n(0), prevLate: n(0)}
	p := r.punctuality()
	if p == nil || p.AreaLevel != "kreis" || p.AreaCode != "05362" || *p.AreaName != "Rhein-Erft-Kreis" || p.Family != "tripupdates" ||
		p.TripsObserved != 10 || p.TripsLate != 3 || p.TripsSkipping != 1 || p.TripsUntimed != 2 || *p.MedianWorstDelay != 240 ||
		p.StopsSeen != 17 || !p.ObservedAt.Equal(at) || p.Previous != nil {
		t.Fatalf("current only: %+v", p)
	}
	r.prevObserved, r.prevLate = n(8), n(5)
	if p := r.punctuality(); p.Previous == nil || p.Previous.TripsObserved != 8 || p.Previous.TripsLate != 5 {
		t.Fatalf("with the previous window: %+v", p.Previous)
	}
	r.prevObserved, r.prevLate = nil, nil
	if p := r.punctuality(); p.Previous != nil {
		t.Fatalf("no previous row: %+v", p.Previous)
	}
}
