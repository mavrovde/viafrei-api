package features_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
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
