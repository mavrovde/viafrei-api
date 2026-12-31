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
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/rules"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

type locationFake struct {
	*fake
	v       places.Location
	err     error
	zones   []rules.Zone
	zoneErr error
	gotZone []rules.ZoneQuery
	roads   bool
	gotFams []string
	// entries the zone list holds, the codes asked and its error.
	entries  []rules.ListEntry
	gotCodes []string
	entryErr error
}

func (f *locationFake) Zones(_ context.Context, q rules.ZoneQuery, _ []string, _ time.Time) ([]rules.Zone, error) {
	f.gotZone = append(f.gotZone, q)
	return f.zones, f.zoneErr
}

func (f *locationFake) Topic(context.Context, string, string) (rules.Topic, error) {
	return rules.Topic{}, nil
}

func (f *locationFake) ZoneEntries(_ context.Context, codes []string) ([]rules.ListEntry, error) {
	f.gotCodes = codes
	return f.entries, f.entryErr
}

func (f *locationFake) ZoneEntryNamed(context.Context, string) (*rules.ListEntry, error) {
	return nil, nil
}

func (f *locationFake) GemeindeAt(context.Context, geo.Point, int, []string) (*places.Place, error) {
	return nil, nil
}

func (f *locationFake) Location(_ context.Context, _ places.LocationQuery, fams []string) (places.Location, error) {
	if f.held != nil {
		f.held()
	}
	f.gotFams = fams
	return f.v, f.err
}

func locationService(f *locationFake) *features.Service {
	if f.fake == nil {
		f.fake = &fake{}
	}
	f.reg = registerOf("places")
	if f.roads {
		f.reg = append(f.reg, access.Terms{Family: "z1", Domain: "roads", UseClasses: all, Version: "v1"},
			access.Terms{Family: "z2", Domain: "roads", UseClasses: []access.UseClass{"consumer"}, Version: "v1"})
	}
	return features.New(features.Repositories{Register: f, Locations: f, Rules: f}, features.Settings{Language: "en"}, func() time.Time { return now })
}

