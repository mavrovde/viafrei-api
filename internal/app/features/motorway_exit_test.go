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
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

const exitPark = "park_bosch_static"

// exitRegister is a straight road north along longitude 9 from latitude 50:
// 21 points 0.01° apart, the junctions Alpha (code 100), Charlie (110) and
// Echo (120), and a Tank- und Rastanlage at latitude 50.04.
func exitRegister() roads.Register {
	var r roads.Register
	var chain []roads.RegisterPoint
	for i := range 21 {
		lat := 50 + 0.01*float64(i)
		j := -1
		if i%10 == 0 {
			j = len(r.Junctions)
			r.Junctions = append(r.Junctions, roads.RegisterJunction{Code: 100 + i, Name: []string{"Alpha", "Charlie", "Echo"}[i/10], Type: "AS", Lat: lat, Lon: 9})
		}
		chain = append(chain, roads.RegisterPoint{Code: 100 + i, Lat: lat, Lon: 9, Junction: j})
	}
	r.Line = [][]roads.RegisterPoint{chain}
	r.Services = []roads.ServicePoint{{Code: 104, Name: "Rasthof", Lat: 50.04, Lon: 9}}
	return r
}

// exitService is the exit service over f and m: its road A3, the register
// of cpTerms, the junctions' register, the road operator and two parking
// families, one the map may draw.
func exitService(f *cpFake, m *motorwaysFake) (*features.Service, *roadFake) {
	f.fake = &fake{texts: map[string]string{"op": "© op", "lsr": "© lsr", exitPark: "© park"}, licences: map[string]string{"op": "CC BY 4.0", "lsr": "ODbL", exitPark: "GeoNutzV"}}
	f.reg = append(slices.Clone(cpTerms),
		access.Terms{Family: features.CorridorFamily, Domain: "roads", UseClasses: all, Version: "v1"},
		access.Terms{Family: roads.MotorwayFamily, Domain: "roads", UseClasses: all, Version: "v1"},
		access.Terms{Family: exitPark, Domain: "parking", UseClasses: all, Version: "v1"},
		access.Terms{Family: "p_other", Domain: "parking", UseClasses: all, Version: "v1"})
	r := &roadFake{road: roads.Road{Ref: "A3"}, fake: f.fake}
	return features.New(features.Repositories{Register: f, Roads: r, Charging: f, ChargingPlaces: f, Parking: f, Motorways: m},
		features.Settings{Language: "en", MotorwaySummaryFresh: 30 * time.Minute}, func() time.Time { return now }), r
}

func exitKey(drop ...string) access.Record {
	return key("commercial", []access.Scope{"roads"}, slices.DeleteFunc([]string{"op", "lsr", "st", features.CorridorFamily, roads.MotorwayFamily, exitPark, "p_other"},
		func(f string) bool { return slices.Contains(drop, f) })...)
}

