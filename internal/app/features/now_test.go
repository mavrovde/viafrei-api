package features_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	live "github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

type nowFake struct {
	*fake
	areas          []live.AreaRow
	stations       []live.StationRow
	areaErr, stErr error
	// areaPanic, when set, is what NowPunctuality panics with.
	areaPanic        any
	stationFamilies  []string
	stationsAt       time.Time
	punctualityAsked []string
	reports          []live.ReportRow
	reportErr        error
	reportFamilies   []string
	near             []live.NearRow
	nearErr          error
	placesAsked      int
	junctions        []live.Junction
	junctionErr      error
	junctionRoads    []string
	junctionFamilies []string
	police           []live.PoliceJamRow
	policeErr        error
	policeFamilies   []string
	placeFamilies    []string
	motorway         []live.MotorwayJamRow
	motorwayErr      error
	motorwayAsked    bool
	// keptAt, when set, is the instant a kept read answered the
	// punctuality read at (the store's keeper notes it on the request).
	keptAt time.Time
}

func (f *nowFake) NowPunctuality(ctx context.Context, families []string) ([]live.AreaRow, error) {
	f.punctualityAsked = families
	if f.areaPanic != nil {
		panic(f.areaPanic)
	}
	provenance.NoteKeptRead(ctx, f.keptAt)
	return f.areas, f.areaErr
}

func (f *nowFake) NowStations(_ context.Context, families []string, at time.Time) ([]live.StationRow, error) {
	f.stationFamilies, f.stationsAt = families, at
	return f.stations, f.stErr
}

// TestGermanyNowTilesAnswerOnTheirOwn: each tile from the families the key
// may read, credited in the site's order, a city named only with the
// gazetteer; a failed read, a missed deadline, a withheld realtime family
// and an empty read each its own outcome while the other tile answers; a
// key without the site scope refused.
func TestGermanyNowTilesAnswerOnTheirOwn(t *testing.T) {
	ctx := context.Background()
	reg := []access.Terms{{Family: "tripupdates", Domain: "roads", UseClasses: all, Version: "v1"},
		{Family: "delfi_static", Domain: "transit", UseClasses: all, Version: "v1"},
		{Family: "db_stada", Domain: "transit", UseClasses: all, Version: "v1"},
		{Family: "bkg_gvisys", Domain: "places", UseClasses: all, Version: "v1"}}
	at := now.Add(-time.Minute)
	berlin, slugA, slugB, stada, elsewhere := "Berlin", "a-hbf", "b-hbf", "db_stada", "db_other"
	f := &nowFake{fake: &fake{reg: reg},
		areas: []live.AreaRow{{Level: "all", Area: "de", Observed: 40, Stops: 9}, {Level: "land", Area: "11", Observed: 30, Late: 3, Newest: &at},
			{Level: "city", Area: "11000", Name: &berlin, Observed: 30, Late: 3}},
		stations: []live.StationRow{{Ord: 2, Dhid: "b", Slug: &slugB, SlugFamily: &elsewhere}, {Ord: 3, Dhid: "c", Slug: &slugA, SlugFamily: &stada},
			{Ord: 1, Dhid: "a", Observed: 4, Late: 1, Newest: &at, Slug: &slugA, SlugFamily: &stada}}}
	s := features.New(features.Repositories{Register: f, Now: f},
		features.Settings{Language: "en", NowCadence: time.Minute, NowStale: 15 * time.Minute, PartDeadline: time.Minute}, func() time.Time { return now })
	site := []access.Scope{access.ScopeSite}
	a, err := s.Now(ctx, key("commercial", site, "tripupdates", "delfi_static", "db_stada", "bkg_gvisys"), transitTopics)
	if err != nil || len(a.Tiles) != 2 || a.Meta.Partial {
		t.Fatalf("%+v %v", a, err)
	}
	p, st := a.Tiles[0], a.Tiles[1]
	if p.Outcome != live.OutcomeOK || !slices.Equal(p.Sources, []string{"tripupdates", "delfi_static", "bkg_gvisys"}) || len(p.Punctuality.Lands) != 16 ||
		len(p.Punctuality.Cities) != 1 || *p.Punctuality.Trips != 40 || p.Punctuality.Stops != 9 || !p.Seen.At.Equal(at) || p.Cadence != time.Minute {
		t.Errorf("punctuality %+v", p)
	}
	// The station tile credits the register family its slugs came from,
	// once, and never one the key may not read.
	if st.Outcome != live.OutcomeOK || !slices.Equal(st.Sources, []string{"tripupdates", "delfi_static", "db_stada"}) || st.Stations.Stations[0].Dhid != "a" ||
		st.Stations.Reporting != 1 || !f.stationsAt.Equal(now) || !slices.Equal(f.stationFamilies, []string{"db_stada", "delfi_static"}) || !slices.Equal(f.punctualityAsked, []string{"tripupdates"}) {
		t.Errorf("station %+v %v", st, f.stationFamilies)
	}
	if !slices.Equal(names(a.Meta.Families), []string{"bkg_gvisys", "db_stada", "delfi_static", "tripupdates"}) {
		t.Errorf("credits %v", names(a.Meta.Families))
	}
	// Without the gazetteer no city is named; the answer says that something
	// was withheld, and names no source the key may not read.
	a, _ = s.Now(ctx, key("commercial", site, "tripupdates", "delfi_static"), []live.Topic{live.Punctuality})
	if p := a.Tiles[0]; len(p.Punctuality.Cities) != 0 || len(p.Missing) != 0 || !a.Meta.Partial || a.Meta.Unanswered ||
		!slices.Equal(p.Sources, []string{"tripupdates", "delfi_static"}) {
		t.Errorf("without the gazetteer %+v", p)
	}
	// Each failure is its tile's.
	f.areaErr, f.stations = context.DeadlineExceeded, []live.StationRow{{Ord: 1, Dhid: "a"}}
	a, err = s.Now(ctx, key("commercial", site, "tripupdates", "delfi_static"), transitTopics)
	if err != nil || a.Tiles[0].Outcome != live.OutcomeTimeout || a.Tiles[1].Outcome != live.OutcomeEmpty || len(a.Tiles[1].Sources) != 0 ||
		!slices.Equal(a.Tiles[0].Missing, []string{"tripupdates", "delfi_static"}) || len(a.Tiles[1].Missing) != 0 || !a.Meta.Unanswered {
		t.Errorf("timeout and empty %+v %v", a.Tiles, err)
	}
	f.areaErr, f.areas = nil, nil
	f.stErr = errors.New("boom")
	a, _ = s.Now(ctx, key("commercial", site, "tripupdates"), transitTopics)
	if a.Tiles[0].Outcome != live.OutcomeEmpty || a.Tiles[1].Outcome != live.OutcomeUnavailable || len(a.Meta.Families) != 0 ||
		!slices.Equal(a.Tiles[1].Missing, []string{"tripupdates"}) {
		t.Errorf("empty and unavailable %+v", a.Tiles)
	}
	a, err = s.Now(ctx, key("commercial", site, "delfi_static"), transitTopics)
	if err != nil || a.Tiles[0].Outcome != live.OutcomeWithheld || a.Tiles[1].Outcome != live.OutcomeWithheld || !a.Meta.Partial || a.Meta.Unanswered || len(a.Tiles[0].Missing)+len(a.Tiles[1].Missing) != 0 ||
		!a.Tiles[0].Seen.Stale(now) || a.Tiles[0].Seen.StaleAfter != 15*time.Minute {
		t.Errorf("withheld %+v %v", a.Tiles, err)
	}
	if _, err := s.Now(ctx, key("commercial", []access.Scope{"transit"}, "tripupdates"), transitTopics); !errors.Is(err, features.ErrScopeDenied) {
		t.Errorf("without the site scope: %v", err)
	}
	f.stErr, f.stations = nil, []live.StationRow{{Ord: 1, Dhid: "a", Observed: 4, Late: 1, Newest: &at}}
	f.provErr = errors.New("boom")
	if _, err := s.Now(ctx, key("commercial", site, "tripupdates", "delfi_static"), transitTopics); err == nil {
		t.Error("a provenance error answered")
	}
	f.provErr, f.regErr = nil, errors.New("boom")
	if _, err := s.Now(ctx, key("commercial", site, "tripupdates"), transitTopics); err == nil {
		t.Error("a register error answered")
	}
}

