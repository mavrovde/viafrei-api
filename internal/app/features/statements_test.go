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
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// gemeindeFake answers which Gemeinde a point lies in.
type gemeindeFake struct {
	features.Locations
	key   string
	err   error
	calls int
}

func (f *gemeindeFake) GemeindeKeyAt(context.Context, geo.Point, []string) (string, error) {
	f.calls++
	return f.key, f.err
}

const said = "Die Stadt trägt Baustellen vor allem an den Hauptverkehrsstraßen ein: anderswo heißt keine Meldung nicht, dass keine Baustelle ist."

// saying makes the source r1 say said of its data, for the area given.
func saying(t *testing.T, area string) { t.Helper(); sayingText(t, said, area) }

func sayingText(t *testing.T, text, area string) {
	t.Helper()
	set, wrong := answers.NewSet([]answers.Registered{{Source: "r1", MayTranslate: true, Answers: []byte(`{"statement": {"text": "` + text + `", "area": "` + area + `"}}`)}})
	if len(wrong) > 0 {
		t.Fatal(wrong)
	}
	before := answers.Use(set)
	t.Cleanup(func() { answers.Use(before) })
}

func statementsOf(fams []provenance.Family) []string {
	return provenance.Notes(fams, provenance.Statement)
}

// TestAPlaceInASourcesAreaIsToldWhatItSays is #563 A: an answer about a place
// in the area a source speaks of gives its statement and credits it, with
// rows of the source, of another, or none at all; a place outside gives it
// only beside a row of the source.
func TestAPlaceInASourcesAreaIsToldWhatItSays(t *testing.T) {
	k := key("consumer", roadsScope, "r1", "r2")
	row := func(family string) []roads.Situation { return []roads.Situation{{Family: family}} }
	for name, c := range map[string]struct {
		area, in string
		sits     []roads.Situation
		states   []string
		ahead    bool
		want     bool
		reads    int
	}{
		"in the area, nothing listed":            {"09162000", "09162000", nil, []string{"09"}, false, true, 1},
		"in the area, another's row listed":      {"09162000", "09162000", row("r2"), []string{"08", "09"}, false, true, 1},
		"in the area, its own row listed":        {"09162000", "09162000", row("r1"), []string{"09"}, false, true, 1},
		"no Land known":                          {"09162000", "09162000", nil, []string{}, false, true, 1},
		"in the Kreis it speaks of":              {"09162", "09162000", nil, []string{"09"}, false, true, 1},
		"beside the area, nothing listed":        {"09162000", "09184119", nil, []string{"09"}, false, false, 1},
		"beside the area, its row listed":        {"09162000", "09184119", row("r1"), []string{"09"}, false, true, 1},
		"another Land, nothing listed, not read": {"09162000", "", nil, []string{"01"}, false, false, 0},
		"of no area, nothing listed":             {"", "09162000", nil, []string{"09"}, false, false, 0},
		"of no area, its row listed":             {"", "09162000", row("r1"), []string{"09"}, false, true, 0},
	} {
		t.Run(name, func(t *testing.T) {
			saying(t, c.area)
			f, g := &roadFake{fake: &fake{reg: roadRegister}, sits: c.sits, states: c.states}, &gemeindeFake{key: c.in}
			s := features.New(features.Repositories{Register: f, Roads: f, Locations: g}, features.Settings{Language: "en"}, func() time.Time { return now })
			a, err := s.RoadConditions(context.Background(), k, roads.AreaQuery{RadiusM: 1000})
			if err != nil {
				t.Fatal(err)
			}
			if got := statementsOf(a.Families); slices.Equal(got, []string{said}) != c.want || len(got) > 1 {
				t.Errorf("said %q", got)
			}
			if c.want && !slices.Contains(names(a.Families), "r1") {
				t.Errorf("not credited: %v", names(a.Families))
			}
			if g.calls != c.reads {
				t.Errorf("%d reads of the Gemeinde, want %d", g.calls, c.reads)
			}
		})
	}
}