func TestMotorwayExitListsEachCarriageway(t *testing.T) {
	read := now.Add(-time.Minute)
	lat, lon := 50.11, 9.0
	f, m := &cpFake{}, &motorwaysFake{exit: roads.ExitRead{Register: exitRegister(),
		Live:    roads.ExitLiveInput{Summary: &roads.ExitSummary{ReadAt: &read, Tick: &read, Closures: 1}},
		Listing: []roads.RoadStatusLiveRow{{Road: "A3", Kind: "closure", ID: "c1", Title: cpStr("A3 | Alpha - Echo"), Subtitle: cpStr("Alpha -> Echo"), Lat: &lat, Lon: &lon}},
	}}
	s, _ := exitService(f, m)
	f.recs = []energy.PlaceRecord{
		{Source: "op", SiteID: "fast", Name: cpStr("Fast"), Location: geo.Point{Lat: 50.13, Lon: 9}},
		{Source: "lsr", SiteID: "share", Location: geo.Point{Lat: 50.12, Lon: 9}},
	}
	f.parks = []parking.Site{{ID: "other", Family: "p_other", StoredKind: "truck", Location: geo.Point{Lat: 50.105, Lon: 9}}, {ID: "pk", Family: exitPark, StoredKind: "truck", Location: geo.Point{Lat: 50.14, Lon: 9}}}
	ctx := context.Background()
	a, err := s.MotorwayExit(ctx, exitKey(), "a3", "58:1:110")
	if err != nil || a.Road != "A3" || a.Exit != 1 || len(a.Register.Junctions) != 3 {
		t.Fatalf("%+v %v", a, err)
	}
	if !slices.Equal(m.gotExit, []any{"A3", now, 30 * time.Minute, true}) {
		t.Errorf("read %v", m.gotExit)
	}
	w := a.Ways
	if w.Live != roads.ExitLiveRead || len(w.Pos.Events) != 1 || w.Pos.Events[0].ID != "c1" || len(w.Neg.Events) != 0 {
		t.Errorf("events %+v %+v", w.Pos.Events, w.Neg.Events)
	}
	if w.Pos.Next == nil || w.Pos.Next.ID != "fast" || w.Pos.Next.Kind != roads.StopCharging || w.Neg.Next == nil || w.Neg.Next.Kind != roads.StopService {
		t.Errorf("next %+v %+v", w.Pos.Next, w.Neg.Next)
	}
	if fams := famNames(a.Meta.Families); !slices.Equal(fams, []string{roads.MotorwayFamily, features.CorridorFamily, "op"}) || a.Meta.Partial || !a.Meta.At.Equal(now) {
		t.Errorf("families %v partial %v", fams, a.Meta.Partial)
	}
	// A drawable parking site nearer than the charger is the next stop.
	f.parks = append(f.parks, parking.Site{ID: "near", Family: exitPark, StoredKind: "truck", Location: geo.Point{Lat: 50.115, Lon: 9}})
	if a, _ = s.MotorwayExit(ctx, exitKey(), "A3", "58:1:110"); a.Ways.Pos.Next.ID != "near" || !slices.Contains(famNames(a.Meta.Families), exitPark) {
		t.Errorf("parking next %+v", a.Ways.Pos.Next)
	}
	// A title that carries a raw code is left out (#105 B3): the kind stays.
	m.exit.Listing[0].Title = cpStr("A3 | roadClosed")
	if a, _ = s.MotorwayExit(ctx, exitKey(), "A3", "58:1:110"); len(a.Ways.Pos.Events) == 0 || a.Ways.Pos.Events[0].Title != nil || a.Ways.Pos.Events[0].Kind != "closure" {
		t.Errorf("a code in a title %+v", a.Ways.Pos.Events)
	}
	// A quiet road lists nothing and still credits the road operator.
	m.exit.Live.Summary.Closures = 0
	m.exit.Listing = nil
	if a, _ = s.MotorwayExit(ctx, exitKey(), "A3", "58:1:110"); a.Ways.Live != roads.ExitLiveQuiet || len(a.Ways.Pos.Events) != 0 || !slices.Contains(famNames(a.Meta.Families), roads.MotorwayFamily) {
		t.Errorf("quiet %+v", a.Ways)
	}
	// A failed read of the road operator reads its lists as unread, as the
	// platform's page does, and hands the error on.
	m.exit.LiveFailed = errStore
	if a, err = s.MotorwayExit(ctx, exitKey(), "A3", "58:1:110"); err != nil || a.Ways.Live != roads.ExitLiveUnread || !errors.Is(a.LiveFailed, errStore) || !a.Meta.Unanswered ||
		slices.Contains(famNames(a.Meta.Families), roads.MotorwayFamily) {
		t.Errorf("failed read: %+v %v", a, err)
	}
}

func TestMotorwayExitWithoutTheLiveListsOrStops(t *testing.T) {
	f, m := &cpFake{}, &motorwaysFake{exit: roads.ExitRead{Register: exitRegister()}}
	s, _ := exitService(f, m)
	ctx := context.Background()
	a, err := s.MotorwayExit(ctx, exitKey(roads.MotorwayFamily, "op", "lsr", "st", exitPark, "p_other"), "A3", "58:1:100")
	if err != nil || a.Ways.Live != roads.ExitLiveUnread || !a.Meta.Partial || a.Meta.Unanswered || m.gotExit[3] != false {
		t.Fatalf("%+v %v", a, err)
	}
	if a.Ways.Pos.Next == nil || a.Ways.Pos.Next.Kind != roads.StopService || a.Ways.Neg.Next != nil {
		t.Errorf("next %+v %+v", a.Ways.Pos.Next, a.Ways.Neg.Next)
	}
	if fams := famNames(a.Meta.Families); !slices.Equal(fams, []string{features.CorridorFamily}) {
		t.Errorf("families %v", fams)
	}
	// One of two parking families permitted is partial too.
	if a, err = s.MotorwayExit(ctx, exitKey("p_other"), "A3", "58:1:100"); err != nil || !a.Meta.Partial || a.Ways.Live != roads.ExitLiveUnread {
		t.Errorf("one parking family: %+v %v", a.Meta, err)
	}
}

