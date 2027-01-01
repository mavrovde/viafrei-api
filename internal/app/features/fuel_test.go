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
	"github.com/mavrovde/viafrei-api/internal/domain/openinghours"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

var fuRegister = []access.Terms{
	{Family: "f1", Domain: "energy", UseClasses: all, Version: "v1"},
	{Family: "f2", Domain: "energy", UseClasses: []access.UseClass{"consumer"}, Version: "v1"},
	{Family: "o1", Domain: "places", UseClasses: all, Version: "v1"},
}

type fuFake struct {
	*fake
	stations []energy.FuelStation
	readErr  error
	gotFams  []string
	cover    energy.FuelCoverage
	coverErr error
	covered  int
	coverAt  time.Time
	osm      []energy.OSMFuelStation
	osmErr   error
	osmFams  []string
	osmLimit int
	slugs    map[string]string
	slugErr  error
	slugIDs  [][]string
	owners   map[string]string
	ownerErr error
	asked    []string
	former   map[string]energy.Former
	formErr  error
	formFams []string

	withdrawn map[string]energy.FuelStationPage
	withErr   error
	withFams  []string
}

func (f *fuFake) FormerFuelStation(_ context.Context, slug string, fams []string) (energy.Former, error) {
	f.formFams = fams
	return f.former[slug], f.formErr
}

func (f *fuFake) WithdrawnFuelStation(_ context.Context, id string, fams []string) (energy.FuelStationPage, error) {
	f.withFams = fams
	if f.withErr != nil {
		return energy.FuelStationPage{}, f.withErr
	}
	st, ok := f.withdrawn[id]
	if !ok {
		return st, energy.ErrNotFound
	}
	return st, nil
}

func (f *fuFake) FuelStationOfSlug(_ context.Context, slug string) (string, error) {
	f.asked = append(f.asked, slug)
	return f.owners[slug], f.ownerErr
}

func (f *fuFake) FuelSlugs(_ context.Context, ids []string) (map[string]string, error) {
	f.slugIDs = append(f.slugIDs, ids)
	return f.slugs, f.slugErr
}

func (f *fuFake) OSMFuelNear(_ context.Context, _ energy.FuelQuery, fams []string, limit int) ([]energy.OSMFuelStation, error) {
	f.osmFams, f.osmLimit = fams, limit
	return f.osm, f.osmErr
}

func (f *fuFake) FuelCoverage(_ context.Context, _ energy.FuelQuery, _ []string, at time.Time) (energy.FuelCoverage, error) {
	f.covered++
	f.coverAt = at
	return f.cover, f.coverErr
}

func (f *fuFake) FuelNear(_ context.Context, _ energy.FuelQuery, fams []string) ([]energy.FuelStation, error) {
	f.gotFams = fams
	return f.stations, f.readErr
}

func fuService(f *fuFake) *features.Service {
	if f.fake == nil {
		f.fake = &fake{}
	}
	f.reg = fuRegister
	return features.New(features.Repositories{Register: f, Fuel: f}, features.Settings{Language: "en"}, func() time.Time { return now })
}