func TestAPlacesGemeindeThatCannotBeReadFailsTheAnswer(t *testing.T) {
	saying(t, "09162000")
	f, g := &roadFake{fake: &fake{reg: roadRegister}, states: []string{"09"}}, &gemeindeFake{err: errStore}
	s := features.New(features.Repositories{Register: f, Roads: f, Locations: g}, features.Settings{Language: "en"}, func() time.Time { return now })
	if _, err := s.RoadConditions(context.Background(), key("consumer", roadsScope, "r1"), roads.AreaQuery{}); !errors.Is(err, errStore) {
		t.Errorf("%v", err)
	}
}

// TestALandOrARoadIsToldWhatASourceSaysBesideItsRow: neither asks for a
// place, so a source it only consulted says nothing.
func TestALandOrARoadIsToldWhatASourceSaysBesideItsRow(t *testing.T) {
	saying(t, "09162000")
	k := key("consumer", roadsScope, "r1", "r2")
	for _, listed := range []bool{true, false} {
		f := &roadFake{fake: &fake{reg: roadRegister}, road: roads.Road{Ref: "B2", Class: roads.ClassFederal}, states: []string{"09"}}
		if listed {
			f.sits = []roads.Situation{{Family: "r1"}}
		}
		s := features.New(features.Repositories{Register: f, Roads: f}, features.Settings{Language: "en"}, func() time.Time { return now })
		land, err := s.RoadConditions(context.Background(), k, roads.AreaQuery{State: "09"})
		if err != nil {
			t.Fatal(err)
		}
		road, err := s.MotorwayConditions(context.Background(), k, roads.CorridorQuery{Road: "B2", Limit: 5})
		if err != nil {
			t.Fatal(err)
		}
		for what, a := range map[string]features.Conditions{"land": land, "road": road} {
			if got := statementsOf(a.Families); (len(got) == 1) != listed {
				t.Errorf("%s, a row listed %v: said %q of %v", what, listed, got, names(a.Families))
			}
		}
	}
}

// TestARoadStatusRowsAuthorSaysItsStatement: a road status row that a relay
// passes on is its author's, and so is one of a strategy; a source the road
// status only asked says nothing.
func TestARoadStatusRowsAuthorSaysItsStatement(t *testing.T) {
	const relay = "roadworks_bayern"
	facts := func(own, more string) []byte {
		return []byte(`{` + more + `, "relayed": [{"id_pattern": "^r1", "credit": "r1"}], "statement": {"text": "` + own + `"}}`)
	}
	set, wrong := answers.NewSet([]answers.Registered{{Source: "r1", Answers: []byte(`{"statement": {"text": "` + said + `"}}`)},
		{Source: relay, Answers: facts("Das Land sagt es.", `"reads": ["road_status"]`)}, {Source: "routing_bayern", Answers: facts("Die Strategie sagt es.", `"strategy": true`)}})
	if len(wrong) > 0 {
		t.Fatal(wrong)
	}
	before := answers.Use(set)
	defer answers.Use(before)
	reg := []access.Terms{{Family: "r1", Domain: "roads", UseClasses: all, Version: "v1"}, {Family: relay, Domain: "roads", UseClasses: all, Version: "v1"},
		{Family: "routing_bayern", Domain: "roads", UseClasses: all, Version: "v1"}}
	planned := roads.RoadStatusPlannedRow{Family: relay, PublicationID: ptr("r1-7"), Road: ptr("A8"), LastSeenAt: now, Total: 1}
	for name, c := range map[string]struct {
		read roads.RoadStatusRead
		want []string
	}{
		"a situation's":  {roads.RoadStatusRead{Tick: now}, []string{said}},
		"a relayed row":  {roads.RoadStatusRead{Tick: now, Planned: []roads.RoadStatusPlannedRow{planned}}, []string{"Das Land sagt es.", said}},
		"nothing listed": {roads.RoadStatusRead{Tick: now}, nil},
		"a strategy's":   {roads.RoadStatusRead{Tick: now, Strategies: []roads.StrategyRow{{Family: "routing_bayern", PublicationID: "r1-8", Road: "A8", EventType: ptr("reroutingManagement"), NowInForce: true}}}, []string{said, "Die Strategie sagt es."}},
	} {
		f := &roadFake{fake: &fake{reg: reg}, road: roads.Road{Ref: "A8", Class: roads.ClassMotorway}, roadStatus: c.read}
		if name == "a situation's" {
			f.sits = []roads.Situation{{Family: "r1"}}
		}
		s := features.New(features.Repositories{Register: f, Roads: f}, features.Settings{Language: "en"}, func() time.Time { return now })
		a, err := s.MotorwayConditions(context.Background(), key("consumer", roadsScope, "r1", relay, "routing_bayern"), roads.CorridorQuery{Road: "A8", Limit: 5})
		if err != nil {
			t.Fatal(err)
		}
		got := statementsOf(a.Families)
		slices.Sort(got)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: said %q of %v, status %+v", name, got, names(a.Families), a.RoadStatus)
		}
	}
}

