package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// said is a finished machine translation as an answer gives it, and inBody
// its text in the JSON field.
func said(text string) *translation.Result {
	return &translation.Result{State: translation.Done, Lang: "tr", Text: text, Machine: true, Terms: []string{}}
}

func inBody(t *testing.T, f *fakeFeatures, target string, fields map[string]string) {
	t.Helper()
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, target, bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", target, w.Code, w.Body)
	}
	for field, text := range fields {
		at := strings.Index(w.Body.String(), `"`+field+`":{`)
		if at < 0 || !strings.Contains(w.Body.String()[at:min(at+300, w.Body.Len())], `"text":"`+text+`"`) {
			t.Errorf("%s: no %s %q in %s", target, field, text, w.Body)
		}
	}
}

// TestARoadworksTitleIsAnsweredTranslated: beside the published headline.
func TestARoadworksTitleIsAnsweredTranslated(t *testing.T) {
	f := everyAnswer()
	f.conditions.Items[1].TitleTranslation = said("kanal")
	inBody(t, f, "/v1/road-conditions?at=52.52,13.405&lang=tr", map[string]string{"titleTranslation": "kanal"})
}

// TestWhereALiftIsIsAnsweredTranslated: at a station, with
// the family whose words they are where it is not the one of its state.
func TestWhereALiftIsIsAnsweredTranslated(t *testing.T) {
	f := everyAnswer()
	where := "Gleis 1"
	f.facilities.Items = []transit.Facility{{ID: "e1", Kind: "elevator", State: "active", Position: &where, PositionTranslation: said("ray bir"), Family: "src-state", Listing: "src-list"}}
	inBody(t, f, "/v1/stations/sp-1/facilities?lang=tr", map[string]string{"positionTranslation": "ray bir"})
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/stations/sp-1/facilities", bearer)
	if strings.Count(w.Body.String(), `"positionSourceFamily":"src-list"`) != 1 {
		t.Errorf("%s", w.Body)
	}
}

// TestGermanyNowIsAnsweredTranslated: a report's words, line and place, and
// a jam's message.
func TestGermanyNowIsAnsweredTranslated(t *testing.T) {
	f := everyAnswer()
	words := "Stau"
	seen := now.Seen{At: fixedNow, StaleAfter: time.Minute}
	f.objects.now = features.NowAnswer{Meta: features.Answer[struct{}]{At: fixedNow}, Tiles: []features.NowTile{
		{Topic: now.Reports, Outcome: now.OutcomeOK, Cadence: time.Minute, Seen: seen, Sources: []string{}, Missing: []string{}, Reports: &now.ReportsFigures{Items: []now.Report{
			{Rank: 1, Kind: "jam", What: &words, WhatTranslation: said("ne"), WhereRaw: &words, WhereTranslation: said("nerede"), Seen: seen, Also: []string{},
				Place: now.Place{Kind: now.PlaceNote, Text: &words, TextTranslation: said("yer"), ExitSlugs: []*string{}}}}}},
		{Topic: now.Jams, Outcome: now.OutcomeOK, Cadence: time.Minute, Seen: seen, Sources: []string{}, Missing: []string{}, Jams: &now.JamsFigures{Current: true, Longest: []now.JamShown{
			{City: "berlin", Line: now.JamLine{Police: true, Roads: []string{}, Where: words, Text: &words, TextTranslation: said("yer")}}}}},
	}}
	inBody(t, f, "/v1/germany/now?needs=reports&lang=tr", map[string]string{"whatTranslation": "ne", "whereRawTranslation": "nerede", "textTranslation": "yer"})
	inBody(t, f, "/v1/germany/now?needs=jams&lang=tr", map[string]string{"textTranslation": "yer"})
}

// TestABaysHoursAreAnsweredTranslated: when a bay is reserved.
func TestABaysHoursAreAnsweredTranslated(t *testing.T) {
	f := everyAnswer()
	when, two := "durchgehend", 2
	f.bays.Items = []parking.Bay{{ID: "b", Kind: "disabled", Family: "src", Spaces: &two, ReservedWhen: &when, ReservedWhenTranslation: said("her zaman")}}
	inBody(t, f, "/v1/parking-bays?at=52.52,13.405&lang=tr", map[string]string{"reservedWhenTranslation": "her zaman"})
}

// TestALorryRulesTextsAreAnsweredTranslated: in the list, around a place and
// along a motorway: the publisher's text, the days, and a sign in words.
func TestALorryRulesTextsAreAnsweredTranslated(t *testing.T) {
	f := everyAnswer()
	texts := roads.LorryTexts{PublishedTextTranslation: said("metin"), DaysTranslation: said("Pzt"), Signs: []roads.LorrySign{{As: "zz:x", Text: "x", Translation: said("serbest")}, {As: "zz:y", Text: "y"}}}
	f.lorry = features.LorryAnswer{Rules: []roads.LorryRule{{ID: "1", Layer: "restriction", Family: "rd", LorryTexts: texts}}}
	inBody(t, f, "/v1/lorry-rules?vehicle=lorry&at=51.2,6.98&lang=tr", map[string]string{"publishedTextTranslation": "metin", "daysTranslation": "Pzt"})
	f.placeLorry = placeLorryAnswer()
	f.placeLorry.Facts.Networks[0].Restrictions[0].LorryTexts = texts
	inBody(t, f, "/v1/road-conditions?at=50.8,12.2&include=lorry&lang=tr", map[string]string{"publishedTextTranslation": "metin", "daysTranslation": "Pzt"})
	f.mwAlong = features.AlongAnswer{Road: "A1", Lorry: &roads.Lorry{Outcome: roads.OutcomeOK, Credits: []string{}, Blocks: []roads.LorryBlock{{Network: roads.LorryNetwork{Key: "sevas"}, Credits: []string{}, ODbLDatabases: []string{}, Items: []roads.LorryRestriction{{LorryAlongItem: roads.LorryAlongItem{ID: 1, LorryTexts: texts}}}}}}}
	inBody(t, f, "/v1/motorways/A1/along?needs=lorry_network&lang=tr", map[string]string{"daysTranslation": "Pzt"})
	for _, target := range []string{"/v1/lorry-rules?vehicle=lorry&at=51.2,6.98&lang=tr", "/v1/road-conditions?at=50.8,12.2&include=lorry&lang=tr", "/v1/motorways/A1/along?needs=lorry_network&lang=tr"} {
		if b := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, target, bearer).Body.String(); !strings.Contains(b, `"signTranslations":[{"original":"zz:x"`) || strings.Contains(b, "zz:y") {
			t.Errorf("%s: %s", target, b)
		}
	}
}