func TestMotorwayExitRefusals(t *testing.T) {
	ctx := context.Background()
	f, m := &cpFake{}, &motorwaysFake{exit: roads.ExitRead{Register: exitRegister()}}
	s, r := exitService(f, m)
	if _, err := s.MotorwayExit(ctx, exitKey(), "A3", "58:1:999"); !errors.Is(err, roads.ErrUnknownExit) {
		t.Errorf("unknown exit: %v", err)
	}
	if _, err := s.MotorwayExit(ctx, exitKey(features.CorridorFamily), "A3", "58:1:100"); !errors.Is(err, access.ErrNonePermitted) {
		t.Errorf("no register: %v", err)
	}
	m.exit.Register.Line = nil
	if _, err := s.MotorwayExit(ctx, exitKey(), "A3", "58:1:100"); !errors.Is(err, roads.ErrUnknownExit) {
		t.Errorf("no line: %v", err)
	}
	m.exit.Register = exitRegister()
	f.pkErr = errStore
	if _, err := s.MotorwayExit(ctx, exitKey(), "A3", "58:1:100"); !errors.Is(err, errStore) {
		t.Errorf("parking: %v", err)
	}
	f.pkErr, f.corrErr = nil, errStore
	if _, err := s.MotorwayExit(ctx, exitKey(), "A3", "58:1:100"); !errors.Is(err, errStore) {
		t.Errorf("charging: %v", err)
	}
	f.corrErr, m.exitErr = nil, errStore
	if _, err := s.MotorwayExit(ctx, exitKey(), "A3", "58:1:100"); !errors.Is(err, errStore) {
		t.Errorf("read: %v", err)
	}
	m.exitErr, f.provErr = nil, errStore
	if _, err := s.MotorwayExit(ctx, exitKey(), "A3", "58:1:100"); !errors.Is(err, errStore) {
		t.Errorf("parking families' register rows: %v", err)
	}
	// The first provenance read is the parking families', the second the
	// answer's own credits: an answer without them is none.
	f.provErrOnCall, f.provCalls = 2, 0
	if a, err := s.MotorwayExit(ctx, exitKey(), "A3", "58:1:100"); !errors.Is(err, errStore) || a.Road != "" || f.provCalls != 2 {
		t.Errorf("attribution: %+v %v after %d provenance reads", a, err, f.provCalls)
	}
	f.provErr, f.provErrOnCall, f.regErr = nil, 0, errStore
	if _, err := s.MotorwayExit(ctx, exitKey(), "A3", "58:1:100"); !errors.Is(err, errStore) {
		t.Errorf("charging register: %v", err)
	}
	f.regErr, f.fake.regErr = nil, errStore
	if _, err := s.MotorwayExit(ctx, exitKey(), "A3", "58:1:100"); !errors.Is(err, errStore) {
		t.Errorf("licence register: %v", err)
	}
	f.fake.regErr, r.roadErr = nil, roads.ErrUnknownRoad
	if _, err := s.MotorwayExit(ctx, exitKey(), "A9", "58:1:100"); !errors.Is(err, roads.ErrUnknownRoad) {
		t.Errorf("road: %v", err)
	}
}

// An interchange exit names its interchange from the national read of its
// point (roads.InterchangeOf); an exit that is none asks nothing, and a
// failed read fails the answer.
func TestMotorwayExitNamesItsInterchange(t *testing.T) {
	ctx := context.Background()
	reg := exitRegister()
	reg.Junctions[1].Type = "AK"
	f, m := &cpFake{}, &motorwaysFake{exit: roads.ExitRead{Register: reg},
		ix: []roads.InterchangePoint{{Road: "A3", Code: 110, Name: "Charlie"}, {Road: "A1", Code: 7, Name: "Charlie"}}}
	s, _ := exitService(f, m)
	a, err := s.MotorwayExit(ctx, exitKey(), "A3", "58:1:110")
	if err != nil || a.Interchange == nil || a.Interchange.Name != "Charlie" || len(a.Interchange.Points) != 2 || a.Interchange.Points[0].Road != "A1" ||
		!slices.Equal(m.gotIx, []any{"A3", 110}) {
		t.Fatalf("%+v %v %v", a.Interchange, m.gotIx, err)
	}
	if a, err = s.MotorwayExit(ctx, exitKey(), "A3", "58:1:100"); err != nil || a.Interchange != nil || len(m.gotIx) != 2 {
		t.Errorf("an exit: %+v %v %v", a.Interchange, m.gotIx, err)
	}
	m.ixErr = errStore
	if _, err := s.MotorwayExit(ctx, exitKey(), "A3", "58:1:110"); !errors.Is(err, errStore) {
		t.Errorf("read: %v", err)
	}
}
