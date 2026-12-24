package features_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

// TestEveryLiftAnswerTranslatesWhereItIs (#551 A, C): a station's facilities,
// a list of stops' and a station page give where a lift is in the language
// asked once the source that lists it permits it, whichever source tells its
// state; and not where the source asks that its words are not shown.
func TestEveryLiftAnswerTranslatesWhereItIs(t *testing.T) {
	settings := features.Settings{Language: "en", AlertsRead: 12, PageLiftLimit: 9, PageBoardLimit: 9}
	const where = "Aufzug zum Wertstoff"
	for _, c := range []struct {
		name  string
		facts []answers.Registered
		want  bool
	}{
		{"silent", []answers.Registered{{Source: "a1"}}, false},
		{"permits", []answers.Registered{{Source: "a1", MayTranslate: true}}, true},
		{"by number", []answers.Registered{{Source: "a1", MayTranslate: true, Answers: []byte(`{"units": "number"}`)}}, false},
	} {
		before := answers.Use(answerseed.Set(c.facts...))
		page := pageFake()
		page.fake = &fake{}
		page.reg = trRegister
		page.facilities[0].Position = ptr(where)
		s := features.New(features.Repositories{Register: page, Transit: page, Translations: echoCache{}, TranslationFill: noFill{}}, settings, func() time.Time { return now })
		for _, lang := range []string{"en", "de"} {
			ctx := features.WithMessageLanguage(context.Background(), lang)
			p, err := s.StationPage(ctx, pageKey, features.StationPageQuery{StationID: "8000001"})
			if err != nil || len(p.Lifts) == 0 {
				t.Fatalf("%+v %v", p.Lifts, err)
			}
			one, err := s.Facilities(ctx, pageKey, transit.FacilityQuery{StationID: "1:s", Limit: 5})
			if err != nil || len(one.Items) == 0 {
				t.Fatalf("%+v %v", one, err)
			}
			many, err := s.StopFacilities(ctx, pageKey, []string{"1:none", "1:s"}, 5)
			if err != nil || len(many) != 2 || many[1] == nil {
				t.Fatalf("%+v %v", many, err)
			}
			for what, f := range map[string]transit.Facility{"page": p.Lifts[0], "station": one.Items[0], "stops": many[1].Items[0]} {
				if r := f.PositionTranslation; (r != nil) != (c.want && lang == "en") || r != nil && r.State != translation.Done || *f.Position != where {
					t.Errorf("%s, %s in %s: %+v", c.name, what, lang, r)
				}
			}
		}
		answers.Use(before)
	}
	if f := (transit.Facility{Family: "state", Listing: "list"}); f.ListedBy() != "list" {
		t.Errorf("listed by %q", f.ListedBy())
	}
}

// TestEachStopsLiftsCreditTheirTranslation (LIC-003): a list of stops is one
// read of the cache, and each stop's own answer credits its source with the
// line that says the text was translated.
func TestEachStopsLiftsCreditTheirTranslation(t *testing.T) {
	before := answers.Use(answerseed.Set(answers.Registered{Source: "a1", MayTranslate: true, Answers: []byte(`{"states_change": true}`)}))
	t.Cleanup(func() { answers.Use(before) })
	page := pageFake()
	page.fake = &fake{texts: map[string]string{"a1": "own"}, notes: map[string][]provenance.Note{"a1": {{Kind: provenance.TranslatedCredit, Text: "own, translated"}}}}
	page.reg = trRegister
	page.facilities[0].Position = ptr("Aufzug zum Wertstoff")
	s := features.New(features.Repositories{Register: page, Transit: page, Translations: echoCache{}, TranslationFill: noFill{}}, features.Settings{Language: "en"}, func() time.Time { return now })
	for lang, want := range map[string]string{"tr": "own, translated", "de": "own"} {
		a, err := s.StopFacilities(features.WithMessageLanguage(context.Background(), lang), pageKey, []string{"1:s", "1:t"}, 5)
		if err != nil || len(a) != 2 {
			t.Fatalf("%+v %v", a, err)
		}
		for i, x := range a {
			if !slices.ContainsFunc(x.Families, func(f provenance.Family) bool { return f.Source.Family == "a1" && f.Source.AttributionText == want }) {
				t.Errorf("%s, stop %d credits %+v", lang, i, x.Families)
			}
		}
	}
}