// transitTopics are the two transit tiles.
var transitTopics = []live.Topic{live.Punctuality, live.Station}

// A tile answered from a kept read (the store's keeper, off the request
// path) makes the answer as of that read, its oldest: ages count from it,
// never from the request's instant; read live, the answer is as of now.
func TestGermanyNowIsAsOfItsOldestKeptRead(t *testing.T) {
	reg := []access.Terms{{Family: "tripupdates", Domain: "roads", UseClasses: all, Version: "v1"}}
	f := &nowFake{fake: &fake{reg: reg}, areas: []live.AreaRow{{Level: "all", Area: "de", Observed: 4}}}
	s := features.New(features.Repositories{Register: f, Now: f},
		features.Settings{Language: "en", NowCadence: time.Minute, NowStale: 15 * time.Minute, PartDeadline: time.Minute}, func() time.Time { return now })
	k := key("commercial", []access.Scope{access.ScopeSite}, "tripupdates")
	a, err := s.Now(context.Background(), k, []live.Topic{live.Punctuality})
	if err != nil || !a.Meta.At.Equal(now) {
		t.Fatalf("read live: as of %v, want %v (%v)", a.Meta.At, now, err)
	}
	f.keptAt = now.Add(-40 * time.Second)
	a, err = s.Now(context.Background(), k, []live.Topic{live.Punctuality})
	if err != nil || !a.Meta.At.Equal(f.keptAt) || a.Tiles[0].Outcome != live.OutcomeOK {
		t.Fatalf("from a kept read: as of %v, want %v (%+v %v)", a.Meta.At, f.keptAt, a.Tiles, err)
	}
}

// A part read that panics on its own goroutine is raised again on the
// request's, where the handler's recovery answers it (ERR-008): on the
// part's goroutine it would end the process.
func TestANowPartThatPanicsPanicsOnTheRequestsGoroutine(t *testing.T) {
	reg := []access.Terms{{Family: "tripupdates", Domain: "roads", UseClasses: all, Version: "v1"}}
	f := &nowFake{fake: &fake{reg: reg}, areaPanic: "index out of range [2] with length 0"}
	s := features.New(features.Repositories{Register: f, Now: f},
		features.Settings{Language: "en", NowCadence: time.Minute, NowStale: 15 * time.Minute, PartDeadline: time.Minute}, func() time.Time { return now })
	defer func() {
		if p, ok := recover().(*features.PartPanic); !ok || p.Value != f.areaPanic || len(p.Stack) == 0 || !strings.Contains(p.Error(), "index out of range") {
			t.Fatalf("raised %v, want the part's panic with its stack", p)
		}
	}()
	_, _ = s.Now(context.Background(), key("commercial", []access.Scope{access.ScopeSite}, "tripupdates"), []live.Topic{live.Punctuality})
	t.Fatal("no panic raised")
}
