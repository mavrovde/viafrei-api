package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/streets"
	"github.com/mavrovde/viafrei-api/internal/domain/vg250"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
)

// aroundService is the around block's service over the exit service's
// fakes, a map fake sharing its register, and the places, streets and
// weather families.
func aroundService(f *cpFake, m *motorwaysFake) (*features.Service, *mapFake, *roadFake) {
	exitService(f, m)
	f.reg = append(f.reg,
		access.Terms{Family: places.KreisFamily, Domain: "places", UseClasses: all, Version: "v1"},
		access.Terms{Family: streets.Family, Domain: "streets", UseClasses: all, Version: "v1"},
		access.Terms{Family: "dwd", Domain: "weather", UseClasses: all, Version: "v1"})
	mf := &mapFake{fake: f.fake, lines: []roads.MapLine{
		{Road: "A3", Chains: [][]roads.LatLon{{{Lat: 50, Lon: 9}, {Lat: 50.2, Lon: 9}}}},
		{Road: "A7", Chains: [][]roads.LatLon{{{Lat: 50.1, Lon: 8.9}, {Lat: 50.1, Lon: 9.3}}}},
	}}
	r := &roadFake{road: roads.Road{Ref: "A3"}, fake: f.fake}
	set := features.Settings{Language: "en", MotorwaySummaryFresh: 30 * time.Minute, MotorwayLookAhead: time.Hour, Around: roads.DefaultAroundSettings()}
	return features.New(features.Repositories{Register: f, Roads: r, Charging: f, ChargingPlaces: f, Parking: f, Motorways: m, MapLayers: mf, Places: f.fake},
		set, func() time.Time { return now }), mf, r
}

func aroundKey(drop ...string) access.Record {
	return key("commercial", []access.Scope{"roads", "places"}, slices.DeleteFunc([]string{"op", "lsr", "st", features.CorridorFamily, roads.MotorwayFamily, exitPark, "p_other",
		places.KreisFamily, streets.Family, "dwd"}, func(f string) bool { return slices.Contains(drop, f) })...)
}

