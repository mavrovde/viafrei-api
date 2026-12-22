package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// exitWhereService is the exit service of exitService with a places family
// f1 and the description's reads l, its parts at most atOnce at once.
func exitWhereService(l *locationFake, atOnce int) (*features.Service, *cpFake) {
	f, m := &cpFake{}, &motorwaysFake{exit: roads.ExitRead{Register: exitRegister()}}
	exitService(f, m)
	f.reg = append(f.reg, access.Terms{Family: "f1", Domain: "places", UseClasses: all, Version: "v1"})
	l.fake = f.fake
	return features.New(features.Repositories{Register: f, Roads: &roadFake{road: roads.Road{Ref: "A3"}, fake: f.fake}, Charging: f, ChargingPlaces: f,
		Parking: f, Motorways: m, Locations: l, Rules: l},
		features.Settings{Language: "en", MotorwaySummaryFresh: 30 * time.Minute, ReadsAtOnce: atOnce}, func() time.Time { return now }), f
}

// TestMotorwayExitCarriesTheWhereaboutsOfItsJunction: for a key with the
// scope places the answer carries the description of the junction's point,
// its families credited after the answer's own; a description that is not
// read, or whose credits are not, leaves it out and the answer standing,
// the failure handed on.
func TestMotorwayExitCarriesTheWhereaboutsOfItsJunction(t *testing.T) {
	ctx := context.Background()
	k := key("commercial", []access.Scope{"roads", "places"}, "op", "lsr", "st", features.CorridorFamily, roads.MotorwayFamily, exitPark, "p_other", "f1")
	v := places.Location{Gemeinde: &places.Gemeinde{Name: "Köln", Family: "f1"}}
	for _, atOnce := range []int{0, 1, 3} {
		s, _ := exitWhereService(&locationFake{v: v}, atOnce)
		a, err := s.MotorwayExit(ctx, k, "A3", "58:1:110")
		fams := famNames(a.Meta.Families)
		if err != nil || a.Whereabouts == nil || a.Whereabouts.Gemeinde == nil || a.Whereabouts.Gemeinde.Name != "Köln" || a.WhereaboutsFailed != nil ||
			len(fams) == 0 || fams[len(fams)-1] != "f1" || !slices.Contains(fams, features.CorridorFamily) {
			t.Fatalf("at once %d: %+v, credited %v, %v", atOnce, a.Whereabouts, fams, err)
		}
	}
	// A key without the scope places reads none, and none failed.
	s, _ := exitWhereService(&locationFake{v: v}, 0)
	if a, err := s.MotorwayExit(ctx, exitKey(), "A3", "58:1:110"); err != nil || a.Whereabouts != nil || a.WhereaboutsFailed != nil || slices.Contains(famNames(a.Meta.Families), "f1") {
		t.Errorf("no scope places: %+v %v", a.Whereabouts, err)
	}
	// An unknown junction is asked no description.
	s, _ = exitWhereService(&locationFake{err: errStore}, 0)
	if _, err := s.MotorwayExit(ctx, k, "A3", "58:1:999"); !errors.Is(err, roads.ErrUnknownExit) {
		t.Errorf("unknown junction: %v", err)
	}
	// A description that does not answer is left out; the answer stands.
	a, err := s.MotorwayExit(ctx, k, "A3", "58:1:110")
	if err != nil || a.Whereabouts != nil || !errors.Is(a.WhereaboutsFailed, errStore) || slices.Contains(famNames(a.Meta.Families), "f1") || len(a.Meta.Families) == 0 {
		t.Errorf("unread: %+v, failed %v, %v", a.Whereabouts, a.WhereaboutsFailed, err)
	}
	// So is one whose credits are not read: the answer's own were (the
	// first provenance read), the description's were not (the second).
	s, f := exitWhereService(&locationFake{v: v}, 0)
	f.provErr, f.provErrOnCall, f.provCalls = errStore, 2, 0
	a, err = s.MotorwayExit(ctx, k, "A3", "58:1:110")
	if err != nil || a.Whereabouts != nil || !errors.Is(a.WhereaboutsFailed, errStore) || slices.Contains(famNames(a.Meta.Families), "f1") || len(a.Meta.Families) == 0 {
		t.Errorf("credits unread: %+v, failed %v, %v", a.Whereabouts, a.WhereaboutsFailed, err)
	}
}

// TestMotorwayExitDoesNotAskForTheNextParkingReport: the answer reads no
// report time of the parking along the road, so the read is told not to
// look for one.
func TestMotorwayExitDoesNotAskForTheNextParkingReport(t *testing.T) {
	f, m := &cpFake{}, &motorwaysFake{exit: roads.ExitRead{Register: exitRegister()}}
	s, _ := exitService(f, m)
	if _, err := s.MotorwayExit(context.Background(), exitKey(), "A3", "58:1:110"); err != nil {
		t.Fatal(err)
	}
	if q := f.gotParking; !q.NoNext || !q.Nearest || q.Road != "A3" || q.Limit != features.ExitParkingMax {
		t.Errorf("the parking read: %+v", q)
	}
}
