package store

import (
	"strings"
	"testing"
)

// trafficEventsOf matches the source rules once per family, not once per
// situation: a change to trafficEvents that moved or reworded the per-row
// match would leave it in place unreplaced, and the speed-up would be lost
// with every answer still the same.
func TestTrafficEventsOfMatchesTheRulesOncePerFamily(t *testing.T) {
	for _, in := range []string{"", "$3"} { // no Land, and a Land as messagesInState asks it
		sql := trafficEventsOf(in, "$2::timestamptz")
		if strings.Contains(sql, eventRulePerRow) {
			t.Errorf("%q: the per-situation rule match is still there", in)
		}
		if !strings.Contains(sql, rulesOfFamilies("b.source_ref")) {
			t.Errorf("%q: no rule match per family", in)
		}
		if !strings.Contains(trafficEvents(in, "$2::timestamptz"), eventRulePerRow) {
			t.Errorf("%q: trafficEvents no longer holds the per-situation match it replaces", in)
		}
	}
}

// TestTheSituationsAreJudgedAtTheStatementsClock: the situations a
// statement reads judge the newest sweep, an Autobahn message in force and
// a shown start at the read's clock, never at the server's.
func TestTheSituationsAreJudgedAtTheStatementsClock(t *testing.T) {
	for _, in := range []string{"", "$3", "$8"} {
		sql := trafficEventsOf(in, "$2::timestamptz")
		if strings.Contains(sql, "now()") || strings.Count(sql, "$2::timestamptz") < 5 {
			t.Errorf("trafficEvents(%q) reads the server's clock", in)
		}
	}
	for _, st := range []stmt{situationsNear, situationsInStateList, situationsOnRoad, messagesOnRoad, messagesNear, messagesInState,
		placedInState, situationByID, situationsByID, coveringSelect, roadLampMessages, motorways, motorwaysLiveLand} {
		if strings.Contains(st.SQL, "now()") {
			t.Errorf("%s reads the server's clock", st.Name)
		}
	}
}