func TestLocation(t *testing.T) {
	req.Covers(t, "SEC-030")
	full := key("commercial", []access.Scope{"places"}, "f1")
	v := places.Location{Address: &places.Address{Family: "f1"}, District: &places.Place{Family: "f1"}, State: &places.Place{Family: "f1"}, Gemeinde: &places.Gemeinde{Family: "f1"}}
	a, err := locationService(&locationFake{v: v}).Location(context.Background(), full, places.LocationQuery{})
	if err != nil || a.Address == nil || a.Municipality != nil || !a.Meta.At.Equal(now) || a.Zone != nil || !slices.Equal(names(a.Meta.Families), []string{"f1"}) {
		t.Errorf("answer %+v %v", a, err)
	}
	// a source that is held and could not be asked makes the answer a partial one, of what else there is
	both := key("consumer", []access.Scope{"places"}, "f1", "f2")
	unread := v
	unread.Withheld = true
	before, err := locationService(&locationFake{v: v}).Location(context.Background(), both, places.LocationQuery{})
	after, err2 := locationService(&locationFake{v: unread}).Location(context.Background(), both, places.LocationQuery{})
	if err != nil || err2 != nil || before.Meta.Partial || !after.Meta.Partial || after.District == nil {
		t.Errorf("partial %v, then %v: %v %v", before.Meta.Partial, after.Meta.Partial, err, err2)
	}
	// nothing found: the places families consulted are named
	if a, err := locationService(&locationFake{}).Location(context.Background(), full, places.LocationQuery{}); err != nil || !slices.Equal(names(a.Meta.Families), []string{"f1"}) {
		t.Errorf("empty answer %+v %v", a, err)
	}
	// A position that may lie abroad credits the addresses it was judged by.
	abroad := places.Location{State: &places.Place{Family: "f1"}, MayLieAbroad: true, AbroadFamily: "f2"}
	a, err = locationService(&locationFake{v: abroad}).Location(context.Background(), key("consumer", []access.Scope{"places"}, "f1", "f2"), places.LocationQuery{})
	if err != nil || len(a.Meta.Families) != 2 {
		t.Errorf("abroad %+v %v", a.Meta.Families, err)
	}
	// A Land chosen by its area credits the area's family (#299).
	byArea := places.Location{State: &places.Place{Family: "f1"}, StateArea: "f2"}
	a, err = locationService(&locationFake{v: byArea}).Location(context.Background(), key("consumer", []access.Scope{"places"}, "f1", "f2"), places.LocationQuery{})
	if err != nil || !slices.Equal(names(a.Meta.Families), []string{"f1", "f2"}) {
		t.Errorf("by area %+v %v", a.Meta.Families, err)
	}
	// Abroad, the nearest German Gemeinde and the crossings credit their
	// families.
	border := places.Location{MayLieAbroad: true, AbroadFamily: "f1", BorderGemeinde: &places.BorderGemeinde{Family: "f1"}, CrossingFamilies: []string{"f2", "f1"}}
	a, err = locationService(&locationFake{v: border}).Location(context.Background(), key("consumer", []access.Scope{"places"}, "f1", "f2"), places.LocationQuery{})
	if err != nil || !slices.Equal(names(a.Meta.Families), []string{"f1", "f2"}) {
		t.Errorf("border %+v %v", a.Meta.Families, err)
	}
	// The nearest junction is read of the places and the roads families and
	// credits its node's family and its road's.
	jf := &locationFake{roads: true, v: places.Location{Junction: &places.Junction{Family: "f1", RoadBy: "z1"}}}
	a, err = locationService(jf).Location(context.Background(), key("commercial", []access.Scope{"places"}, "f1", "z1"), places.LocationQuery{})
	if err != nil || !slices.Equal(jf.gotFams, []string{"f1", "z1"}) || !slices.Contains(names(a.Meta.Families), "z1") {
		t.Errorf("junction: read %v, credited %v, %v", jf.gotFams, names(a.Meta.Families), err)
	}
	for name, c := range map[string]struct {
		f    *locationFake
		want error
	}{
		"register":   {&locationFake{fake: &fake{regErr: errStore}}, errStore},
		"no places":  {&locationFake{fake: &fake{}}, access.ErrNonePermitted},
		"read":       {&locationFake{err: errStore}, errStore},
		"post-check": {&locationFake{v: places.Location{Municipality: &places.Place{Family: "f2"}}}, features.ErrGateViolation},
		"gemeinde":   {&locationFake{v: places.Location{Gemeinde: &places.Gemeinde{Family: "f2"}}}, features.ErrGateViolation},
		"border":     {&locationFake{v: places.Location{BorderGemeinde: &places.BorderGemeinde{Family: "f2"}}}, features.ErrGateViolation},
		"crossings":  {&locationFake{v: places.Location{CrossingFamilies: []string{"f2"}}}, features.ErrGateViolation},
		"junction":   {&locationFake{v: places.Location{Junction: &places.Junction{Family: "f1", RoadBy: "z2"}}}, features.ErrGateViolation},
		"zones":      {&locationFake{roads: true, zoneErr: errStore}, errStore},
		"zone check": {&locationFake{roads: true, zones: []rules.Zone{{Role: "zone", Inside: true, Family: "z2"}}}, features.ErrGateViolation},
		"provenance": {&locationFake{fake: &fake{provErr: errStore}}, errStore},
	} {
		k := full
		if name == "no places" {
			k = key("commercial", []access.Scope{"places"}, "f2")
		}
		if c.f.roads {
			k = key("commercial", []access.Scope{"places"}, "f1", "z1")
		}
		if _, err := locationService(c.f).Location(context.Background(), k, places.LocationQuery{}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

func TestLocationZoneAsThePlatformStatesIt(t *testing.T) {
	req.Covers(t, "SEC-030")
	full := key("commercial", []access.Scope{"places"}, "f1", "z1")
	at := places.LocationQuery{At: geo.Point{Lat: 52.5, Lon: 13.4}}
	inside := []rules.Zone{{Key: "k1", Role: "zone", Name: "Berlin", Inside: true, Family: "z1"}, {Key: "k2", Role: "exempt_road", Name: "A100", Family: "z1"}}
	for name, c := range map[string]struct {
		zones []rules.Zone
		kind  string
		fams  []string
	}{
		"inside, with its exempt road":      {inside, "inside", []string{"f1", "z1"}},
		"none within reach: no attribution": {nil, "unknown", []string{"f1"}},
	} {
		f := &locationFake{roads: true, zones: c.zones, v: places.Location{State: &places.Place{Family: "f1"}}}
		a, err := locationService(f).Location(context.Background(), full, at)
		if err != nil || a.Zone == nil || a.Zone.Kind != c.kind || !slices.Equal(names(a.Meta.Families), c.fams) {
			t.Errorf("%s: %+v %v", name, a, err)
			continue
		}
		if len(f.gotZone) != 1 || f.gotZone[0].At == nil || *f.gotZone[0].At != at.At {
			t.Errorf("%s: asked %+v", name, f.gotZone)
		}
	}
	// a key that may read no zone source gets no verdict, and no error
	f := &locationFake{roads: true, zones: inside}
	if a, err := locationService(f).Location(context.Background(), key("commercial", []access.Scope{"places"}, "f1"), at); err != nil || a.Zone != nil || len(f.gotZone) != 0 {
		t.Errorf("no zone source: %+v %v", a, err)
	}
}

// TestAPageLocationIsTheLocationOfItsPoint: a page's description of its
// point is Location's, asked at that point, its fact families credited after
// the page's own (none when no fact is found); none, the page's families as
// they were, for a key without the scope places or one that may read no
// places family; a failed read or a post-check fails the page.
func TestAPageLocationIsTheLocationOfItsPoint(t *testing.T) {
	ctx := context.Background()
	at := geo.Point{Lat: 50.94, Lon: 6.96}
	page := []provenance.Family{{Source: access.Source{Family: "pg"}}}
	full := key("commercial", []access.Scope{"places", "transit"}, "f1")
	v := places.Location{District: &places.Place{Family: "f1"}, Gemeinde: &places.Gemeinde{Name: "Köln", Family: "f1"}}
	f := &locationFake{v: v}
	a, fams, err := locationService(f).PageLocation(ctx, full, at, page)
	want, _ := locationService(&locationFake{v: v}).Location(ctx, full, places.LocationQuery{At: at})
	if err != nil || a == nil || a.Gemeinde == nil || a.Gemeinde.Name != "Köln" || !slices.Equal(names(fams), []string{"pg", "f1"}) ||
		!a.Meta.At.Equal(now) || a.Meta.Partial != want.Meta.Partial {
		t.Fatalf("answer %+v, credited %v, %v", a, names(fams), err)
	}
	// Of the roads families it reads the location code list's alone: the
	// others move all the time and name no junction.
	jf := &locationFake{roads: true, v: v}
	js := locationService(jf)
	jf.reg = append(jf.reg, access.Terms{Family: features.CorridorFamily, Domain: "roads", UseClasses: all, Version: "v1"})
	if _, _, err := js.PageLocation(ctx, key("commercial", []access.Scope{"places"}, "f1", "z1", features.CorridorFamily), at, page); err != nil ||
		!slices.Equal(jf.gotFams, []string{"f1", features.CorridorFamily}) {
		t.Errorf("a page's junction is read of %v, %v", jf.gotFams, err)
	}
	if a, fams, err := locationService(&locationFake{}).PageLocation(ctx, full, at, page); err != nil || a == nil || !slices.Equal(names(fams), []string{"pg"}) {
		t.Errorf("nothing found: %+v, credited %v, %v", a, names(fams), err)
	}
	for name, k := range map[string]access.Record{
		"no scope places":  key("commercial", []access.Scope{"transit"}, "f1"),
		"no places family": key("commercial", []access.Scope{"places"}, "f2"),
	} {
		f := &locationFake{v: v}
		if a, fams, err := locationService(f).PageLocation(ctx, k, at, page); err != nil || a != nil || !slices.Equal(names(fams), []string{"pg"}) {
			t.Errorf("%s: %+v, credited %v, %v", name, a, names(fams), err)
		}
	}
	for name, c := range map[string]struct {
		f    *locationFake
		want error
	}{
		"register":   {&locationFake{fake: &fake{regErr: errStore}}, errStore},
		"read":       {&locationFake{err: errStore}, errStore},
		"post-check": {&locationFake{v: places.Location{Municipality: &places.Place{Family: "f2"}}}, features.ErrGateViolation},
		"provenance": {&locationFake{fake: &fake{provErr: errStore}, v: v}, errStore},
	} {
		if _, _, err := locationService(c.f).PageLocation(ctx, full, at, page); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

func (f *locationFake) GemeindeKeyAt(context.Context, geo.Point, []string) (string, error) {
	return "", nil
}
