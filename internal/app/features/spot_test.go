package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/spot"
)

type spotFake struct {
	*fake
	cands   []spot.Candidate
	err     error
	calls   int
	gotFams []string
	gotAt   [2]float64
	gotSet  spot.Rules
}

func (f *spotFake) SpotCandidates(_ context.Context, lat, lon float64, fams []string, r spot.Rules) ([]spot.Candidate, error) {
	f.calls++
	f.gotFams, f.gotAt, f.gotSet = fams, [2]float64{lat, lon}, r
	return f.cands, f.err
}

// spotRules are the default reach of the spot.* settings.
var spotRules = spot.Rules{
	Fuel:       spot.Rule{Base: 40, Cap: 75, MaxAcc: 75},
	Charging:   spot.Rule{Base: 25, Cap: 50, MaxAcc: 50},
	StationHub: spot.Rule{Base: 250, Cap: 300, MaxAcc: 150}, StationMid: spot.Rule{Base: 150, Cap: 200, MaxAcc: 150},
	StationHalt: spot.Rule{Base: 80, Cap: 120, MaxAcc: 150},
	Rest:        spot.Rule{Base: 200, Cap: 300, MaxAcc: 150},
	PerKind:     3,
}

func spotService(f *spotFake) *features.Service {
	if f.fake == nil {
		f.fake = &fake{}
	}
	f.reg = []access.Terms{
		{Family: "fuel1", Domain: "energy", UseClasses: all, Version: "v1"},
		{Family: "stada", Domain: "transit", UseClasses: all, Version: "v1"},
		{Family: "bast_lcl", Domain: "places", UseClasses: all, Version: "v1"},
		{Family: "town", Domain: "places", UseClasses: all, Version: "v1"},
	}
	return features.New(features.Repositories{Register: f, Spots: f}, features.Settings{Language: "en", Spot: spotRules}, func() time.Time { return now })
}

func spotStr(s string) *string { return &s }

// TestSpotReadsEachKindUnderItsScopeAndCreditsTheChosenFamily: the read
// asks the energy families with the scope energy, the transit families
// with transit, and the location code list with roads; the answer names
// the chosen object and credits its family alone.
func TestSpotReadsEachKindUnderItsScopeAndCreditsTheChosenFamily(t *testing.T) {
	f := &spotFake{cands: []spot.Candidate{
		{Kind: spot.Station, Key: "1", Metres: 30, Name: spotStr("Halt"), Slug: spotStr("halt"), Family: "stada"},
		{Kind: spot.Rest, Key: "9", Metres: 100, Name: spotStr("Allertal"), Road: spotStr("A7"), Family: "bast_lcl"},
	}}
	k := key("consumer", []access.Scope{"site", "energy", "transit", "roads"}, "fuel1", "stada", "bast_lcl", "town")
	h, ok, a, err := spotService(f).Spot(context.Background(), k, spot.Ask{Lat: 52.5, Lon: 13.4, Acc: 10})
	if err != nil || !ok || h.Kind != spot.Station || h.Slug != "halt" || h.Label != "Halt" {
		t.Fatalf("%+v %v %v", h, ok, err)
	}
	if got := slices.Sorted(slices.Values(f.gotFams)); !slices.Equal(got, []string{"bast_lcl", "fuel1", "stada"}) || f.gotAt != [2]float64{52.5, 13.4} || f.gotSet != spotRules {
		t.Errorf("read %v at %v under %+v", f.gotFams, f.gotAt, f.gotSet)
	}
	if !slices.Equal(names(a.Families), []string{"stada"}) {
		t.Errorf("credited %v", names(a.Families))
	}

	// without the scope roads the list is not read; without transit no station
	f.cands = []spot.Candidate{{Kind: spot.Fuel, Key: "x", Metres: 10, Who: spotStr("Aral"), Slug: spotStr("aral-x"), Family: "fuel1"}}
	h, ok, _, err = spotService(f).Spot(context.Background(), key("consumer", []access.Scope{"site", "energy"}, "fuel1", "stada", "bast_lcl"), spot.Ask{Lat: 52.5, Lon: 13.4, Acc: 10})
	if err != nil || !ok || h.Slug != "aral-x" || !slices.Equal(f.gotFams, []string{"fuel1"}) {
		t.Errorf("%+v %v %v read %v", h, ok, err, f.gotFams)
	}
}

