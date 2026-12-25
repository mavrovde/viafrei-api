package httpapi_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// Each text of an answer states its own translation, and one without says
// nothing of it (#551 A).
func TestEveryTextStatesItsTranslation(t *testing.T) {
	told := func(text string) *translation.Result {
		return &translation.Result{State: translation.Done, Lang: "en", Text: text}
	}
	f := everyAnswer()
	f.timeline = features.TimelineAnswer{Timeline: roads.Timeline{Road: "A3", Day: "2026-03-29", Hours: []roads.TimelineHour{{Start: fixedNow, Reached: true, Observed: true, Jams: 1,
		Items: []roads.TimelineJam{{Headline: "Stau", Subtitle: sp("in Richtung Bonn"), HeadlineTranslation: told("headline of a jam"), SubtitleTranslation: told("towards Bonn")}}}}}}
	f.risk = riskAnswer()
	w := &f.risk.Items[1]
	w.EventTranslation, w.HeadlineTranslation, w.DescriptionTranslation, w.InstructionTranslation = told("an event"), told("a headline"), told("a description"), told("an instruction")
	f.mapWeather = mapWeatherAnswer()
	f.mapWeather.Districts[0].EventTranslations = []*translation.Result{nil, told("slippery")}
	f.facilities = features.StationFacilities{Station: transit.Station{ID: "sp-1", Name: "Köln Hbf"}, Answer: features.Answer[transit.Facility]{At: fixedNow, Families: []provenance.Family{transitFamily},
		Items: []transit.Facility{{ID: "e1", Kind: "elevator", State: "inactive", Family: "src-alpha-transit", StateExplanation: sp("in Wartung"), StateExplanationTranslation: told("under maintenance")}}}}
	f.mwAlong = features.AlongAnswer{Road: "A7", Messages: &roads.Messages{Outcome: roads.OutcomeOK, Detours: []roads.Detour{{Family: "detours_nrw", Title: "Umleitung", Via: sp("zwischen A7 und B10"), ViaTranslation: told("between A7 and B10")}}}}
	h := featureHandler(t, config.Defaults(), f, nil)
	for path, want := range map[string]map[string]string{
		"/v1/motorways/A3/timeline":             {"headlineTranslation": "headline of a jam", "subtitleTranslation": "towards Bonn"},
		"/v1/weather-risk?at=52.52,13.405":      {"eventTranslation": "an event", "headlineTranslation": "a headline", "descriptionTranslation": "a description", "instructionTranslation": "an instruction"},
		"/v1/map/layers/weather-districts":      {`eventTranslations":[{"original":"GLÄTTE","translation`: "slippery"},
		"/v1/stations/sp-1/facilities":          {"stateExplanationTranslation": "under maintenance"},
		"/v1/motorways/A7/along?needs=messages": {"viaTranslation": "between A7 and B10"},
	} {
		w := do(t, h, http.MethodGet, path, bearer)
		body := w.Body.String()
		for field, text := range want {
			_, after, found := strings.Cut(body, `"`+field+`":{"state":"done"`)
			if object, _, _ := strings.Cut(after, "}"); w.Code != http.StatusOK || !found || !strings.Contains(object, `"text":"`+text+`"`) || strings.Count(body, `"`+field+`"`) != 1 {
				t.Errorf("%s: %s is not told once as %q: %s", path, field, text, body)
			}
		}
	}
}
