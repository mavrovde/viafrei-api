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
		Notes: []provenance.Note{{Kind: provenance.Statement, Text: "Few entries outside the centre."}, {Kind: provenance.Condition, Text: "Show the name."}}}}
	body := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/road-conditions?at=48.1,11.6", bearer).Body.String()
	for _, want := range []string{`"condition":["Show the name.","Few entries outside the centre."]`, `"city":{"condition":["Show the name.","Few entries outside the centre."]`} {
		if !strings.Contains(body, want) {
			t.Errorf("no %s in %s", want, body)
		}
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
