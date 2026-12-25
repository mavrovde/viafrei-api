package features_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// kindsService answers by sources that state kinds of their own: one of the
// roads, one of another domain, and one each way held back.
func kindsService(t *testing.T, c *cityFake) *features.Service {
	t.Helper()
	reg := cityRegister()
	add := func(family, domain string, change func(*access.Terms)) {
		term := reg[0]
		term.Family, term.Domain = family, domain
		change(&term)
		reg = append(reg, term)
	}
	open := func(x *access.Terms) {
		x.Audience, x.UseClasses = access.AudiencePublic, []access.UseClass{"consumer", "non_commercial", "commercial"}
	}
	add("ranks", "roads", open)
	add("stands", "places", open)
	add("held", "roads", func(x *access.Terms) { open(x); x.HoldReason = "some_reason" })
	add("own", "roads", func(x *access.Terms) { open(x); x.Audience = access.AudienceOwn })
	add("consumer", "roads", func(x *access.Terms) { open(x); x.UseClasses = []access.UseClass{"consumer"} })
	add("elsewhere", "places", open)
	kind := func(word string) []byte {
		return []byte(`[{"kind": "` + word + `", "names": {"de": "Name ` + word + `"}}]`)
	}
	before := answers.Use(answerseed.Set(
		answers.Registered{Source: "ranks", Kinds: []byte(`[{"kind": "invented_rank", "names": {"de": "Stand", "en": "Rank", "uk": "Stoyanka"}, "radius_m": 300}, {"kind": "a_pump", "names": {"de": "Pumpe"}},
		  {"kind": "detour", "names": {"de": "Umleitung"}, "radius_m": 60}, {"kind": "street_parking", "names": {"de": "Parken"}}]`)},
		answers.Registered{Source: "stands", Kinds: []byte(`[{"kind": "invented_rank", "names": {"de": "Halteplatz", "fr": "Station"}, "radius_m": 700}]`)},
		answers.Registered{Source: "held", Kinds: kind("held_kind")}, answers.Registered{Source: "own", Kinds: kind("own_kind")},
		answers.Registered{Source: "consumer", Kinds: kind("consumer_kind")}, answers.Registered{Source: "elsewhere", Kinds: kind("not_in_the_plan")}))
	t.Cleanup(func() { answers.Use(before) })
	return features.New(features.Repositories{Register: &fake{reg: reg}, RoadContext: c}, features.Settings{Language: "de"}, func() time.Time { return cityClock })
}

var kindsKey = key("consumer", []access.Scope{"roads"}, "state", "bays", "ranks", "stands", "held", "own", "consumer")

func kindsQuery() roads.ContextQuery {
	return roads.ContextQuery{Limit: 5, Others: roads.ContextOthers{RadiusM: 500, Limit: 4, Max: 9}, Rules: []roads.ContextNearRule{{Kind: roads.ContextWorksDetour, RadiusM: 1500, OnePerName: true}}}
}

func rulesAsked(c *cityFake) string {
	out := ""
	for _, r := range c.gotNear.Rules {
		out += fmt.Sprintf("%s %v %d %t;", r.Kind, r.RadiusM, r.Limit, r.Nearest)
	}
	return out
}

// Beside the kinds with a rule, every kind an open source the key may read
// states is answered: in the largest radius stated, else the question's; a
// held source's, a restricted one's and one outside the key's plan are not,
// nor a kind another answer has the rule of.
func TestTheRoadContextAsksTheKindsItsSourcesState(t *testing.T) {
	req.Covers(t, "FR-ROAD-001", "SEC-030")
	c := &cityFake{}
	s := kindsService(t, c)
	if _, err := s.RoadContext(context.Background(), kindsKey, kindsQuery()); err != nil {
		t.Fatal(err)
	}
	if got := rulesAsked(c); got != "detour 1500 0 false;a_pump 500 4 true;invented_rank 700 4 true;" {
		t.Errorf("rules %s", got)
	}
	if got := c.gotFams["context"]; !slices.Contains(got, "stands") || !slices.Contains(got, "ranks") || slices.Contains(got, "held") || slices.Contains(got, "elsewhere") {
		t.Errorf("families %v", got)
	}
	// Asked by name: a held kind is told apart from no other unknown word.
	q := kindsQuery()
	q.Rules = nil
	q.Kinds = []string{"held_kind", "own_kind", "consumer_kind", "not_in_the_plan", "street_parking", "no such word", "invented_rank"}
	a, err := s.RoadContext(context.Background(), kindsKey, q)
	if err != nil || rulesAsked(c) != "invented_rank 700 4 true;" || !slices.Equal(a.Unknown, q.Kinds[:6]) {
		t.Errorf("asked %s, unknown %q, %v", rulesAsked(c), a.Unknown, err)
	}
}