func TestMotorwayAroundAnswersTheBlock(t *testing.T) {
	read := now.Add(-time.Minute)
	lat, lon := 50.11, 9.0
	f, m := &cpFake{}, &motorwaysFake{exit: roads.ExitRead{Register: exitRegister(),
		Live:    roads.ExitLiveInput{Summary: &roads.ExitSummary{ReadAt: &read, Tick: &read, Closures: 1}},
		Listing: []roads.RoadStatusLiveRow{{Road: "A3", Kind: "closure", ID: "c1", Title: cpStr("A3 | Alpha - Echo"), Subtitle: cpStr("Alpha -> Echo"), Lat: &lat, Lon: &lon}},
	}}
	ev := "GLÄTTE"
	m.warnings = roads.RoadWarnings{Warnings: []roads.RoadWarning{{Warning: weather.Warning{Family: "dwd", Level: 2, Event: &ev, From: now.Add(-time.Hour)},
		Points: []geo.Point{{Lat: 50.12, Lon: 9}}}}}
	m.crossings = roads.CrossingsRead{Crossings: []roads.Crossing{
		{Junction: roads.Junction{ID: "x1", Name: "Charlie", Lat: 50.1, Lon: 9}, Roads: []roads.CrossingRoad{{Road: "A7"}}},
		{Junction: roads.Junction{ID: "x2", Name: "Far", Lat: 50.2, Lon: 9}},
		{Junction: roads.Junction{ID: "x3", Name: "Off", Lat: 52, Lon: 12}},
	}}
	s, mf, _ := aroundService(f, m)
	f.parks = []parking.Site{{ID: "pk", Family: exitPark, Location: geo.Point{Lat: 50.105, Lon: 9}}}
	mf.towns = []places.MapTown{{Name: "Big", At: geo.Point{Lat: 50.1, Lon: 9.01}}, {Name: "", At: geo.Point{Lat: 50.1, Lon: 9}}, {Name: "Far", At: geo.Point{Lat: 53, Lon: 9}}}
	d := "M0 0L1 1"
	mf.streetRows = []streets.Class{{Class: 1, Ways: 2, D: &d}}
	ctx := context.Background()
	at := roads.LatLon{Lat: 50.1, Lon: 9}
	a, err := s.MotorwayAround(ctx, aroundKey(), features.AroundQuery{Road: "a3", At: &at, RadiusM: 5000, Direction: "north"})
	if err != nil || a.Road != "A3" || !a.Around.OnRoad || a.Dir != "north" || a.ListMax != 30 || a.Place.Name != "Charlie" || a.Place.Picked || a.Place.Outside {
		t.Fatalf("%+v %v", a, err)
	}
	var kinds []string
	for _, i := range a.Around.Items {
		kinds = append(kinds, i.Row.Kind)
	}
	if !slices.Equal(kinds, []string{roads.AroundParking, roads.AroundClosure, roads.AroundDWD}) {
		t.Errorf("kinds %v", kinds)
	}
	if len(a.Crossings) != 1 || a.Crossings[0].Junction.ID != "x1" {
		t.Errorf("crossings %+v", a.Crossings)
	}
	if a.Context == nil || len(a.Context.Towns) != 1 || a.Context.Towns[0].Rank != 1 || len(a.Context.Network) != 1 || len(a.Context.Streets) != 1 {
		t.Errorf("context %+v", a.Context)
	}
	if mf.gotTowns.Limit != 12000 || mf.gotTowns.Box == nil {
		t.Errorf("towns query %+v", mf.gotTowns)
	}
	if len(a.VG250) != 0 && a.Meta.Families[len(a.Meta.Families)-1].Source.Family != vg250.Family {
		t.Errorf("vg250 credit %v", famNames(a.Meta.Families))
	}
	fams := famNames(a.Meta.Families)
	for _, want := range []string{features.CorridorFamily, roads.MotorwayFamily, exitPark, "dwd", places.KreisFamily, streets.Family} {
		if !slices.Contains(fams, want) {
			t.Errorf("families %v lack %s", fams, want)
		}
	}
	if a.Account.Lamp == "" || a.Meta.Partial {
		t.Errorf("account %+v partial %v", a.Account, a.Meta.Partial)
	}
	// A wide radius draws no borders; a position off the road answers
	// whether it may lie outside Germany.
	off := roads.LatLon{Lat: 50.1, Lon: 9.2}
	mf.facts = &places.PositionFacts{Loaded: true}
	if a, err = s.MotorwayAround(ctx, aroundKey(), features.AroundQuery{Road: "A3", At: &off, RadiusM: 30000}); err != nil || len(a.VG250) != 0 || a.Around.OnRoad || !a.Place.Outside ||
		slices.Contains(famNames(a.Meta.Families), vg250.Family) {
		t.Fatalf("wide %+v %v", a.Place, err)
	}
	if a.Other == nil || a.Other.Road != "A7" {
		t.Errorf("other %+v", a.Other)
	}
	mf.facts = nil
	// A chosen Gemeinde is placed at its point and named.
	f.agsGemeinde = places.AgsGemeinde{AGS: "06412000", Name: "Gemeinde", Location: geo.Point{Lat: 50.1, Lon: 9}, Family: places.KreisFamily}
	if a, err = s.MotorwayAround(ctx, aroundKey(), features.AroundQuery{Road: "A3", AGS: "06412000", RadiusM: 5000, FromExit: "58:1:100", ToExit: "58:1:110"}); err != nil ||
		!a.Place.Picked || a.Place.Name != "Gemeinde" || a.Around.Trip != nil {
		t.Fatalf("picked %+v %v", a.Place, err)
	}
}

