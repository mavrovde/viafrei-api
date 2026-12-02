package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

type baysFake struct {
	out     parking.Bays
	err     error
	gotQ    parking.BayQuery
	gotFams []string
	// tallies are what ChargingBays answers; chErr fails it; gotAt,
	// gotChFams and gotChNow are what it was asked, chHit how often.
	tallies   map[int]energy.Bay
	chErr     error
	gotAt     []geo.Point
	gotChFams []string
	gotChNow  time.Time
	chHit     int
}

func (b *baysFake) ChargingBays(_ context.Context, at []geo.Point, fams []string, now time.Time) (map[int]energy.Bay, error) {
	b.chHit++
	b.gotAt, b.gotChFams, b.gotChNow = at, fams, now
	return b.tallies, b.chErr
}

func (b *baysFake) Bays(_ context.Context, q parking.BayQuery, fams []string) (parking.Bays, error) {
	b.gotQ, b.gotFams = q, fams
	return b.out, b.err
}

func TestParkingBaysCreditsTheListedFamilies(t *testing.T) {
	f, b := &fake{}, &baysFake{}
	s := features.New(features.Repositories{Register: f, Bays: b}, features.Settings{Language: "en", PartDeadline: 50 * time.Millisecond}, func() time.Time { return now })
	k := key("commercial", []access.Scope{"parking"}, "p1", "p2")
	ctx := context.Background()
	// none listed: none credited
	a, err := s.ParkingBays(ctx, k, parking.BayQuery{Kind: "disabled", Limit: 5})
	if err != nil || len(a.Meta.Families) != 0 || !b.gotQ.Now.Equal(now) || len(b.gotFams) == 0 {
		t.Fatalf("empty: %+v %v %+v", a, err, b)
	}
	b.out = parking.Bays{Items: []parking.Bay{{ID: "x", Family: "p1"}, {ID: "y", Family: "p1"}}, Counts: parking.BayCounts{Total: 2, Sensors: 2}}
	if a, err = s.ParkingBays(ctx, k, parking.BayQuery{Kind: "disabled", Limit: 5}); err != nil || len(a.Items) != 2 || len(a.Meta.Families) != 1 {
		t.Fatalf("listed: %+v %v", a, err)
	}
	b.err = errStore
	if _, err = s.ParkingBays(ctx, k, parking.BayQuery{}); !errors.Is(err, errStore) {
		t.Fatalf("store: %v", err)
	}
}

func TestBayCountsAndSensor(t *testing.T) {
	two := 2
	if (parking.Bay{Spaces: &two}).Sensor() || !(parking.Bay{}).Sensor() {
		t.Error("sensor")
	}
	if (parking.BayCounts{Sensors: 5, Free: 1, Occupied: 2}).Unknown() != 2 {
		t.Error("unknown")
	}
}

// The EV bays beside the sites answered are tallied, as the platform's
// charging card counts them beside a charger, from the parking families the
// key may read, and credited when one is tallied.
func TestChargingSitesCarryTheEVBaysBesideThem(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	first, second := site("e1"), site("e1")
	first.ID, second.ID = "s1", "s2"
	first.Location, second.Location = geo.Point{Lat: 51.5, Lon: 7.4}, geo.Point{Lat: 51.6, Lon: 7.5}
	f := &fake{sites: []energy.Site{first, second}}
	b := &baysFake{tallies: map[int]energy.Bay{1: {Sensors: 3, Free: 1, Families: []string{"p1"}}}}
	s := features.New(features.Repositories{Register: f, Charging: f, Bays: b}, features.Settings{Language: "en"}, func() time.Time { return now })
	ctx := context.Background()
	a, err := s.Charging(ctx, key("commercial", allScopes, "e1", "p1"), energy.Query{})
	if err != nil || b.chHit != 1 || len(b.gotAt) != 2 || b.gotAt[1] != second.Location || !slices.Equal(b.gotChFams, []string{"p1"}) || !b.gotChNow.Equal(now) {
		t.Fatalf("asked %+v: %v", b, err)
	}
	if a.Items[0].Bay != nil || a.Items[1].Bay == nil || a.Items[1].Bay.Sensors != 3 || a.Items[1].Bay.Unknown() != 2 {
		t.Fatalf("bays %+v %+v", a.Items[0].Bay, a.Items[1].Bay)
	}
	if !slices.Equal(names(a.Families), []string{"e1", "p1"}) {
		t.Fatalf("credits %v", names(a.Families))
	}
	// none tallied: none credited
	b.tallies = nil
	if a, err = s.Charging(ctx, key("commercial", allScopes, "e1", "p1"), energy.Query{}); err != nil || !slices.Equal(names(a.Families), []string{"e1"}) {
		t.Fatalf("no bay: %v %v", names(a.Families), err)
	}
	// a key of no parking family, or no site: no bay read
	b.chHit = 0
	if _, err = s.Charging(ctx, key("commercial", allScopes, "e1"), energy.Query{}); err != nil || b.chHit != 0 {
		t.Fatalf("no parking family: %d reads, %v", b.chHit, err)
	}
	f.sites = nil
	if _, err = s.Charging(ctx, key("commercial", allScopes, "e1", "p1"), energy.Query{}); err != nil || b.chHit != 0 {
		t.Fatalf("no site: %d reads, %v", b.chHit, err)
	}
	f.sites = []energy.Site{first}
	// a tally of a family the key may not read breaks the gate
	b.tallies = map[int]energy.Bay{0: {Sensors: 1, Families: []string{"p9"}}}
	if _, err = s.Charging(ctx, key("commercial", allScopes, "e1", "p1"), energy.Query{}); !errors.Is(err, features.ErrGateViolation) {
		t.Fatalf("gate: %v", err)
	}
	b.tallies = map[int]energy.Bay{0: {Sensors: 1, Families: []string{"p1"}}}
	f.provErr, f.provErrOnCall, f.provCalls = errStore, 2, 0
	if _, err = s.Charging(ctx, key("commercial", allScopes, "e1", "p1"), energy.Query{}); !errors.Is(err, errStore) {
		t.Fatalf("the bays' credits: %v", err)
	}
	f.provErr, b.chErr = nil, errStore
	if _, err = s.Charging(ctx, key("commercial", allScopes, "e1", "p1"), energy.Query{}); !errors.Is(err, errStore) {
		t.Fatalf("store: %v", err)
	}
}