// One answer reads so many kinds and says which it left out: those of the
// source ranked best stay, then those of the smallest radius; a kind asked by
// name takes its place before every other, and is never called unknown.
func TestTheRoadContextReadsSoManyKinds(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	reg := cityRegister()[:1]
	reg[0].Audience, reg[0].UseClasses = access.AudiencePublic, []access.UseClass{"consumer", "non_commercial", "commercial"}
	best := reg[0]
	best.Family = "best"
	kinds := func(s string) []byte { return []byte("[" + s + "]") }
	before := answers.Use(answerseed.Set(
		answers.Registered{Source: "state", Kinds: kinds(`{"kind": "a_wide", "names": {"de": "x"}, "radius_m": 5000}, {"kind": "b_default", "names": {"de": "x"}}, {"kind": "c_near", "names": {"de": "x"}, "radius_m": 100}`)},
		answers.Registered{Source: "best", Answers: []byte(`{"rank": 1}`), Kinds: kinds(`{"kind": "z_best", "names": {"de": "x"}, "radius_m": 9000}, {"kind": "a_wide", "names": {"de": "x"}, "radius_m": 200}`)}))
	t.Cleanup(func() { answers.Use(before) })
	c := &cityFake{}
	s := features.New(features.Repositories{Register: &fake{reg: append(reg, best)}, RoadContext: c}, features.Settings{Language: "de"}, func() time.Time { return cityClock })
	for _, x := range []struct {
		most  int
		kinds []string
		asked string
		left  []string
	}{
		{4, nil, "a_wide 5000 4 true;b_default 500 4 true;c_near 100 4 true;z_best 9000 4 true;", nil},
		{3, nil, "a_wide 5000 4 true;c_near 100 4 true;z_best 9000 4 true;", []string{"b_default"}},
		{1, nil, "a_wide 5000 4 true;", []string{"b_default", "c_near", "z_best"}},
		{1, []string{"b_default"}, "b_default 500 4 true;", nil},
		{1, []string{"b_default", "c_near"}, "c_near 100 4 true;", []string{"b_default"}},
	} {
		a, err := s.RoadContext(context.Background(), key("consumer", []access.Scope{"roads"}, "state", "best"), roads.ContextQuery{Limit: 5, Kinds: x.kinds, Others: roads.ContextOthers{RadiusM: 500, Limit: 4, Max: x.most}})
		if err != nil || rulesAsked(c) != x.asked || !slices.Equal(a.LeftOut, x.left) || len(a.Unknown) != 0 {
			t.Errorf("%d of %v: asked %s, left %q, unknown %q, %v", x.most, x.kinds, rulesAsked(c), a.LeftOut, a.Unknown, err)
		}
	}
}