func TestMotorwayAroundWithheldAndFailed(t *testing.T) {
	f, m := &cpFake{}, &motorwaysFake{exit: roads.ExitRead{Register: exitRegister()}}
	s, mf, r := aroundService(f, m)
	ctx := context.Background()
	at := roads.LatLon{Lat: 50.1, Lon: 9}
	q := features.AroundQuery{Road: "A3", At: &at, RadiusM: 5000}
	// Nothing but the register: partial, no context, no streets.
	a, err := s.MotorwayAround(ctx, aroundKey(roads.MotorwayFamily, "op", "lsr", exitPark, places.KreisFamily, streets.Family, "dwd"), q)
	if err != nil || !a.Meta.Partial || a.Context != nil {
		t.Fatalf("withheld %+v %v", a, err)
	}
	a, err = s.MotorwayAround(ctx, aroundKey(streets.Family), q)
	if err != nil || a.Context == nil || a.Context.Streets != nil {
		t.Fatalf("no streets %+v %v", a.Context, err)
	}
	// The register's road unknown, the corridor withheld.
	if _, err = s.MotorwayAround(ctx, aroundKey(features.CorridorFamily), q); !errors.Is(err, access.ErrNonePermitted) {
		t.Fatalf("corridor: %v", err)
	}
	// Chosen exits that are none, a Gemeinde none holds.
	bad := q
	bad.FromExit = "58:1:999"
	if _, err = s.MotorwayAround(ctx, aroundKey(), bad); !errors.Is(err, roads.ErrUnknownExit) {
		t.Fatalf("from: %v", err)
	}
	bad.FromExit, bad.ToExit = "", "58:1:999"
	if _, err = s.MotorwayAround(ctx, aroundKey(), bad); !errors.Is(err, roads.ErrUnknownExit) {
		t.Fatalf("to: %v", err)
	}
	bad.ToExit = "58:1:120"
	if _, err = s.MotorwayAround(ctx, aroundKey(), bad); err != nil {
		t.Fatalf("to only: %v", err)
	}
	bad.FromExit, bad.ToExit = "58:1:110", ""
	if _, err = s.MotorwayAround(ctx, aroundKey(), bad); err != nil {
		t.Fatalf("from only: %v", err)
	}
	// The junction's town names the place; a crossing behind the anchor.
	m.exit.Register.Junctions[1].Town = &roads.Town{Name: "Foxtown"}
	m.crossings = roads.CrossingsRead{Crossings: []roads.Crossing{{Junction: roads.Junction{ID: "b", Lat: 50.09, Lon: 9}}}}
	if a, err = s.MotorwayAround(ctx, aroundKey(), q); err != nil || a.Place.Name != "Foxtown" || len(a.Crossings) != 1 {
		t.Fatalf("town %+v %v", a.Place, a.Crossings)
	}
	ags := features.AroundQuery{Road: "A3", AGS: "01001000", RadiusM: 5000}
	f.agsErr = places.ErrNotFound
	if _, err = s.MotorwayAround(ctx, aroundKey(), ags); !errors.Is(err, places.ErrOutsideGermany) {
		t.Fatalf("ags none: %v", err)
	}
	f.agsErr = errStore
	if _, err = s.MotorwayAround(ctx, aroundKey(), ags); !errors.Is(err, errStore) {
		t.Fatalf("ags store: %v", err)
	}
	f.agsErr = nil
	// Each store failing.
	for name, fail := range map[string]func(bool){
		"exit":    func(on bool) { m.exitErr = errIf(on) },
		"warn":    func(on bool) { m.err = errIf(on) },
		"facts":   func(on bool) { mf.factsErr = errIf(on) },
		"lines":   func(on bool) { mf.linesErr = errIf(on) },
		"layers":  func(on bool) { mf.layerErr = errIf(on) },
		"streets": func(on bool) { mf.streetsErr = errIf(on) },
		"parks":   func(on bool) { f.pkErr = errIf(on) },
		"road":    func(on bool) { r.roadErr = errIf(on) },
		"charger": func(on bool) { f.corrErr = errIf(on) },
		"credits": func(on bool) { f.provErr = errIf(on) },
		"xings":   func(on bool) { m.crossingsErr = errIf(on) },
		"parking": func(on bool) { f.regErr = errIf(on) },
	} {
		fail(true)
		if _, err = s.MotorwayAround(ctx, aroundKey(), q); err == nil {
			t.Errorf("%s: no error", name)
		}
		fail(false)
	}
	// The register or the credits failing at each read in turn.
	for n := 1; n <= 12; n++ {
		f.regFailAt = n
		_, _ = s.MotorwayAround(ctx, aroundKey(), q)
		f.regFailAt, f.provErr, f.provErrOnCall, f.provCalls = 0, errStore, n, 0
		_, _ = s.MotorwayAround(ctx, aroundKey(), q)
		f.provErr, f.provErrOnCall, f.regCalls = nil, 0, 0
	}
	// No line to place on.
	m.exit.Register.Line = nil
	if _, err = s.MotorwayAround(ctx, aroundKey(), q); !errors.Is(err, places.ErrOutsideGermany) {
		t.Fatalf("no line: %v", err)
	}
}

func errIf(on bool) error {
	if on {
		return errStore
	}
	return nil
}