// TestSpotAnswersNoneWithoutAMatchOrAPage: nothing inside a radius, a
// chosen row that names no page, and a lookup that cannot match (too vague)
// are none, the latter without a read; a failed read or a row of a family
// not permitted is an error.
func TestSpotAnswersNoneWithoutAMatchOrAPage(t *testing.T) {
	k := key("consumer", []access.Scope{"site", "energy", "transit", "roads"}, "fuel1", "stada", "bast_lcl")
	at := spot.Ask{Lat: 52.5, Lon: 13.4, Acc: 10}
	for name, cands := range map[string][]spot.Candidate{
		"far":     {{Kind: spot.Fuel, Key: "x", Metres: 300, Family: "fuel1"}},
		"no page": {{Kind: spot.Station, Key: "1", Metres: 5, Family: "stada"}},
	} {
		f := &spotFake{cands: cands}
		if _, ok, a, err := spotService(f).Spot(context.Background(), k, at); ok || err != nil || len(a.Families) != 0 {
			t.Errorf("%s: %v %v %v", name, ok, err, a.Families)
		}
	}
	f := &spotFake{}
	if _, ok, a, err := spotService(f).Spot(context.Background(), k, spot.Ask{Lat: 52.5, Lon: 13.4, Acc: 151}); ok || err != nil || f.calls != 0 || !a.At.Equal(now) {
		t.Errorf("vague: %v %v read %d", ok, err, f.calls)
	}
	f = &spotFake{err: errStore}
	if _, _, _, err := spotService(f).Spot(context.Background(), k, at); !errors.Is(err, errStore) {
		t.Errorf("read: %v", err)
	}
	f = &spotFake{cands: []spot.Candidate{{Kind: spot.Fuel, Key: "x", Metres: 5, Who: spotStr("A"), Slug: spotStr("a-x"), Family: "other"}}}
	if _, _, _, err := spotService(f).Spot(context.Background(), k, at); !errors.Is(err, features.ErrGateViolation) {
		t.Errorf("post-check: %v", err)
	}
}

// TestSiteLanguages: the 22 site languages, German first; the answer's own
// texts German for de, English for every other; a message language asked
// under a context is read back, none when none is asked.
func TestSiteLanguages(t *testing.T) {
	if len(features.SiteLanguages) != 22 || features.SiteLanguages[0] != "de" || features.SiteLanguages[21] != "lv" {
		t.Errorf("%v", features.SiteLanguages)
	}
	if features.AnswerLanguageOf("de") != "de" || features.AnswerLanguageOf("ru") != "en" {
		t.Error("answer language")
	}
	if l, ok := features.MessageLanguageOf(features.WithMessageLanguage(context.Background(), "uk")); !ok || l != "uk" {
		t.Errorf("%q %v", l, ok)
	}
	if _, ok := features.MessageLanguageOf(context.Background()); ok {
		t.Error("none asked")
	}
}

// TestSpotTakesItsReachFromTheSettings: a fix too vague for the default
// rules is read under rules that take it, and the candidates are chosen by
// them.
func TestSpotTakesItsReachFromTheSettings(t *testing.T) {
	f := &spotFake{fake: &fake{}, cands: []spot.Candidate{{Kind: spot.Fuel, Key: "x", Metres: 100, Slug: spotStr("aral-x"), Family: "fuel1"}}}
	k := key("consumer", []access.Scope{"site", "energy"}, "fuel1")
	if _, ok, _, err := spotService(f).Spot(context.Background(), k, spot.Ask{Lat: 52.5, Lon: 13.4, Acc: 160}); ok || err != nil || f.calls != 0 {
		t.Fatalf("default rules: %v %v %d", ok, err, f.calls)
	}
	wide := spotRules
	wide.Fuel = spot.Rule{Base: 100, Cap: 200, MaxAcc: 180}
	f.reg = []access.Terms{{Family: "fuel1", Domain: "energy", UseClasses: all, Version: "v1"}}
	s := features.New(features.Repositories{Register: f, Spots: f}, features.Settings{Language: "en", Spot: wide}, func() time.Time { return now })
	h, ok, _, err := s.Spot(context.Background(), k, spot.Ask{Lat: 52.5, Lon: 13.4, Acc: 160})
	if err != nil || !ok || h.Slug != "aral-x" || f.calls != 1 || f.gotSet != wide {
		t.Errorf("wide rules: %+v %v %v %d", h, ok, err, f.calls)
	}
}