// A kind is called as the source of its nearest entry names it in the
// language asked, else as another of its entries' sources does, else in the
// language of the answer's own texts, else in German; one no source of its entries names has no name.
func TestAKindIsCalledAsItsSourcesNameIt(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	entry := func(kind, family string) roads.ContextEntry {
		return roads.ContextEntry{Kind: kind, Family: family, Total: 1}
	}
	c := &cityFake{near: roads.ContextNear{Rows: []roads.ContextEntry{entry("detour", "ranks"), entry("winter_service", "state"), entry("a_pump", "ranks"),
		entry("invented_rank", "stands"), entry("invented_rank", "ranks")}}}
	s := kindsService(t, c)
	const german = "detour=Umleitung/de winter_service=none a_pump=Pumpe/de invented_rank="
	for lang, want := range map[string]string{"": "Halteplatz/de ", "de": "Halteplatz/de ", "uk": "Stoyanka/uk ", "fr": "Station/fr ", "en": "Rank/en ", "pl": "Rank/en "} {
		ctx := context.Background()
		if lang != "" {
			ctx = features.WithMessageLanguage(features.WithLanguage(ctx, features.AnswerLanguageOf(lang)), lang)
		}
		a, err := s.RoadContext(ctx, kindsKey, kindsQuery())
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, g := range a.Groups {
			name := "none"
			if g.Name != nil {
				name = *g.Name + "/" + *g.Language
			}
			got += g.Kind + "=" + name + " "
		}
		if got != german+want {
			t.Errorf("%q: %s, want %s", lang, got, german+want)
		}
		if a.Groups[0].RadiusM != 1500 || a.Groups[3].RadiusM != 700 {
			t.Errorf("radii %+v", a.Groups)
		}
	}
}

// A kind people travel farther for has a radius of its own where its source
// states none, and a question that names the radius sets every one.
func TestTheRadiusOfAKindItsSourceStatesNoneFor(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	c := &cityFake{}
	s := kindsService(t, c)
	q := kindsQuery()
	q.Rules, q.Others.Radii = nil, map[string]int{"a_pump": 9000, "invented_rank": 9000}
	if _, err := s.RoadContext(context.Background(), kindsKey, q); err != nil || rulesAsked(c) != "a_pump 9000 4 true;invented_rank 700 4 true;" {
		t.Errorf("rules %s, %v", rulesAsked(c), err)
	}
	q.Others.Within = 2000
	if _, err := s.RoadContext(context.Background(), kindsKey, q); err != nil || rulesAsked(c) != "a_pump 2000 4 true;invented_rank 2000 4 true;" {
		t.Errorf("rules %s, %v", rulesAsked(c), err)
	}
}

// cityLists are three sources of the lists a city publishes: motorhome places
// and bicycle stands, taxi ranks, and one the parking domain does not hold.
func cityLists(t *testing.T) []access.Terms {
	t.Helper()
	before := answers.Use(answerseed.Set(
		answers.Registered{Source: "p1", Kinds: []byte(`[{"kind": "motorhome_parking", "names": {"de": "Wohnmobilplatz", "en": "Motorhome place"}}]`)},
		answers.Registered{Source: "r1", Kinds: []byte(`[{"kind": "bike_parking", "names": {"de": "Fahrradständer"}, "radius_m": 250}, {"kind": "taxi_rank", "names": {"de": "Taxistand"}}]`)}))
	t.Cleanup(func() { answers.Use(before) })
	reg := slices.Clone(nbRegister)
	for i := range reg {
		if reg[i].Family == "p1" || reg[i].Family == "r1" {
			reg[i].Audience, reg[i].UseClasses = access.AudiencePublic, []access.UseClass{"consumer", "non_commercial", "commercial"}
		}
	}
	return reg
}

var listSettings = features.Settings{Language: "en", PartDeadline: time.Second, ContextOthers: roads.ContextOthers{RadiusM: 500, Limit: 5, Max: 32, Radii: map[string]int{roads.ContextMotorhome: 10000}}}