func TestFuelStationsAreRankedGatedAndAttributed(t *testing.T) {
	req.Covers(t, "FR-ENERGY-001", "SEC-030")
	// The hours decide: a keeps Saturday hours (closed on this Sunday) though
	// it reports open; b and c are open around the clock.
	yes := true
	allDay, saturday := openinghours.Hours{WholeDay: &yes}, openinghours.Hours{Times: []openinghours.OpeningTime{{Text: "Sa", Start: "08:00", End: "12:00"}}}
	f := &fuFake{stations: []energy.FuelStation{
		{ID: "a", DistanceM: 1, Open: "open", Hours: saturday, Family: "f1"},
		{ID: "b", DistanceM: 2, Open: "closed", Hours: allDay, Family: "f1"},
		{ID: "c", DistanceM: 3, Hours: allDay, Family: "f1"},
	}, slugs: map[string]string{"a": "tanke-a", "b": "tanke-b"}}
	a, err := fuService(f).FuelStations(context.Background(), key("commercial", []access.Scope{"energy"}, "f1", "f2"), energy.FuelQuery{OpenNow: true, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.gotFams, []string{"f1"}) || len(a.Items) != 1 || a.Items[0].ID != "b" || !a.HasMore || a.Matched != 2 ||
		a.DroppedClosed != 1 || !a.Partial || !a.At.Equal(now) || !slices.Equal(names(a.Families), []string{"f1"}) {
		t.Errorf("answer %+v", a)
	}
	// The page slugs are read for the stations kept alone.
	if len(f.slugIDs) != 1 || !slices.Equal(f.slugIDs[0], []string{"b"}) || a.Items[0].Slug == nil || *a.Items[0].Slug != "tanke-b" {
		t.Errorf("slugs %v %v", f.slugIDs, a.Items[0].Slug)
	}
	a, err = fuService(f).FuelStations(context.Background(), key("commercial", []access.Scope{"energy"}, "f1"), energy.FuelQuery{Limit: 3})
	if err != nil || a.HasMore || len(a.Items) != 3 || a.Items[2].ID != "c" || a.Items[2].Slug != nil || len(f.slugIDs) != 2 {
		t.Errorf("a station without a slug: %+v %v", a.Items, err)
	}
	f.stations = nil
	if _, err = fuService(f).FuelStations(context.Background(), key("commercial", []access.Scope{"energy"}, "f1"), energy.FuelQuery{Limit: 3}); err != nil || len(f.slugIDs) != 2 {
		t.Errorf("none kept, slugs read: %v %v", f.slugIDs, err)
	}
}

func TestFuelStationsRefusals(t *testing.T) {
	req.Covers(t, "SEC-030", "SEC-033")
	full := key("commercial", []access.Scope{"energy"}, "f1")
	for name, c := range map[string]struct {
		f    *fuFake
		k    access.Record
		want error
	}{
		"register":   {&fuFake{fake: &fake{regErr: errStore}}, full, errStore},
		"none":       {&fuFake{}, key("commercial", []access.Scope{"energy"}, "f2"), access.ErrNonePermitted},
		"read":       {&fuFake{readErr: errStore}, full, errStore},
		"slug read":  {&fuFake{stations: []energy.FuelStation{{ID: "s", Family: "f1"}}, slugErr: errStore}, full, errStore},
		"post-check": {&fuFake{stations: []energy.FuelStation{{Family: "f2"}}}, full, features.ErrGateViolation},
		"provenance": {&fuFake{fake: &fake{provErr: errStore}}, full, errStore},
		"osm read":   {&fuFake{osmErr: errStore}, key("commercial", []access.Scope{"energy", "places"}, "f1", "o1"), errStore},
		// A key that may read only energy families without filling
		// stations (charging) is refused, never answered empty.
		"no fuel family": {&fuFake{fake: &fake{feeding: map[provenance.Dataset][]string{provenance.DatasetFuel: {"f2"}}}},
			key("commercial", []access.Scope{"energy", "places"}, "f1", "o1"), access.ErrNonePermitted},
		"feeding": {&fuFake{fake: &fake{feedErr: errStore}}, full, errStore},
	} {
		if _, err := fuService(c.f).FuelStations(context.Background(), c.k, energy.FuelQuery{Limit: 5}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

// A fuel answer is asked of the energy families that hold filling stations:
// a key that may read Tankerkönig (the MCP's and the site's) is answered,
// one that may read none of them (charging only, or a public audience) is
// refused, never answered empty (api#345).
func TestFuelIsAskedOfTheFillingStationFamilies(t *testing.T) {
	req.Covers(t, "SEC-030")
	reg := []access.Terms{
		{Family: "tankerkoenig", Domain: "energy", UseClasses: []access.UseClass{"consumer"}, Audience: access.AudienceOwn, Version: "v1"},
		{Family: "c1", Domain: "energy", UseClasses: all, Version: "v1"},
	}
	svc := func(f *fuFake) *features.Service {
		f.fake = &fake{reg: reg, feeding: map[provenance.Dataset][]string{provenance.DatasetFuel: {"tankerkoenig"}}}
		return features.New(features.Repositories{Register: f, Fuel: f}, features.Settings{Language: "en"}, func() time.Time { return now })
	}
	own := func(scopes []access.Scope, sources ...string) access.Record {
		k := key("consumer", scopes, sources...)
		k.Audience = access.AudienceOwn
		return k
	}
	for name, k := range map[string]access.Record{
		"charging only": own([]access.Scope{"energy", access.ScopeSite}, "c1"),
		"public site":   key("consumer", []access.Scope{"energy", access.ScopeSite}, "tankerkoenig"),
	} {
		f := &fuFake{}
		if _, err := svc(f).FuelStations(context.Background(), k, energy.FuelQuery{Limit: 5}); !errors.Is(err, access.ErrNonePermitted) || f.gotFams != nil {
			t.Errorf("%s: %v, read %v", name, err, f.gotFams)
		}
		if _, _, err := svc(&fuFake{}).FuelStation(context.Background(), k, "s1", time.Hour); !errors.Is(err, access.ErrNonePermitted) {
			t.Errorf("%s, a station: %v", name, err)
		}
	}
	for name, k := range map[string]access.Record{
		"mcp":  own([]access.Scope{"energy"}, "tankerkoenig", "c1"),
		"site": own([]access.Scope{"energy", access.ScopeSite}, "tankerkoenig", "c1"),
	} {
		f := &fuFake{}
		if _, err := svc(f).FuelStations(context.Background(), k, energy.FuelQuery{Limit: 5}); err != nil || !slices.Equal(f.gotFams, []string{"tankerkoenig"}) {
			t.Errorf("%s: %v, read %v", name, err, f.gotFams)
		}
	}
}

// The coverage is read where the platform reads it: on every answer by
// price, on an empty one else, and only when asked.
func TestFuelCoverageIsReadWhereThePlatformReadsIt(t *testing.T) {
	req.Covers(t, "FR-ENERGY-001")
	k := key("commercial", []access.Scope{"energy"}, "f1")
	held := []energy.FuelStation{{ID: "a", Family: "f1", Prices: []energy.FuelPrice{{Product: "e5", Price: 1.8, ObservedAt: now}}}}
	for _, c := range []struct {
		name     string
		stations []energy.FuelStation
		q        energy.FuelQuery
		read     bool
	}{
		{"by price", held, energy.FuelQuery{Coverage: true, Sort: "price", Fuel: "e5", Limit: 5}, true},
		{"empty", nil, energy.FuelQuery{Coverage: true, Sort: "distance", Limit: 5}, true},
		{"listed", held, energy.FuelQuery{Coverage: true, Sort: "distance", Limit: 5}, false},
		{"not asked", nil, energy.FuelQuery{Sort: "price", Limit: 5}, false},
	} {
		f := &fuFake{stations: c.stations, cover: energy.FuelCoverage{StationsInRadius: 4}}
		a, err := fuService(f).FuelStations(context.Background(), k, c.q)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := a.Coverage != nil; got != c.read || (c.read && (f.covered != 1 || a.Coverage.StationsInRadius != 4 || !f.coverAt.Equal(now))) {
			t.Errorf("%s: read %v (%d), want %v: %+v", c.name, got, f.covered, c.read, a.Coverage)
		}
	}
	f := &fuFake{coverErr: errors.New("boom")}
	if _, err := fuService(f).FuelStations(context.Background(), k, energy.FuelQuery{Coverage: true, Limit: 5}); err == nil {
		t.Error("a failed coverage read answered")
	}
}

// OpenStreetMap's stations without a price are listed where the key may
// read its places, at most the limit and five, and credited.
func TestTheOSMStationsWithoutAPriceAreListedAndCredited(t *testing.T) {
	req.Covers(t, "FR-ENERGY-001")
	f := &fuFake{stations: []energy.FuelStation{{ID: "a", Family: "f1"}}, osm: []energy.OSMFuelStation{{Name: new("Tank"), Family: "o1"}}}
	a, err := fuService(f).FuelStations(context.Background(), key("commercial", []access.Scope{"energy", "places"}, "f1", "o1"), energy.FuelQuery{Limit: 10})
	if err != nil || len(a.OSMWithoutPrice) != 1 || f.osmLimit != energy.MaxOSMFuel || !slices.Equal(f.osmFams, []string{"o1"}) ||
		!slices.Equal(names(a.Families), []string{"f1", "o1"}) {
		t.Errorf("answer %+v %v", a, err)
	}
	f = &fuFake{stations: []energy.FuelStation{{ID: "a", Family: "f1"}}, osm: []energy.OSMFuelStation{{Name: new("Tank"), Family: "o1"}}}
	a, err = fuService(f).FuelStations(context.Background(), key("commercial", []access.Scope{"energy"}, "f1"), energy.FuelQuery{Limit: 2})
	if err != nil || len(a.OSMWithoutPrice) != 0 || f.osmFams != nil {
		t.Errorf("a key without places: %+v %v", a, err)
	}
}
