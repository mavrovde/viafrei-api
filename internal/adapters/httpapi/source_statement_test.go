package httpapi_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// TestWhatASourceSaysOfItsDataStandsWithItsConditions (#563): after the
// licence's conditions, in the answer's notes and in the source's own, also
// where the answer lists nothing.
func TestWhatASourceSaysOfItsDataStandsWithItsConditions(t *testing.T) {
	f := everyAnswer()
	f.conditions.Items = nil
	f.conditions.Families = []provenance.Family{{NeverStale: true, Source: access.Source{Family: "city", Licence: "x", LicenceURL: "https://example.org/x", AttributionText: "© city"},
		Notes: []provenance.Note{{Kind: provenance.Statement, Text: "Few entries outside the centre.", Lang: "en", Area: "01002000"}, {Kind: provenance.Condition, Text: "Show the name."}}}}
	body := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/road-conditions?at=48.1,11.6", bearer).Body.String()
	for _, want := range []string{`"statements":[{"family":"city","text":"Few entries outside the centre.","textLanguage":"en","area":"01002000"}]`, `"condition":["Show the name.","Few entries outside the centre."]`, `"city":{"condition":["Show the name.","Few entries outside the centre."]`} {
		if !strings.Contains(body, want) {
			t.Errorf("no %s in %s", want, body)
		}
	}
	f.conditions.Families[0].Notes = []provenance.Note{{Kind: provenance.Statement, Text: "Wenige Meldungen.", Lang: "de"}}
	if body = do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/road-conditions?at=48.1,11.7", bearer).Body.String(); !strings.Contains(body, `"textLanguage":"de","area":null}]`) {
		t.Errorf("a statement of no area: %s", body)
	}
	f.conditions.Families[0].Notes = []provenance.Note{{Kind: provenance.Condition, Text: "Show the name."}}
	if body = do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/road-conditions?at=48.1,11.8", bearer).Body.String(); strings.Contains(body, `"statements"`) {
		t.Errorf("a condition of the licence is no statement: %s", body)
	}
}

// TestTheSourcesStateWhatEachSaysOfItsData: in its own German words.
func TestTheSourcesStateWhatEachSaysOfItsData(t *testing.T) {
	set, wrong := answers.NewSet([]answers.Registered{{Source: "city", Answers: []byte(`{"statement": {"text": "Nur in der Innenstadt."}}`)}})
	if len(wrong) > 0 {
		t.Fatal(wrong)
	}
	before := answers.Use(set)
	defer answers.Use(before)
	f := everyAnswer()
	f.sources = []features.ListedSource{{Shown: true, Family: provenance.Family{NeverStale: true, Source: access.Source{Family: "city", Licence: "x", LicenceURL: "https://example.org/x"}}}}
	f.sourcesMeta = features.Answer[struct{}]{At: fixedNow}
	body := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/sources", bearer).Body.String()
	if want := `"conditions":[{"kind":"verbatim_note","text":"Nur in der Innenstadt.","textLanguage":"de","url":null}]`; !strings.Contains(body, want) {
		t.Errorf("no %s in %s", want, body)
	}
}
