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
)

// resolveFake answers every candidate read with its rows and nothing else.
type resolveFake struct {
	*fake
	rows    []places.GazetteerRow
	readErr error
	gotFams []string
	kreise  map[string]string
	hits    []places.PoiHit
	hitsErr error
	pois    *poiFake
}

func (f *resolveFake) PostcodeOf(context.Context, string) (*places.Postcode, error) { return nil, nil }

func (f *resolveFake) ResolveReads(families []string) places.ResolveReads {
	f.gotFams = slices.Clone(families)
	return f
}

func (f *resolveFake) CandidateRows(context.Context, places.CandidateRead) ([]places.GazetteerRow, error) {
	return f.rows, f.readErr
}

func (f *resolveFake) RoadRows(context.Context, string, int) ([]places.GazetteerRow, error) {
	return nil, nil
}

func (f *resolveFake) LandsNear(context.Context, []float64, []float64, float64, []string) (map[int]string, error) {
	return nil, nil
}

func (f *resolveFake) KreisNames(context.Context, []string) (map[string]string, error) {
	return f.kreise, nil
}

func (f *resolveFake) ShownStops(context.Context, string, int) ([]places.GazetteerRow, error) {
	return nil, nil
}

func (f *resolveFake) JunctionsNamed(context.Context, string, float64, int) ([]places.NamedJunction, error) {
	return nil, nil
}

func (f *resolveFake) JunctionOfNames(context.Context, []string) (string, error) { return "", nil }
func (f *resolveFake) StopOfNames(context.Context, []string) (string, error)     { return "", nil }

func (f *resolveFake) LCLNear(_ context.Context, lons, _ []float64) ([][]places.LCLPoint, error) {
	return make([][]places.LCLPoint, len(lons)), nil
}

func (f *resolveFake) PoiRows(context.Context, places.PoiRead) ([]places.PoiHit, error) {
	return f.hits, f.hitsErr
}

func (f *resolveFake) PlaceWords(context.Context, []string) ([]string, bool, error) {
	return nil, false, nil
}

func (f *resolveFake) AddressRows(context.Context, string, []any) ([]places.AddressHit, error) {
	return nil, nil
}

func (f *resolveFake) StreetRows(context.Context, string, []any) ([]places.StreetHit, error) {
	return nil, nil
}

func (f *resolveFake) IsLoaded(context.Context, string) (bool, error) { return true, nil }

func resolveService(f *resolveFake) *features.Service {
	if f.fake == nil {
		f.fake = &fake{}
	}
	if f.reg == nil {
		f.reg = append(registerOf("places"), access.Terms{Family: "t1", Domain: "transit", UseClasses: all, Version: "v1"})
	}
	return features.New(features.Repositories{Register: f, Resolver: f, Pois: f.pois}, features.Settings{Language: "en"}, func() time.Time { return now })
}

func town(source string) []places.GazetteerRow {
	lat, lon, pop := 47.55, 9.69, 25_000
	return []places.GazetteerRow{{ID: "1", Kind: "city", Name: "Lindau", NameNorm: "lindau", SourceID: source, ExternalID: "1", Lat: &lat, Lon: &lon, Population: &pop, Score: 1}}
}

func TestResolvePlace(t *testing.T) {
	k := key("commercial", []access.Scope{"places"}, "f1", "t1")
	f := &resolveFake{rows: town("f1")}
	a, err := resolveService(f).ResolvePlace(context.Background(), k, "Lindau")
	if err != nil || a.Resolution.Kind != places.ResolvedPoint || a.Lang != "en" || !slices.Equal(names(a.Meta.Families), []string{"f1"}) || !a.Meta.At.Equal(now) {
		t.Fatalf("answer %+v %v", a, err)
	}
	// The stop families of transit ride along; a key reading no roads
	// family resolves without them.
	if !slices.Equal(f.gotFams, []string{"f1", "t1"}) {
		t.Errorf("families %v", f.gotFams)
	}
	// No one place: nothing credited.
	none := &resolveFake{}
	if a, err := resolveService(none).ResolvePlace(context.Background(), k, "Lindau"); err != nil || a.Resolution.Kind == places.ResolvedPoint || a.Meta.Families != nil {
		t.Fatalf("none %+v %v", a, err)
	}
}

