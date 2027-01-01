package features_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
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
	set := features.Settings{Language: "en", MunicipalityReads: 5, MotorwaySummaryFresh: 30 * time.Minute, MotorwayLookAhead: time.Hour, Around: roads.AroundSettings{OnRoadM: 2000, ReachM: 5000, IPAreaM: 5000, ListMax: 30, LineMarginKm: 15, VG250BelowKm: 25, TownsMax: 12000},
		MotorwayRuns: roads.RoadWeatherRuns{Unavailable: 24 * time.Hour}}
	return features.New(features.Repositories{Register: f, Roads: r, Charging: f, ChargingPlaces: f, Parking: f, Motorways: m, MapLayers: mf, Places: f.fake},
		set, func() time.Time { return now }), mf, r
}

func aroundKey(drop ...string) access.Record {
	return key("commercial", []access.Scope{"roads", "places"}, slices.DeleteFunc([]string{"op", "lsr", "st", features.CorridorFamily, roads.MotorwayFamily, exitPark, "p_other",
		places.KreisFamily, streets.Family, "dwd"}, func(f string) bool { return slices.Contains(drop, f) })...)
}

// On a busy road the lorry parks of every family are nearer than the
// closure: it stays on the list, and its situation is read.
func TestLorryParksPushNoClosureOffTheAroundList(t *testing.T) {
	read, lat, lon := now.Add(-time.Minute), 50.13, 9.0
	f, m := &cpFake{}, &motorwaysFake{exit: roads.ExitRead{Register: exitRegister(),
		Live:    roads.ExitLiveInput{Summary: &roads.ExitSummary{ReadAt: &read, Tick: &read, Closures: 1}},
		Listing: []roads.RoadStatusLiveRow{{Road: "A3", Kind: "closure", ID: "c1", Title: cpStr("A3 | Alpha - Echo"), Lat: &lat, Lon: &lon}},
	}}
	s, _, rf := aroundService(f, m)
	rf.sits = []roads.Situation{{Family: roads.MotorwayFamily, Kind: "closure"}}
	for i := range 40 {
		f.parks = append(f.parks, parking.Site{ID: "pk" + strconv.Itoa(i), Family: exitPark, StoredKind: "truck", Location: geo.Point{Lat: 50.1 + float64(i)*0.0002, Lon: 9}})
	}
	a, err := s.MotorwayAround(context.Background(), aroundKey(), features.AroundQuery{Road: "A3", At: &roads.LatLon{Lat: 50.1, Lon: 9}, RadiusM: 5000})
	if err != nil {
		t.Fatal(err)
	}
	listed := roads.AroundCounts(a.Around.Listed(a.ListMax))
	if all := roads.AroundCounts(a.Around.Items); all[roads.AroundParking] != 40 || listed[roads.AroundClosure] != 1 || listed[roads.AroundParking] != 29 || len(a.Situations) != 1 {
		t.Errorf("of %v listed %v, situations %v", all, listed, a.Situations)
	}
	// The municipalities near the situations cannot be read: the block is an
	// error, as with any of its reads.
	rf.sits[0].Location, rf.nearErr = &geo.Point{Lat: lat, Lon: lon}, errStore
	if _, err = s.MotorwayAround(context.Background(), aroundKey(), features.AroundQuery{Road: "A3", At: &roads.LatLon{Lat: 50.1, Lon: 9}, RadiusM: 5000}); !errors.Is(err, errStore) {
		t.Errorf("a failed read: %v", err)
	}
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
	}, Related: []roads.Related{
		{Road: "A980", Here: &roads.RelatedJunction{Code: 1, Lat: 50.1, Lon: 9}},
		{Road: "A981", Here: &roads.RelatedJunction{Code: 2, Lat: 50.2, Lon: 9}},
		{Road: "A982"},
	}}
	s, mf, rf := aroundService(f, m)
	rf.sits = []roads.Situation{{Family: roads.MotorwayFamily, Kind: "closure"}}
	f.parks = []parking.Site{{ID: "pk", Family: exitPark, StoredKind: "truck", Location: geo.Point{Lat: 50.105, Lon: 9}}}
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
	// Every related road as the platform sends it, inside the radius or
	// not (the A981's junction lies 11 km off); one with no junction here
	// is dropped.
	if len(a.Related) != 2 || a.Related[0].Road != "A980" || a.Related[1].Road != "A981" {
		t.Errorf("related %+v", a.Related)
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

// The block's other layers: the cameras, the road-weather stations, the
// police messages and bridges, each of a family key may read, and the
// situations of the road operator's rows listed.
func TestMotorwayAroundLayers(t *testing.T) {
	read := now.Add(-time.Minute)
	lat, lon := 50.11, 9.0
	f, m := &cpFake{}, &motorwaysFake{exit: roads.ExitRead{Register: exitRegister(),
		Live:    roads.ExitLiveInput{Summary: &roads.ExitSummary{ReadAt: &read, Tick: &read, Closures: 1}},
		Listing: []roads.RoadStatusLiveRow{{Road: "A3", Kind: "closure", ID: "c1", Title: cpStr("A3 | Alpha - Echo"), Lat: &lat, Lon: &lon}},
	}}
	s, _, r := aroundService(f, m)
	f.reg = append(f.reg,
		access.Terms{Family: "hh_verkehrskameras", Domain: "roads", UseClasses: all, Version: "v1"},
		access.Terms{Family: "traffic_sh", Domain: "roads", UseClasses: all, Version: "v1"},
		access.Terms{Family: "bridges_sh", Domain: "roads", UseClasses: all, Version: "v1"},
		access.Terms{Family: "rw", Domain: "weather", UseClasses: all, Version: "v1"})
	interval := 300.0
	m.webcams = roads.WebcamsRead{Rows: []roads.WebcamRow{{Family: "hh_verkehrskameras", ID: "k1", Label: "Cam", Location: geo.Point{Lat: 50.105, Lon: 9}}},
		Checks: map[string]*ampel.Confirmation{"hh_verkehrskameras": {At: &read, IntervalS: &interval}}}
	slip := 4
	m.roadWeather = roads.RoadWeatherRead{Checked: true, Stations: []weather.RoadStation{{ID: "s1", Name: "Station", Family: "rw", ForecastFamily: "rw",
		Location: geo.Point{Lat: 50.102, Lon: 9}, Hours: []weather.RoadHour{{ValidAt: now, RunAt: now.Add(-time.Hour), Class: &slip}}}}}
	place, bridge, state := "A3 Alpha", "Brücke roadClosed", "Brücke voll gesperrt"
	message := nowRow("traffic_sh", "1", "accident", &lat, &lon)
	message.Title = cpStr("A3 roadClosed")
	m.messages = roads.MessagesRead{Rows: []roads.MessageRow{{ReportRow: message, PlaceText: &place},
		{ReportRow: nowRow("bridges_sh", "2", "roadworks", &lat, &lon), PlaceText: &bridge, DetailText: &state}},
		Checks: map[string]ampel.Confirmation{"traffic_sh": {At: &read, IntervalS: &interval}}, Lands: []string{"01"}}
	r.road.States = []string{"01"}
	r.sits = []roads.Situation{{Family: roads.MotorwayFamily, Kind: "closure", Headline: "A3 roadClosed"}}
	f.notes = map[string][]provenance.Note{roads.MotorwayFamily: {{Kind: provenance.TranslatedCredit, Text: "Zeile, bearbeitet"}}}
	k := aroundKey()
	k.Plan.Sources = append(k.Plan.Sources, "hh_verkehrskameras", "traffic_sh", "bridges_sh", "rw")
	ctx := context.Background()
	at := roads.LatLon{Lat: 50.1, Lon: 9}
	q := features.AroundQuery{Road: "A3", At: &at, RadiusM: 5000}
	a, err := s.MotorwayAround(ctx, k, q)
	if err != nil {
		t.Fatal(err)
	}
	counts := roads.AroundCounts(a.Around.Items)
	if counts[roads.AroundCamera] != 1 || counts[roads.AroundRoadWeather] != 1 || counts[roads.AroundMessage] != 1 || a.Meta.Partial {
		t.Errorf("counts %v partial %v", counts, a.Meta.Partial)
	}
	if i := slices.IndexFunc(a.Around.Items, func(i roads.AroundItem) bool { return i.Row.Kind == roads.AroundBridge }); i < 0 || *a.Around.Items[i].Row.Name != "Brücke Vollsperrung" {
		t.Errorf("the bridge's name keeps its code, or no bridge: %d", i)
	}
	if i := slices.IndexFunc(a.Around.Items, func(i roads.AroundItem) bool { return i.Row.Kind == roads.AroundMessage }); i < 0 || *a.Around.Items[i].Row.Name != "" || a.Around.Items[i].Row.Signal == nil {
		t.Errorf("the message's title keeps its code, or its signal is lost: %d", i)
	}
	if v, ok := a.Situations["c1"]; !ok || v.ID != "c1" || v.HeadlineBy != roads.HeadlineByViaFrei {
		t.Errorf("situations %+v", a.Situations)
	}
	if !slices.ContainsFunc(a.Meta.Families, func(v provenance.Family) bool {
		return v.Source.Family == roads.MotorwayFamily && v.Source.AttributionText == "Zeile, bearbeitet"
	}) {
		t.Errorf("a heading of ours is not credited as a change: %+v", a.Meta.Families)
	}
	if len(a.Account.Sight) != 3 || a.Account.Sight[2].Land != "01" {
		t.Errorf("sight %+v", a.Account.Sight)
	}
	for _, want := range []string{"hh_verkehrskameras", "traffic_sh", "rw"} {
		if !slices.Contains(famNames(a.Meta.Families), want) {
			t.Errorf("families %v lack %s", famNames(a.Meta.Families), want)
		}
	}
	// An IP area 5 km wide is off the road.
	q.IP = true
	if a, err = s.MotorwayAround(ctx, k, q); err != nil || a.Around.OnRoad {
		t.Errorf("ip %+v %v", a.Around.Nearest, err)
	}
	q.IP = false
	// The listed situations are read at once: one read per answer (two
	// answers so far).
	if r.readCalls != 2 {
		t.Errorf("%d situation reads", r.readCalls)
	}
	// A situation no longer held is left out; with no operator row listed
	// (the live read withheld) none is read; the read failing fails the
	// answer.
	r.sits = nil
	if a, err = s.MotorwayAround(ctx, k, q); err != nil || len(a.Situations) != 0 {
		t.Errorf("none held: %+v %v", a.Situations, err)
	}
	r.sits = []roads.Situation{{Family: roads.MotorwayFamily, Kind: "closure"}}
	r.readCalls = 0
	if a, err = s.MotorwayAround(ctx, aroundKey(roads.MotorwayFamily), q); err != nil || len(a.Situations) != 0 || r.readCalls != 0 {
		t.Errorf("no operator row: %+v %v (%d reads)", a.Situations, err, r.readCalls)
	}
	r.readErr = errStore
	if _, err = s.MotorwayAround(ctx, k, q); !errors.Is(err, errStore) {
		t.Errorf("situation read: %v", err)
	}
	r.readErr = nil
	// The operator's lists that did not answer are not withheld.
	m.exit.LiveFailed = errStore
	if a, err = s.MotorwayAround(ctx, k, q); err != nil || a.Meta.Partial || !a.Meta.Unanswered {
		t.Errorf("unanswered: withheld %v, unanswered %v, %v", a.Meta.Partial, a.Meta.Unanswered, err)
	}
	m.exit.LiveFailed = nil
	// The layers withheld: partial; each read failing.
	if a, err = s.MotorwayAround(ctx, aroundKey(), q); err != nil || !a.Meta.Partial || a.Meta.Unanswered {
		t.Errorf("withheld %v %v", a.Meta.Partial, err)
	}
	for name, fail := range map[string]func(bool){
		"webcams":  func(on bool) { m.webcamsErr = errIf(on) },
		"weather":  func(on bool) { m.roadWeatherErr = errIf(on) },
		"messages": func(on bool) { m.messagesErr = errIf(on) },
	} {
		fail(true)
		if _, err = s.MotorwayAround(ctx, k, q); !errors.Is(err, errStore) {
			t.Errorf("%s: %v", name, err)
		}
		fail(false)
	}
}

// TestTheAroundBlockSendsEveryRelatedRoad: the parity golden's case of the
// platform's motorway page (test/parity/around/gen.mjs, related.around):
// it sends every related road of the A7 although the spur's junction lies
// 50 km off the 5 km radius; so does the around block, in the platform's
// order.
func TestTheAroundBlockSendsEveryRelatedRoad(t *testing.T) {
	raw, err := os.ReadFile("../../../test/parity/around/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Related struct {
			Around struct {
				RadiusKm float64 `json:"radiusKm"`
				Sent     []struct {
					Kind  string             `json:"kind"`
					Road  string             `json:"road"`
					Here  struct{ Code int } `json:"here"`
					There struct{ Code int } `json:"there"`
				} `json:"sent"`
				HereM []float64 `json:"hereM"`
			} `json:"around"`
		} `json:"related"`
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	ga := g.Related.Around
	if len(ga.Sent) == 0 || len(ga.HereM) != len(ga.Sent) {
		t.Fatalf("the golden's case: %+v", ga)
	}
	for _, m := range ga.HereM {
		if m <= ga.RadiusKm*1000 {
			t.Fatalf("the golden's related road is inside the radius: %v m", m)
		}
	}
	var rel []roads.Related
	for _, e := range ga.Sent {
		rel = append(rel, roads.Related{Kind: roads.RelatedKind(e.Kind), Road: e.Road, Here: &roads.RelatedJunction{Code: e.Here.Code, Lat: 50.5, Lon: 9.5},
			There: &roads.RelatedJunction{Code: e.There.Code}})
	}
	f, m := &cpFake{}, &motorwaysFake{exit: roads.ExitRead{Register: exitRegister()}, crossings: roads.CrossingsRead{Related: rel}}
	s, _, _ := aroundService(f, m)
	at := roads.LatLon{Lat: 50.1, Lon: 9}
	a, err := s.MotorwayAround(context.Background(), aroundKey(), features.AroundQuery{Road: "A3", At: &at, RadiusM: int(ga.RadiusKm * 1000)})
	if err != nil {
		t.Fatal(err)
	}
	var got, want []string
	for _, e := range a.Related {
		got = append(got, string(e.Kind)+" "+e.Road)
	}
	for _, e := range ga.Sent {
		want = append(want, e.Kind+" "+e.Road)
	}
	if !slices.Equal(got, want) {
		t.Errorf("related %v, the platform sends %v", got, want)
	}
}
