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
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// mfFake is the site's fuel reads with the fuel along a motorway.
type mfFake = fbFake

// motorwayFuel is the fuel along a motorway: the read's rows and what
// places them, and what it was asked.
type motorwayFuel struct {
	along     roads.FuelAlong
	mfRows    []energy.MotorwayFuelRow
	mfErr     error
	mfRoad    string
	mfStretch *roads.StretchQuery
	mfFams    []string
	mfAt      time.Time
	mfHeld    time.Duration
}

func (f *fbFake) MotorwayFuel(_ context.Context, road string, q *roads.StretchQuery, families []string, at time.Time, held time.Duration) (roads.FuelAlong, []energy.MotorwayFuelRow, error) {
	f.mfRoad, f.mfStretch, f.mfFams, f.mfAt, f.mfHeld = road, q, families, at, held
	return f.along, f.mfRows, f.mfErr
}

func mfService(f *mfFake) (*features.Service, *roadFake) {
	f.fake = &fake{}
	f.reg = slices.Clone(fuRegister)
	r := &roadFake{road: roads.Road{Ref: "A3"}, fake: f.fake}
	return features.New(features.Repositories{Register: f, Roads: r, FuelBoards: f}, features.Settings{Language: "de", MotorwayFuelMax: 10}, func() time.Time { return now }), r
}

// mfRow is a station of family fam read at the anchor ord, priced when
// price is above zero.
func mfRow(id, fam string, ord int, price float64, seen time.Time) energy.MotorwayFuelRow {
	r := energy.MotorwayFuelRow{FuelStationPage: energy.FuelStationPage{FuelStation: energy.FuelStation{ID: id, Family: fam}}, Ord: ord}
	if price > 0 {
		r.Prices = []energy.FuelPrice{{Product: "e5", Price: price, ObservedAt: seen}}
	}
	return r
}

// The fuel along a motorway is read for the site's key at the service's
// now over the held window, the stations chosen as the platform's card
// chooses them, credited by the families of the stations listed.
func TestMotorwayFuelIsReadForTheSite(t *testing.T) {
	f := &mfFake{}
	s, r := mfService(f)
	f.along = roads.FuelAlong{ServiceNames: map[int]string{7: "Rasthof"}}
	f.mfRows = []energy.MotorwayFuelRow{mfRow("b", "f2", 4, 0, now), mfRow("a", "f1", 2, 1.799, now.Add(-time.Minute))}
	q := &roads.StretchQuery{From: "58:1:1"}
	a, err := s.MotorwayFuel(context.Background(), siteKey(), "A3", q, 30*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if r.gotRoad.Road != "A3" || f.mfRoad != "A3" || f.mfStretch != q || !f.mfAt.Equal(now) || f.mfHeld != 72*time.Hour || !slices.Equal(f.mfFams, []string{"f1", "f2"}) {
		t.Errorf("read %q %v %v %v %v", f.mfRoad, f.mfStretch, f.mfAt, f.mfHeld, f.mfFams)
	}
	if a.Road != "A3" || a.Window != 30*time.Minute || len(a.Stations) != 2 || a.Stations[0].ID != "a" || !a.Stations[0].Current || a.Stations[1].ID != "b" ||
		a.Along.ServiceNames[7] != "Rasthof" || !a.Meta.At.Equal(now) || a.Meta.Partial {
		t.Fatalf("answer %+v", a)
	}
	if len(a.Meta.Families) != 2 || a.Meta.Families[0].Source.Family != "f1" || a.Meta.Families[1].Source.Family != "f2" {
		t.Errorf("credits %+v", a.Meta.Families)
	}
	// A cache window past three days is the held window.
	if _, err := s.MotorwayFuel(context.Background(), siteKey(), "A3", nil, 100*time.Hour); err != nil || f.mfHeld != 100*time.Hour || f.mfStretch != nil {
		t.Errorf("%v held %v", err, f.mfHeld)
	}
	// No station credits no family.
	f.mfRows = nil
	if a, err := s.MotorwayFuel(context.Background(), siteKey(), "A3", nil, time.Minute); err != nil || len(a.Stations) != 0 || len(a.Meta.Families) != 0 {
		t.Errorf("%v %+v", err, a)
	}
}

// A key without the scope site, a road the register lacks and a failed
// read are refused; the road is judged first.
func TestMotorwayFuelRefusals(t *testing.T) {
	f := &mfFake{}
	s, r := mfService(f)
	ctx := context.Background()
	if _, err := s.MotorwayFuel(ctx, key("consumer", []access.Scope{"energy"}, "f1", "f2"), "A3", nil, time.Minute); !errors.Is(err, access.ErrNonePermitted) || f.mfRoad != "" {
		t.Errorf("no site scope: %v", err)
	}
	f.mfErr = roads.ErrUnknownExit
	if _, err := s.MotorwayFuel(ctx, siteKey(), "A3", nil, time.Minute); !errors.Is(err, roads.ErrUnknownExit) {
		t.Errorf("read: %v", err)
	}
	r.roadErr = roads.ErrUnknownRoad
	if _, err := s.MotorwayFuel(ctx, key("consumer", []access.Scope{"energy"}), "A9", nil, time.Minute); !errors.Is(err, roads.ErrUnknownRoad) {
		t.Errorf("road: %v", err)
	}
	r.roadErr = nil
	boom := errors.New("boom")
	f.regErr = boom
	if _, err := s.MotorwayFuel(ctx, siteKey(), "A3", nil, time.Minute); !errors.Is(err, boom) {
		t.Errorf("register: %v", err)
	}
	f.regErr, f.feedErr = nil, boom
	if _, err := s.MotorwayFuel(ctx, siteKey(), "A3", nil, time.Minute); !errors.Is(err, boom) {
		t.Errorf("feeding: %v", err)
	}
	f.feedErr, f.mfErr = nil, nil
	if _, err := s.MotorwayFuel(ctx, key("consumer", []access.Scope{access.ScopeSite}), "A3", nil, time.Minute); !errors.Is(err, access.ErrNonePermitted) {
		t.Errorf("none permitted: %v", err)
	}
	f.mfRows, f.provErr = []energy.MotorwayFuelRow{mfRow("a", "f1", 1, 0, now)}, boom
	if _, err := s.MotorwayFuel(ctx, siteKey(), "A3", nil, time.Minute); !errors.Is(err, boom) {
		t.Errorf("credits: %v", err)
	}
}
