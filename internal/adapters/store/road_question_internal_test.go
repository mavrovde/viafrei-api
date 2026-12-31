package store

import (
	"reflect"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestAQuestionOverTheComingDaysIsTheSameAMinuteLater: a kept answer is found
// by its question, so one of a horizon must not hold the instants it was asked
// at; one of calendar days, and another horizon, is another question.
func TestAQuestionOverTheComingDaysIsTheSameAMinuteLater(t *testing.T) {
	req.Covers(t, "FR-ROAD-003")
	noon := time.Date(2026, 12, 31, 11, 0, 0, 0, time.UTC)
	ask := func(at time.Time, days int) roads.AreaQuery {
		h := time.Duration(days) * 24 * time.Hour
		return roads.AreaQuery{RadiusM: 5000, Limit: 20, Filter: roads.Filter{Ahead: true, From: at, Until: at.Add(h), Horizon: h}}
	}
	if a, b := lastingQuestion(ask(noon, 1)), lastingQuestion(ask(noon.Add(time.Minute), 1)); !reflect.DeepEqual(a, b) {
		t.Errorf("a minute later another question: %+v, %+v", a, b)
	}
	if reflect.DeepEqual(lastingQuestion(ask(noon, 1)), lastingQuestion(ask(noon, 7))) {
		t.Error("a week is the question of a day")
	}
	dated := roads.AreaQuery{Filter: roads.Filter{Ahead: true, From: noon, Until: noon.Add(time.Hour)}}
	if got := lastingQuestion(dated); !reflect.DeepEqual(got, dated) {
		t.Errorf("a window of days became %+v", got)
	}
}
