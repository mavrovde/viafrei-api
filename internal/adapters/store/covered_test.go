package store

import (
	"context"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// Outside the covered cells nothing is asked, near their edge storage is,
// and without a trusted read of them storage is asked everywhere.
func TestStorageIsAskedOnlyWhereSomethingMayLie(t *testing.T) {
	req.Covers(t, "FR-ROAD-002")
	at := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	s := (&Store{nowFn: func() time.Time { return at }}).WithCoveredSnapshot(time.Minute, time.Hour)
	if ttl, staleFor := s.CoveredSnapshot(); ttl != time.Minute || staleFor != time.Hour {
		t.Fatalf("%s %s", ttl, staleFor)
	}
	far := geo.Point{Lat: 50, Lon: 7}
	if !s.mayHold(coveredStreets, far, 100) {
		t.Error("before the first read storage is asked")
	}
	// the cell from 53.50 to 53.55 north, 10.00 to 10.05 east
	s.covers.items, s.covers.at = []coveredCell{{coveredStreets, 1070, 200}}, at.Add(-59*time.Minute)
	for _, c := range []struct {
		what   string
		at     geo.Point
		radius float64
		want   bool
	}{
		{coveredStreets, geo.Point{Lat: 53.52, Lon: 10.02}, 100, true},
		{coveredSites, geo.Point{Lat: 53.52, Lon: 10.02}, 100, false},
		{coveredStreets, far, 3000, false},
		// 2.2 km north and south, 1.3 km east and west of the cell
		{coveredStreets, geo.Point{Lat: 53.57, Lon: 10.02}, 2300, true},
		{coveredStreets, geo.Point{Lat: 53.48, Lon: 10.02}, 2300, true},
		{coveredStreets, geo.Point{Lat: 53.52, Lon: 10.07}, 1400, true},
		{coveredStreets, geo.Point{Lat: 53.52, Lon: 9.98}, 1400, true},
		{coveredStreets, geo.Point{Lat: 53.62, Lon: 10.02}, 2000, false},
		{coveredStreets, geo.Point{Lat: 53.43, Lon: 10.02}, 2000, false},
		{coveredStreets, geo.Point{Lat: 53.52, Lon: 10.12}, 2000, false},
		{coveredStreets, geo.Point{Lat: 53.52, Lon: 9.93}, 2000, false},
	} {
		if got := s.mayHold(c.what, c.at, c.radius); got != c.want {
			t.Errorf("%s within %.0f m of %v: %t", c.what, c.radius, c.at, got)
		}
	}
	// no pool: a read would end the test
	q := roads.CityTrafficQuery{At: far, RadiusM: 2000, Set: roads.CityTrafficSettings{CountRadiusM: 1000}}
	if got, err := s.CityStates(context.Background(), q, nil); err != nil || got != nil {
		t.Errorf("states %v %v", got, err)
	}
	if got, err := s.CityCounts(context.Background(), q, nil, nil); err != nil || got.Sites != nil || got.Sections != 0 {
		t.Errorf("counts %v %v", got, err)
	}
	if got, err := s.CoachDepartures(context.Background(), transit.CoachQuery{At: far, RadiusM: 5000}, nil); err != nil || got.Departures != nil || got.Predicting != nil {
		t.Errorf("coaches %v %v", got, err)
	}
	at = at.Add(time.Minute)
	if !s.mayHold(coveredStreets, far, 100) {
		t.Error("a read past its stale bound is still trusted")
	}
}

func TestKeepCoveredWithoutASnapshotReturns(t *testing.T) {
	req.Covers(t, "FR-ROAD-002")
	done := make(chan struct{})
	go func() { (&Store{nowFn: time.Now}).KeepCovered(context.Background()); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("it did not return")
	}
}
