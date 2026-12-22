package features_test

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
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
	// So is one whose credits are not read: the parking families' register
	// rows and the answer's own credits were (the first two provenance
	// reads), the description's were not (the third).
	s, f := exitWhereService(&locationFake{v: v}, 0)
	f.provErr, f.provErrOnCall, f.provCalls = errStore, 3, 0
	a, err = s.MotorwayExit(ctx, k, "A3", "58:1:110")
	if err != nil || a.Whereabouts != nil || !errors.Is(a.WhereaboutsFailed, errStore) || slices.Contains(famNames(a.Meta.Families), "f1") || len(a.Meta.Families) == 0 {
		t.Errorf("credits unread: %+v, failed %v, %v", a.Whereabouts, a.WhereaboutsFailed, err)
	}
}

// TestMotorwayExitReadsTheParkingSitesAlone: the answer reads neither a
// parking site's occupancy nor a report time, only sites of the families
// the map may draw, and none beyond the reach of a next stop from the
// junction, so the read is told to look for no more.
func TestMotorwayExitReadsTheParkingSitesAlone(t *testing.T) {
	f, m := &cpFake{}, &motorwaysFake{exit: roads.ExitRead{Register: exitRegister()}}
	s, _ := exitService(f, m)
	if _, err := s.MotorwayExit(context.Background(), exitKey(), "A3", "58:1:110"); err != nil {
		t.Fatal(err)
	}
	j := exitRegister().Junctions[1]
	if q := f.gotParking; !q.SitesOnly || !q.Nearest || q.Road != "A3" || q.Limit != features.ExitParkingMax ||
		q.At != (geo.Point{Lat: j.Lat, Lon: j.Lon}) || q.RadiusM != features.ExitParkingReachM || q.Kind != "truck" {
		t.Errorf("the parking read: %+v", q)
	}
	if !slices.Equal(f.gotListed, []string{exitPark}) || !slices.Equal(f.gotOccupancy, []string{exitPark}) {
		t.Errorf("the families read: %v, %v", f.gotListed, f.gotOccupancy)
	}
	// A key that may read no drawable family reads no parking.
	f.gotTables = nil
	if _, err := s.MotorwayExit(context.Background(), exitKey(exitPark), "A3", "58:1:110"); err != nil || len(f.gotTables) != 0 {
		t.Errorf("no drawable family: %d parking reads, %v", len(f.gotTables), err)
	}
}

// TestMotorwayExitParkingFamiliesAreTheRegisters: which families' lorry
// parks may be an exit's next stop is read from the register (a licence a
// map may draw, with an attribution), not from a list of names: a family
// no list ever named is read once its register row permits it, one whose
// licence a map may not draw is not, and a site that is no lorry park is
// no stop. The licence gate is the key's, unchanged: a family the key may
// not read is not read.
func TestMotorwayExitParkingFamiliesAreTheRegisters(t *testing.T) {
	ctx := context.Background()
	f, m := &cpFake{}, &motorwaysFake{exit: roads.ExitRead{Register: exitRegister()}}
	s, _ := exitService(f, m)
	f.reg = append(f.reg, access.Terms{Family: "lorry_park_new", Domain: "parking", UseClasses: all, Version: "v1"},
		access.Terms{Family: "lorry_park_share_alike", Domain: "parking", UseClasses: all, Version: "v1"},
		access.Terms{Family: "lorry_park_pending", Domain: "parking", UseClasses: all, Version: "v1"},
		access.Terms{Family: "lorry_park_terms", Domain: "parking", UseClasses: all, AcceptanceRequired: true, Version: "terms-1"})
	f.texts["lorry_park_terms"], f.licences["lorry_park_terms"] = "© terms", "CC BY 4.0"
	f.texts["lorry_park_new"], f.licences["lorry_park_new"] = "© new", "CC BY 4.0"
	f.texts["lorry_park_share_alike"], f.licences["lorry_park_share_alike"] = "© sa", "ODbL"
	f.texts["lorry_park_pending"], f.licences["lorry_park_pending"] = "© later", "CC BY 4.0"
	f.parks = []parking.Site{
		{ID: "garage", Family: "lorry_park_new", StoredKind: "car_park", Location: geo.Point{Lat: 50.101, Lon: 9}},
		{ID: "new", Family: "lorry_park_new", StoredKind: "truck", Location: geo.Point{Lat: 50.105, Lon: 9}},
		// Nearer than any, and of families kept back: were one read and
		// answered, it would be the next stop.
		{ID: "share-alike", Family: "lorry_park_share_alike", StoredKind: "truck", Location: geo.Point{Lat: 50.102, Lon: 9}},
		{ID: "pending", Family: "lorry_park_pending", StoredKind: "truck", Location: geo.Point{Lat: 50.103, Lon: 9}},
		{ID: "terms", Family: "lorry_park_terms", StoredKind: "truck", Location: geo.Point{Lat: 50.104, Lon: 9}},
		{ID: "pk", Family: exitPark, StoredKind: "truck", Location: geo.Point{Lat: 50.109, Lon: 9}},
	}
	k := key("commercial", []access.Scope{"roads"}, "op", "lsr", "st", features.CorridorFamily, roads.MotorwayFamily, exitPark, "p_other",
		"lorry_park_new", "lorry_park_share_alike", "lorry_park_pending", "lorry_park_terms")
	a, err := s.MotorwayExit(ctx, k, "A3", "58:1:110")
	if err != nil || a.Ways.Pos.Next == nil || a.Ways.Pos.Next.ID != "new" || !slices.Contains(famNames(a.Meta.Families), "lorry_park_new") {
		t.Fatalf("the next stop: %+v, %v", a.Ways.Pos.Next, err)
	}
	if want := []string{"lorry_park_new", exitPark}; !slices.Equal(f.gotListed, want) {
		t.Errorf("the families read %v, want %v", f.gotListed, want)
	}
	// Each family kept back, and by what: the map's licence rule keeps the
	// share-alike one and the one not yet open, the key's gate the one
	// whose terms the request has not accepted (its licence a map may
	// draw); p_other has no attribution. None is read, credited or shown.
	for _, kept := range []string{"lorry_park_share_alike", "lorry_park_pending", "lorry_park_terms", "p_other"} {
		if slices.Contains(f.gotListed, kept) || slices.Contains(f.gotOccupancy, kept) || slices.Contains(famNames(a.Meta.Families), kept) {
			t.Errorf("%s: read %v, credited %v", kept, f.gotListed, famNames(a.Meta.Families))
		}
	}
	// The gate is the key's own: one of ViaFrei's keys, which alone reads a
	// family whose terms need accepting, reads it no more here, where the
	// request accepts none.
	own := ownKey("commercial", []access.Scope{"roads"}, "op", "lsr", "st", features.CorridorFamily, roads.MotorwayFamily, exitPark, "lorry_park_terms")
	if a, err := s.MotorwayExit(ctx, own, "A3", "58:1:110"); err != nil || slices.Contains(f.gotListed, "lorry_park_terms") || a.Ways.Pos.Next == nil || a.Ways.Pos.Next.ID != "pk" {
		t.Errorf("unaccepted terms: read %v, next %+v, %v", f.gotListed, a.Ways.Pos.Next, err)
	}
	// The key that may not read the new family reads the others' alone.
	if _, err := s.MotorwayExit(ctx, exitKey(), "A3", "58:1:110"); err != nil || !slices.Equal(f.gotListed, []string{exitPark}) {
		t.Errorf("without the family: %v, %v", f.gotListed, err)
	}
}

