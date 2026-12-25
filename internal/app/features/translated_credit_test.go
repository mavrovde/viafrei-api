package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/app/translate"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// echoCache holds a translation of every sentence asked.
type echoCache struct{}

func (echoCache) Translations(_ context.Context, _, _ string, keys []string) (map[string]string, error) {
	out := map[string]string{}
	for _, k := range keys {
		out[k] = "temporary traffic lights set up"
	}
	return out, nil
}

func (echoCache) StreetsNear(context.Context, []string, []geo.Point, float64) (map[string]string, error) {
	return map[string]string{}, nil
}

func (echoCache) NewMessages(context.Context, []string, time.Time, time.Time, int) ([]roads.Situation, error) {
	return nil, nil
}

// noFill takes no sentence: the cache holds every one.
type noFill struct{}

func (noFill) Enqueue(translation.Job) (r translate.Result) { return r }

func (noFill) Touch(string, string, []string) {}

func (noFill) Early([]string, []translation.Job) {}
func (noFill) Renew(translation.Job)             {}

// A road answer that shows a translated text of a source under DL-DE BY 2.0
// credits it with the line that says so; the German answer keeps the
// source's own line, and without such a line the text stays German.
func TestARoadAnswerCreditsATranslatedText(t *testing.T) {
	req.Covers(t, "LIC-003")
	const family, own, changed = "norderstedt-baustellen", "own line", "own line, data changed: text machine-translated"
	reg := append(slices.Clone(roadRegister), access.Terms{Family: family, Domain: "roads", UseClasses: all, Version: "v1"})
	ask := func(lang string, notes ...provenance.Note) (string, *translation.Result) {
		t.Helper()
		words := "Aufbau einer Behelfsampel."
		f := &roadFake{fake: &fake{reg: reg, texts: map[string]string{family: own}, notes: map[string][]provenance.Note{family: notes}},
			sits: []roads.Situation{{ID: "roadworks:" + family + ":1", Family: family, Description: &words, Note: roads.SituationNote{At: &geo.Point{Lat: 53.7, Lon: 10}}}}}
		s := features.New(features.Repositories{Register: f, Roads: f, Translations: echoCache{}, TranslationFill: noFill{}},
			features.Settings{Language: "en", StreetReads: 2, StreetNearM: 150}, func() time.Time { return now })
		c, err := s.RoadConditions(features.WithMessageLanguage(context.Background(), lang), key("consumer", roadsScope, family), roads.AreaQuery{RadiusM: 900})
		if err != nil || len(c.Items) != 1 || len(c.Families) != 1 {
			t.Fatalf("%+v, %v", c, err)
		}
		one, err := s.RoadSituation(features.WithMessageLanguage(context.Background(), lang), key("consumer", roadsScope, family), c.Items[0].ID)
		if err != nil || len(one.Families) != 1 || one.Families[0].Source.AttributionText != c.Families[0].Source.AttributionText || (one.Items[0].Translation == nil) != (c.Items[0].Translation == nil) {
			t.Errorf("the situation alone answers otherwise: %+v, %v", one, err)
		}
		return c.Families[0].Source.AttributionText, c.Items[0].Translation
	}
	line := provenance.Note{Kind: provenance.TranslatedCredit, Text: changed}
	if credit, tr := ask("en", line); credit != changed || tr == nil || tr.State != translation.Done {
		t.Errorf("translated: credit %q, %+v", credit, tr)
	}
	if credit, tr := ask("de", line); credit != own || tr != nil {
		t.Errorf("German: credit %q, %+v", credit, tr)
	}
	if credit, tr := ask("en"); credit != own || tr != nil {
		t.Errorf("no line: credit %q, %+v", credit, tr)
	}
}

