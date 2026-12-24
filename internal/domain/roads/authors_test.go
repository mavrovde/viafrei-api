package roads

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

// TestEveryEntryKeepsTheAuthorItsRelayNames: a road status entry, a strategy
// and a plan carry the author their relay names by the publication: an unknown
// one when its facts know the publication's id not, and none when they ask no
// credit for it.
func TestEveryEntryKeepsTheAuthorItsRelayNames(t *testing.T) {
	relayed := `"relayed": [{"id_pattern": "^no", "credit": "author"}, {"id_pattern": "^own", "land": "11"}]`
	before := answers.Use(answerseed.Set(answers.Registered{Source: "relay", Answers: []byte(`{` + relayed + `}`)},
		answers.Registered{Source: "switched", Answers: []byte(`{"strategy": true, ` + relayed + `}`)}, answers.Registered{Source: "planned", Answers: []byte(`{"plan": "plans_only", ` + relayed + `}`)}))
	t.Cleanup(func() { answers.Use(before) })
	for id, want := range map[string][]string{"no-1": {"author"}, "own": nil, "other": {UnknownAuthor}} {
		p := MotorwayPlansOf([]StrategyRow{{Family: "switched", PublicationID: id, EventType: sp("reroutingManagement"), NowInForce: true}, {Family: "planned", PublicationID: id}}, nil, nil)
		if len(p.Strategies) != 1 || len(p.Plans) != 1 {
			t.Fatalf("%+v", p)
		}
		s := Situation{Family: "relay", OriginKey: id}
		for what, got := range map[string][]string{"status": plannedItem(RoadStatusPlannedRow{Family: "relay", PublicationID: &id}, time.Time{}, true).Origins,
			"strategy": p.Strategies[0].Origins, "plan": p.Plans[0].Origins, "situation": s.Origins()} {
			if !slices.Equal(got, want) {
				t.Errorf("%s of %s: %q, want %q", what, id, got, want)
			}
		}
	}
	if got := plannedItem(RoadStatusPlannedRow{Family: "relay"}, time.Time{}, true).Origins; !slices.Equal(got, []string{UnknownAuthor}) {
		t.Errorf("no publication: %q", got)
	}
}