// halfCache holds the first text it is asked for alone.
type halfCache struct{ echoCache }

func (halfCache) Translations(_ context.Context, _, _ string, keys []string) (map[string]string, error) {
	return map[string]string{keys[0]: "Only half."}, nil
}

// TestAStatementIsToldInTheLanguageAsked is #563 C: by the translation of
// every other text, in German while there is none.
func TestAStatementIsToldInTheLanguageAsked(t *testing.T) {
	const german = "Die Angaben sind nicht vollständig."
	sayingText(t, german, "09162000")
	f := &roadFake{fake: &fake{reg: roadRegister}, sits: []roads.Situation{{Family: "r1"}}, states: []string{"01"}}
	ask := func(repos features.Repositories, lang string) string {
		t.Helper()
		repos.Register, repos.Roads = f, f
		s := features.New(repos, features.Settings{Language: "en"}, func() time.Time { return now })
		a, err := s.RoadConditions(features.WithMessageLanguage(context.Background(), lang), key("consumer", roadsScope, "r1"), roads.AreaQuery{})
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range a.Families[0].Notes {
			want := lang
			if strings.HasPrefix(n.Text, "Die Angaben") {
				want = "de"
			}
			if n.Kind == provenance.Statement && (n.Lang != want || n.Area != "09162000") {
				t.Errorf("asked in %s: %+v, want the language %s and the area", lang, n, want)
			}
		}
		return strings.Join(statementsOf(a.Families), "|")
	}
	held := features.Repositories{Translations: echoCache{}, TranslationFill: noFill{}}
	if got := ask(held, "tr"); got != "temporary traffic lights set up" {
		t.Errorf("held in Turkish: %q", got)
	}
	if got := ask(held, "de"); got != german {
		t.Errorf("in German: %q", got)
	}
	// Half of it is translated: the German words, never the unfinished text.
	const two = "Die Angaben sind nicht vollständig. Viele Straßen fehlen in dieser Liste."
	sayingText(t, two, "09162000")
	if got := ask(features.Repositories{Translations: halfCache{}, TranslationFill: noFill{}}, "tr"); got != two {
		t.Errorf("half held: %q", got)
	}
	sayingText(t, german, "09162000")
	if got := ask(features.Repositories{}, "tr"); got != german {
		t.Errorf("not held: %q", got)
	}
}

// TestASourcesListGivesWhatEachSays: the list of the sources states it with
// the source's other terms.
func TestASourcesListGivesWhatEachSays(t *testing.T) {
	saying(t, "09162000")
	f := &fake{reg: []access.Terms{{Family: "r1", Domain: "roads", UseClasses: all, Version: "v1"}}}
	_, a, err := service(f, nil).Sources(context.Background(), key("consumer", roadsScope, "r1"), "")
	if err != nil || !slices.Equal(statementsOf(a.Families), []string{said}) {
		t.Errorf("%v %v", a.Families, err)
	}
}