// TestExitParkingReachCoversASiteAtTheCorridorsEdge: the radius the exit's
// parking read is bounded by holds every site that can be a next stop. A
// stop is at most roads.ExitNextM from the junction on a sphere; the read
// measures on the spheroid (at most 0.6 percent more) and reads the road's
// points parking.CorridorM beyond the sites, so the margin over
// roads.ExitNextM covers both, whichever constant is changed.
func TestExitParkingReachCoversASiteAtTheCorridorsEdge(t *testing.T) {
	margin := float64(features.ExitParkingReachM - roads.ExitNextM)
	if spheroid := 0.006 * roads.ExitNextM; margin < spheroid || margin < parking.CorridorM || margin < roads.ExitAroundM {
		t.Errorf("the margin %v m: the spheroid needs %v, the corridor %d, the block %d", margin, spheroid, parking.CorridorM, roads.ExitAroundM)
	}
}

// TestMotorwayExitUnknownJunctionReadsNoStops: the road's read decides
// first, so a junction the register does not hold pays for neither the
// chargers nor the parking along the road.
func TestMotorwayExitUnknownJunctionReadsNoStops(t *testing.T) {
	f, m := &cpFake{}, &motorwaysFake{exit: roads.ExitRead{Register: exitRegister()}}
	s, _ := exitService(f, m)
	if _, err := s.MotorwayExit(context.Background(), exitKey(), "A3", "58:1:999"); !errors.Is(err, roads.ErrUnknownExit) {
		t.Fatal(err)
	}
	if len(f.gotTables) != 0 || f.gotCorridor != "" {
		t.Errorf("an unknown junction read %d parking lists and the chargers %q", len(f.gotTables), f.gotCorridor)
	}
	m.exitErr = errStore
	if _, err := s.MotorwayExit(context.Background(), exitKey(), "A3", "58:1:110"); !errors.Is(err, errStore) || len(f.gotTables) != 0 || f.gotCorridor != "" {
		t.Errorf("a failed road read: %v, %d parking lists, the chargers %q", err, len(f.gotTables), f.gotCorridor)
	}
}

// TestMotorwayExitPartsStopWaitingWhenTheRequestEnds: with one read at a
// time, a part waiting for its turn leaves the wait when the request is
// cancelled and begins no read of its own.
func TestMotorwayExitPartsStopWaitingWhenTheRequestEnds(t *testing.T) {
	k := key("commercial", []access.Scope{"roads", "places"}, "op", "lsr", "st", features.CorridorFamily, roads.MotorwayFamily, exitPark, "p_other", "f1")
	s, f := exitWhereService(&locationFake{v: places.Location{Gemeinde: &places.Gemeinde{Name: "Köln", Family: "f1"}}}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var begun atomic.Int32
	started, release := make(chan struct{}, 2), make(chan struct{})
	f.held = func() {
		begun.Add(1)
		started <- struct{}{}
		<-release
	}
	done := make(chan error, 1)
	go func() {
		_, err := s.MotorwayExit(ctx, k, "A3", "58:1:110")
		done <- err
	}()
	<-started
	cancel()
	close(release)
	if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
		t.Errorf("the answer's error: %v", err)
	}
	if n := begun.Load(); n != 1 {
		t.Errorf("%d reads began, want the one that held the turn", n)
	}
}
