package features_test

import (
	"context"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

// TestEveryAlertAnswerTranslatesItsHeadlines (#551 A, C): each of the four
// answers that tell service alerts gives the headline translated once the
// database permits it of the source, and German alone until then and in
// German; the headline itself stays as published.
func TestEveryAlertAnswerTranslatesItsHeadlines(t *testing.T) {
	const header = "Aufzug wird repariert"
	page, boards := pageFake(), shownStop()
	page.fake = &fake{reg: trRegister}
	page.alertRows[0].Header, boards.alertRows[0].Header = header, header
	settings := features.Settings{Language: "en", AlertsRead: 12, PageLiftLimit: 9, PageBoardLimit: 9}
	at := func() time.Time { return now }
	reg := []access.Terms{{Family: "t1", Domain: "transit", UseClasses: all, Version: "v1"}}
	disrupted := &disruptionFake{fake: &fake{reg: reg}, v: transit.Disruptions{Alerts: []transit.Alert{{ID: "a", Header: ptr(header), Family: "t1"}}}}
	land := &statesFake{alerts: []transit.StateAlertRow{{ID: "a", MessageKey: "a", Header: header, CarriedBy: []string{"t1"}, Lands: []string{"09"}}}}
	land.fake = &fake{reg: reg}
	with := func(r features.Repositories) *features.Service {
		r.Translations, r.TranslationFill = echoCache{}, noFill{}
		return features.New(r, settings, at)
	}
	k := key("consumer", []access.Scope{"transit"}, "t1")
	asks := map[string]func(ctx context.Context) (string, *translation.Result, error){
		"station page": func(ctx context.Context) (string, *translation.Result, error) {
			a, err := with(features.Repositories{Register: page, Transit: page}).StationPage(ctx, pageKey, features.StationPageQuery{StationID: "8000001"})
			return a.Alerts[0].Header, a.Alerts[0].Translation, err
		},
		"stop boards": func(ctx context.Context) (string, *translation.Result, error) {
			a, err := with(features.Repositories{Register: boards, Transit: boards}).StopBoards(ctx, shownKey, shownAsk)
			return a.Items[0].Alerts[0].Header, a.Items[0].Alerts[0].Translation, err
		},
		"disruptions": func(ctx context.Context) (string, *translation.Result, error) {
			a, err := with(features.Repositories{Register: disrupted, Disruptions: disrupted}).Disruptions(ctx, k, transit.DisruptionQuery{Area: "05315", Limit: 6})
			return *a.Alerts[0].Header, a.Alerts[0].Translation, err
		},
		"a Land's": func(ctx context.Context) (string, *translation.Result, error) {
			a, err := with(features.Repositories{Register: land, States: land}).StateAlerts(ctx, k, "09", 5)
			return a.Alerts[0].Header, a.Alerts[0].Translation, err
		},
	}
	for _, permits := range []bool{false, true} {
		before := answers.Use(answerseed.Set(answers.Registered{Source: "t1", MayTranslate: permits}))
		for name, ask := range asks {
			for _, lang := range []string{"en", "de"} {
				said, r, err := ask(features.WithMessageLanguage(context.Background(), lang))
				if err != nil || said != header || (r != nil) != (permits && lang == "en") || r != nil && (r.State != translation.Done || !r.Machine) {
					t.Errorf("%s in %s, permitted %t: %q %+v %v", name, lang, permits, said, r, err)
				}
			}
		}
		answers.Use(before)
	}
}