// A road's answer, whose credits are read anew for its road status, keeps the
// line that says a text was translated (#105 B3).
func TestARoadsStatusKeepsTheCreditOfATranslatedText(t *testing.T) {
	req.Covers(t, "LIC-003")
	const family, changed = "norderstedt-baustellen", "own line, data changed: text machine-translated"
	words := "Aufbau einer Behelfsampel."
	f := &roadFake{fake: &fake{reg: []access.Terms{{Family: family, Domain: "roads", UseClasses: all, Version: "v1"}, {Family: roads.MotorwayFamily, Domain: "roads", UseClasses: all, Version: "v1"}},
		texts: map[string]string{family: "own line"}, notes: map[string][]provenance.Note{family: {{Kind: provenance.TranslatedCredit, Text: changed}}}},
		road: roads.Road{Ref: "A7", Class: roads.ClassMotorway},
		sits: []roads.Situation{{ID: "roadworks:" + family + ":1", Family: family, Description: &words, Note: roads.SituationNote{At: &geo.Point{Lat: 53.7, Lon: 10}}}}}
	s := features.New(features.Repositories{Register: f, Roads: f, Translations: echoCache{}, TranslationFill: noFill{}},
		features.Settings{Language: "en", StreetReads: 2, StreetNearM: 150}, func() time.Time { return now })
	c, err := s.MotorwayConditions(features.WithMessageLanguage(context.Background(), "en"), key("consumer", roadsScope, family, roads.MotorwayFamily), roads.CorridorQuery{Road: "A7", Limit: 5})
	if err != nil || c.RoadStatus == nil || len(c.Items) != 1 || c.Items[0].Translation == nil {
		t.Fatalf("%+v, %v", c, err)
	}
	if !slices.ContainsFunc(c.Families, func(v provenance.Family) bool {
		return v.Source.Family == family && v.Source.AttributionText == changed
	}) {
		t.Errorf("credited %+v", c.Families)
	}
}

func (noFill) Mark() uint64 { return 0 }

func (noFill) Landed(uint64, string, []string) bool { return false }

// The cards' texts come with the credits a translation changed, and with none
// where every text stays German for want of one; credits that cannot be read
// fail the answer.
func TestTheCardsTextsStateWhichCreditsChanged(t *testing.T) {
	const family, own, changed = "norderstedt-baustellen", "own line", "own line, data changed: text machine-translated"
	ctx := features.WithMessageLanguage(context.Background(), "en")
	asks := []features.CardText{{Text: "Aufbau einer Behelfsampel.", By: []string{family}}, {Text: "Aufbau einer Baustelle.", By: []string{family}}}
	for _, notes := range [][]provenance.Note{{{Kind: provenance.TranslatedCredit, Text: changed}}, nil} {
		f := &fake{reg: roadRegister, texts: map[string]string{family: own}, notes: map[string][]provenance.Note{family: notes}}
		s := features.New(features.Repositories{Register: f, Translations: echoCache{}, TranslationFill: noFill{}}, features.Settings{Language: "en"}, func() time.Time { return now })
		got, credits, err := s.CardTexts(ctx, asks)
		if err != nil || len(got) != 2 || (got[0] != nil) != (notes != nil) || (got[1] != nil) != (notes != nil) || len(credits) != len(notes) || notes != nil && credits[0].Source.AttributionText != changed {
			t.Errorf("%+v %+v %v", got, credits, err)
		}
		f.provErr = errStore
		if _, _, err := s.CardTexts(ctx, asks); !errors.Is(err, errStore) {
			t.Errorf("the credits failed: %v", err)
		}
	}
}

// What a source says of a coach place or a bay beside the parking list is
// translated as the road context's words are, and credited so.
func TestTheParkingContextIsTranslatedAndCredited(t *testing.T) {
	req.Covers(t, "LIC-003", "FR-PARK-002")
	const family, changed = "norderstedt-baustellen", "own line, data changed: text machine-translated"
	words := "Aufbau einer Behelfsampel."
	f := &fake{reg: []access.Terms{{Family: family, Domain: "parking", UseClasses: all, Version: "v1"}}, texts: map[string]string{family: "own line"},
		notes:  map[string][]provenance.Note{family: {{Kind: provenance.TranslatedCredit, Text: changed}}},
		around: parking.AroundRead{Context: []parking.ContextRow{{Kind: "coach_parking", Family: family, ID: "c", Detail: &words}}}}
	s := features.New(features.Repositories{Register: f, Parking: f, Translations: echoCache{}, TranslationFill: noFill{}}, features.Settings{Language: "en"}, func() time.Time { return now })
	a, err := s.Parking(features.WithMessageLanguage(context.Background(), "en"), key("consumer", allScopes, family), parking.Query{RadiusM: 1000, Limit: 3, Around: true})
	if err != nil || a.Around == nil || len(a.Around.Context) != 1 || len(a.Families) != 1 {
		t.Fatalf("%+v, %v", a, err)
	}
	if tr := a.Around.Context[0].DetailTranslation; tr == nil || tr.State != translation.Done || a.Families[0].Source.AttributionText != changed {
		t.Errorf("%+v credited %+v", tr, a.Families)
	}
}