func TestResolvePlaceRefusals(t *testing.T) {
	k := key("commercial", []access.Scope{"places"}, "f1", "t1")
	for name, f := range map[string]*resolveFake{
		"register":   {fake: &fake{regErr: errStore}},
		"read":       {rows: town("f1"), readErr: errStore},
		"provenance": {rows: town("f1"), fake: &fake{provErr: errStore}},
	} {
		if _, err := resolveService(f).ResolvePlace(context.Background(), k, "Lindau"); !errors.Is(err, errStore) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := resolveService(&resolveFake{}).ResolvePlace(context.Background(), key("commercial", []access.Scope{"energy"}), "Lindau"); err == nil {
		t.Error("no places scope: no refusal")
	}
	if _, err := resolveService(&resolveFake{rows: town("zz")}).ResolvePlace(context.Background(), k, "Lindau"); !errors.Is(err, features.ErrGateViolation) {
		t.Errorf("a family the key may not read: %v", err)
	}
}

// A suggestion shows a place as the answer does: its families are credited,
// and one the key may not read is refused.
func TestResolvePlaceCreditsItsSuggestionsAndTheKreis(t *testing.T) {
	k := key("commercial", []access.Scope{"places"}, "f1", "t1")
	near := town("f1")
	near[0].Score = 0.6
	a, err := resolveService(&resolveFake{rows: near}).ResolvePlace(context.Background(), k, "Lindow")
	if err != nil || a.Resolution.Kind != places.ResolvedNone || len(a.Resolution.Suggestions) != 1 || !slices.Equal(names(a.Meta.Families), []string{"f1"}) {
		t.Fatalf("suggested %+v %v", a, err)
	}
	near[0].SourceID = "zz"
	if _, err := resolveService(&resolveFake{rows: near}).ResolvePlace(context.Background(), k, "Lindow"); !errors.Is(err, features.ErrGateViolation) {
		t.Errorf("a suggestion of a family the key may not read: %v", err)
	}
	code := "09776116"
	keyed := town("f1")
	keyed[0].AdminCode = &code
	f := &resolveFake{fake: &fake{}, rows: keyed, kreise: map[string]string{"09776": "Lindau (Bodensee)"}}
	f.reg = append(registerOf("places"), access.Terms{Family: places.KreisFamily, Domain: "places", UseClasses: all, Version: "v1"})
	a, err = resolveService(f).ResolvePlace(context.Background(), key("commercial", []access.Scope{"places"}, "f1", places.KreisFamily), "Lindau")
	if err != nil || a.Resolution.Kreis == nil || !slices.Contains(names(a.Meta.Families), places.KreisFamily) {
		t.Fatalf("the Kreis's credit: %+v %v", a, err)
	}
}

// A place of interest an answer names is read by its key and credited; what it
// states rides along, and a failed read fails.
func TestAResolvedPlaceOfInterestIsReadWhole(t *testing.T) {
	k := key("commercial", []access.Scope{"places"}, "f1", "osm")
	hit := places.PoiHit{ID: "7", Name: new("Turmhaus Mitte"), Category: "amenity", CategoryValue: "parking", Lat: 50, Lon: 9, Tier: 9, Score: 1}
	f := &resolveFake{hits: []places.PoiHit{hit}, pois: &poiFake{byKey: map[int64]places.Poi{7: {Key: 7, Family: "f1"}}}}
	f.fake = &fake{reg: registerOf("places")}
	f.reg = append(f.reg, access.Terms{Family: "osm", Domain: "places", UseClasses: all, Version: "v1"})
	a, err := resolveService(f).ResolvePlace(context.Background(), k, "Turmhaus Mitte")
	if err != nil || a.Pois[7].Family != "f1" || !slices.Contains(names(a.Meta.Families), "f1") {
		t.Fatalf("answer %+v %v", a, err)
	}
	f.pois.err = errStore
	if _, err = resolveService(f).ResolvePlace(context.Background(), k, "Turmhaus Mitte"); !errors.Is(err, errStore) {
		t.Errorf("a failed read: %v", err)
	}
}
