package features_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// slowStops is trFake whose reads about the boards each take a second; the
// alerts' panics with panics when it is set.
type slowStops struct {
	*trFake
	panics any
}

func (s slowStops) LineColours(ctx context.Context, b ...[]transit.Departure) error {
	time.Sleep(time.Second)
	return s.trFake.LineColours(ctx, b...)
}

func (s slowStops) StationSlugs(ctx context.Context, st []transit.SlugAsk, f []string) ([]transit.StationSlug, error) {
	time.Sleep(time.Second)
	return s.trFake.StationSlugs(ctx, st, f)
}

func (s slowStops) StationAlerts(ctx context.Context, q transit.StationAlertsQuery, f []string) ([]transit.StationAlertRow, error) {
	time.Sleep(time.Second)
	if s.panics != nil {
		panic(s.panics)
	}
	return s.trFake.StationAlerts(ctx, q, f)
}

func (s slowStops) StopSurveys(ctx context.Context, d, f []string) ([]transit.SurveyRow, error) {
	time.Sleep(time.Second)
	return s.trFake.StopSurveys(ctx, d, f)
}

func (s slowStops) service() *features.Service {
	return features.New(features.Repositories{Register: s.trFake, Transit: s},
		features.Settings{Language: "en", AlertsRead: 12}, func() time.Time { return now })
}

// shownStop is a fake with one stop that has a page slug, an alert, a
// survey and a departure.
func shownStop() *trFake {
	reg := append([]access.Terms{
		{Family: "delfi_static", Domain: "transit", UseClasses: all, Version: "v1"},
		{Family: "bfrk_spnv", Domain: "accessibility", UseClasses: all, Version: "v1", Rows: []string{access.RowsStopSurvey}},
	}, trRegister...)
	return &trFake{
		fake: &fake{reg: reg},
		stopBoards: []transit.StopBoard{{
			Stop:  transit.NearStop{StopNear: transit.StopNear{Root: "1:de:1:1:1", Name: "Dom", Family: "t1", StopIDs: []string{"de:1:1:1"}}, Roots: []string{"1:de:1:1:1"}},
			Board: transit.BoardAnswer{Rows: []transit.Departure{{Family: "t1"}}},
		}},
		slugRows:   []transit.StationSlug{{ID: "1:de:1:1:1", Slug: "dom", Family: "delfi_static"}},
		alertRows:  []transit.StationAlertRow{{ID: "a", Header: "Lift", StopIDs: []string{"de:1:1:1"}, Family: "t1", CarriedBy: []string{"t1"}, Messages: 1}},
		surveyRows: []transit.SurveyRow{{Family: "bfrk_spnv", DHID: "de:1:1:1", Lifts: 2}},
	}
}

var (
	shownKey = key("consumer", []access.Scope{"transit"}, "t1", "delfi_static", "bfrk_spnv")
	shownAsk = transit.StopBoardsQuery{Limit: 8, Survey: true}
)

// The boards' colours, page slugs, alerts and surveys ask the boards alone,
// so they are read side by side: four reads of a second each take a second,
// not four, and the answer carries what each read.
func TestWhatTheBoardsAreShownWithIsReadSideBySide(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-002")
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		a, err := slowStops{trFake: shownStop()}.service().StopBoards(context.Background(), shownKey, shownAsk)
		if err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); took != time.Second {
			t.Errorf("four reads of a second took %v: they wait for each other", took)
		}
		b := a.Items[0]
		if b.Slug == nil || *b.Slug != "dom" || len(b.Alerts) != 1 || a.AlertsTotal != 1 || b.Survey == nil || b.Survey.Lifts != 2 || b.Board.Rows[0].LineColor == nil {
			t.Errorf("a read's part is missing: %+v, %d alerts", b, a.AlertsTotal)
		}
	})
}

// Their failures are judged in one order, whatever read ends first, so the
// answer's error is the one it was when they were read one after another.
func TestTheFirstFailureOfTheBoardsReadsIsTheAnswers(t *testing.T) {
	later := errors.New("a later read's")
	for name, set := range map[string]func(f *trFake){
		"colours before slugs":  func(f *trFake) { f.colourErr, f.slugsErr = errStore, later },
		"slugs before alerts":   func(f *trFake) { f.slugsErr, f.alertErr = errStore, later },
		"alerts before surveys": func(f *trFake) { f.alertErr, f.surveyErr = errStore, later },
	} {
		f := shownStop()
		set(f)
		if _, err := trService(f).StopBoards(context.Background(), shownKey, shownAsk); !errors.Is(err, errStore) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A panic of one of them is raised again on the request's goroutine, where
// the server recovers it, once every read has ended.
func TestAPanicOfTheBoardsReadsIsTheRequests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		defer func() {
			if p, ok := recover().(*features.PartPanic); !ok || p.Value != "alerts" {
				t.Errorf("a read's panic was not raised again: %v", p)
			}
		}()
		_, _ = slowStops{trFake: shownStop(), panics: "alerts"}.service().StopBoards(context.Background(), shownKey, shownAsk)
	})
}
