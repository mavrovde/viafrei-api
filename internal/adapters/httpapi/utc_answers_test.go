package httpapi

import (
	"context"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	pagecat "github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// inUTC fails unless got is the instant want, stated in UTC.
func inUTC(t *testing.T, name string, got *time.Time, want time.Time) {
	t.Helper()
	if got == nil || got.Location() != time.UTC || !got.Equal(want) {
		t.Errorf("%s = %v, want %v in UTC", name, got, want)
	}
}

// berlinAt is an instant as the store reads it under a process in
// Europe/Berlin: in that zone, not UTC.
func berlinAt(t *testing.T) time.Time {
	t.Helper()
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	return time.Date(2026, 3, 29, 23, 30, 0, 0, berlin)
}

// TestTheMotorwayAnswersStateTheirInstantsInUTC: a motorway's road-wide
// state, its measured state, its plans, a works' phase and a jam's trend
// are stated in UTC whatever zone the store read them in.
func TestTheMotorwayAnswersStateTheirInstantsInUTC(t *testing.T) {
	req.Covers(t, "FR-ROAD-003")
	at := berlinAt(t)
	m := &roads.MotorwayAnswer{Tick: at, Counts: roads.MotorwayCounts{AnnouncedFrom: &at}, Measured: &roads.Measured{MeasuredAt: &at},
		Plans: []roads.PlanNow{{From: &at, To: &at}},
		Entries: []roads.MotorwayEntry{{MotorwayEventRow: roads.MotorwayEventRow{StartsAt: &at}, Phase: roads.Phase{Start: &at, End: &at, MeasureEnd: &at},
			Jam: &roads.JamDetail{Trend: &roads.JamTrend{EarlierAt: at, LatestAt: at}}}}}
	w := roadWide(features.Conditions{Motorway: m})
	inUTC(t, "roadWide.asOf", &w.AsOf, at)
	inUTC(t, "roadWide.announced.from", w.Announced.From, at)
	inUTC(t, "roadWide.measured.measuredAt", w.Measured.MeasuredAt, at)
	b := motorwayBlock(m)
	inUTC(t, "motorway.asOf", &b.AsOf, at)
	inUTC(t, "motorway.roadWide.announced.from", b.RoadWide.Announced.From, at)
	inUTC(t, "motorway.measured.measuredAt", b.Measured.MeasuredAt, at)
	inUTC(t, "plannedNow.from", b.PlannedNow[0].From, at)
	inUTC(t, "plannedNow.to", b.PlannedNow[0].To, at)
	e := b.Events[0]
	inUTC(t, "event.since", e.Since, at)
	inUTC(t, "phase.start", e.Phase.Start, at)
	inUTC(t, "phase.end", e.Phase.End, at)
	inUTC(t, "phase.measureEnd", e.Phase.MeasureEnd, at)
	inUTC(t, "trend.earlierAt", &e.Jam.Trend.EarlierAt, at)
	inUTC(t, "trend.latestAt", &e.Jam.Trend.LatestAt, at)
}

// TestAnEndedChargingSourceStatesItsLastBodyInUTC: an ended source's last
// publication is stated in UTC whatever zone the store read it in.
func TestAnEndedChargingSourceStatesItsLastBodyInUTC(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	at := berlinAt(t)
	sites := chargingSites(context.Background(), features.Answer[energy.Site]{Items: []energy.Site{{ID: "s", Ended: &energy.SourceEnded{LastBodyAt: &at}}}, At: at}, time.Hour)
	inUTC(t, "sourceEnded.lastPublishedAt", sites[0].SourceEnded.LastPublishedAt, at)
}

// TestEveryAnswerStatesThePhaseItsWordsAreOf: where a message tells its works
// in phases, each answer that shows its words gives the phase's own times, in
// UTC, and whether it is in force; an answer without one has no such member.
func TestEveryAnswerStatesThePhaseItsWordsAreOf(t *testing.T) {
	before := answers.Use(answerseed.Set(answers.Registered{Source: "plan", Answers: []byte(`{"plan": "plans_only"}`)}))
	defer answers.Use(before)
	at := berlinAt(t)
	words, id, road := "Vollsperrung", "p", "A8"
	p := &roads.WordsPhase{From: &at, State: roads.PhaseNotBegun}
	answersOf := func(p *roads.WordsPhase) map[string]*WordsPhase {
		q, _ := roads.RoadStatusQueryOf(road, roads.ClassMotorway, 2, at, time.Time{}, []string{"f"})
		status := roads.RoadStatusAnswerOf(q, roads.RoadStatusRead{Planned: []roads.RoadStatusPlannedRow{
			{Family: "f", PublicationID: &id, Road: &road, DetailText: &words, LastSeenAt: at, Total: 1, WordsPhase: p}}})
		plans := roads.MotorwayPlansOf([]roads.StrategyRow{{Family: "plan", PublicationID: id, Road: road, WordsPhase: p}}, nil, nil)
		messages, _ := roads.MessagesAlong(roads.MessagesRead{Rows: []roads.MessageRow{{ReportRow: now.ReportRow{Origin: "road_event", Source: "f", SourceKey: id, Road: &road}, DetailText: &words, WordsPhase: p}}}, road, at)
		return map[string]*WordsPhase{
			"situation": roadSituation(roads.Situation{WordsPhase: p}).WordsPhase,
			"road page": roadSituationItem(features.RoadSituation{RoadSituationRow: pagecat.RoadSituationRow{WordsPhase: p}}).WordsPhase,
			"status":    roadStatusBlock(&status, nil).Items[0].WordsPhase,
			"plans":     motorwayPlan(plans.Plans[0]).WordsPhase,
			"plans now": motorwayBlock(&roads.MotorwayAnswer{Plans: []roads.PlanNow{{WordsPhase: p}}}).PlannedNow[0].WordsPhase,
			"messages":  alongMessages(&messages).Items[0].WordsPhase,
		}
	}
	for name, got := range answersOf(p) {
		if got == nil {
			t.Errorf("%s: no phase", name)
			continue
		}
		inUTC(t, name+" from", got.From, at)
		if got.Until != nil || got.State != "not_begun" {
			t.Errorf("%s: %+v", name, got)
		}
	}
	for name, got := range answersOf(nil) {
		if got != nil {
			t.Errorf("%s: the phase %+v of works told whole", name, got)
		}
	}
}
