package features_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/app/translate"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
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

// noFill takes no sentence: the cache holds every one.
type noFill struct{}

func (noFill) Enqueue(translation.Job) (r translate.Result) { return r }

func (noFill) Touch(string, string, []string) {}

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