// The parking answer names the motorhome places and the bicycle stands beside
// the coach places, whatever scope their source is registered under, each by
// its source's word; no other kind.
func TestTheParkingAnswerNamesTheCitysOwnLists(t *testing.T) {
	req.Covers(t, "FR-PARK-002", "SEC-030")
	f := &fake{reg: cityLists(t), around: parking.AroundRead{Context: []parking.ContextRow{{Kind: "motorhome_parking", Family: "p1", ID: "m"}, {Kind: "bike_parking", Family: "r1", ID: "b"}, {Kind: "coach_parking", Family: "p1", ID: "c"}}}}
	s := features.New(features.Repositories{Register: f, Parking: f}, listSettings, func() time.Time { return now })
	a, err := s.Parking(context.Background(), key("commercial", allScopes, "p1", "r1"), parking.Query{RadiusM: 1000, Limit: 3, Around: true})
	if err != nil || a.Around == nil || f.gotAround == nil {
		t.Fatalf("%+v %v", a, err)
	}
	want := []parking.ContextRule{{Kind: "bike_parking", RadiusM: 250, Limit: 3}, {Kind: "motorhome_parking", RadiusM: 10000, Limit: 3}}
	if !slices.Equal(f.gotAround.ContextOthers, want) || !slices.Equal(f.gotAround.ContextFamilies, []string{"p1", "r1"}) {
		t.Errorf("asked %+v of %v", f.gotAround.ContextOthers, f.gotAround.ContextFamilies)
	}
	c := a.Around.Context
	if *c[0].KindName != "Motorhome place" || *c[0].KindLanguage != "en" || *c[1].KindName != "Fahrradständer" || *c[1].KindLanguage != "de" || c[2].KindName != nil || c[2].KindLanguage != nil {
		t.Errorf("named %+v", c)
	}
	if got := names(a.Families); !slices.Contains(got, "r1") {
		t.Errorf("credited %v", got)
	}
}

// What is around answers the kinds of the cities' lists it is asked for, each
// in a block of its own within the radius asked: one no source answered here
// has is said to be so, and a key without the roads scope is refused the part.
func TestNearbyAnswersTheCitysOwnLists(t *testing.T) {
	req.Covers(t, "FR-PLACE-001", "SEC-030")
	c := &cityFake{near: roads.ContextNear{Rows: []roads.ContextEntry{{Kind: "taxi_rank", Family: "r1", ID: "t", Total: 6}}}}
	s := features.New(features.Repositories{Register: &fake{reg: cityLists(t)}, RoadContext: c}, listSettings, func() time.Time { return now })
	a, err := s.Nearby(context.Background(), key("commercial", nbAll, "p1", "r1"), nbQuery("taxi", "mobility_station", "bike_parking"))
	if err != nil || len(a.CityPlaces) != 3 || len(a.Parts) != 1 || a.Parts[0].Part != "city_places" || a.Parts[0].Status != features.StatusOK {
		t.Fatalf("%+v %v", a, err)
	}
	taxi, station, bikes := a.CityPlaces[0], a.CityPlaces[1], a.CityPlaces[2]
	if !taxi.Known || taxi.Total != 6 || *taxi.Name != "Taxistand" || taxi.RadiusM != 5000 || station.Known || station.Total != 0 || station.RadiusM != 5000 || !bikes.Known || bikes.Total != 0 || bikes.Category != "bike_parking" {
		t.Errorf("blocks %+v", a.CityPlaces)
	}
	if got := rulesAsked(c); got != "bike_parking 5000 3 true;taxi_rank 5000 3 true;" || c.gotNear.CameraM != 0 {
		t.Errorf("asked %s", got)
	}
	if got := names(a.Meta.Families); !slices.Equal(got, []string{"r1"}) {
		t.Errorf("credited %v", got)
	}
	if a, err = s.Nearby(context.Background(), key("commercial", []access.Scope{"places"}, "p1", "r1"), nbQuery("taxi")); !errors.Is(err, features.ErrNoPart) || a.Parts[0].Status != features.StatusNotPermitted {
		t.Errorf("without the scope: %+v %v", a.Parts, err)
	}
	c.err = map[string]error{"context": errStore}
	if a, err = s.Nearby(context.Background(), key("commercial", nbAll, "p1", "r1"), nbQuery("taxi")); !errors.Is(err, features.ErrNoPart) || a.CityPlaces != nil {
		t.Errorf("a failed read: %+v %v", a, err)
	}
}
