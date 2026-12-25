package store

import (
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// Every named statement that asks whether the key is ViaFrei's own asks it
// as ownKeyOn does, so none reads a missing setting as null: a rule that
// answers "no rule matches" for null would give own-only rows to anyone.
func TestEveryStatementReadsAMissingOwnKeySettingAsNotOwn(t *testing.T) {
	req.Covers(t, "LIC-010")
	n := 0
	for name, sql := range namedSQL() {
		asks := strings.Count(sql, ownKeySetting)
		if safe := strings.Count(sql, ownKeyOn); safe != asks {
			t.Errorf("%s reads the setting %d times, %d of them as ownKeyOn", name, asks, safe)
		}
		if asks > 0 {
			n++
		}
	}
	if n < 100 {
		t.Errorf("%d statements ask for the own key: the check proves nothing", n)
	}
}

func namedSQL() map[string]string {
	out := map[string]string{}
	for _, s := range namedList() {
		out[s.Name] = s.SQL
	}
	return out
}

// The strategies' setting names the sources of strategies alone, and no name
// that could end its text.
func TestTheStrategiesSettingNamesItsSources(t *testing.T) {
	req.Covers(t, "SEC-030")
	yes := []byte(`{"strategy": true}`)
	was := answers.Use(answerseed.Set(answers.Registered{Source: "b-1", Answers: yes}, answers.Registered{Source: "a_2", Answers: yes}, answers.Registered{Source: "x'; drop", Answers: yes}, answers.Registered{Source: "works"}))
	t.Cleanup(func() { answers.Use(was) })
	if got := strings.Split(strategies(), ","); !slices.Contains(got, "a_2") || !slices.Contains(got, "b-1") || slices.Contains(got, "works") || strings.ContainsAny(strategies(), "' ;") {
		t.Errorf("%q", got)
	}
	// The messages counted for the whole country are told apart as the lists' are.
	if !strings.Contains(trafficEventsOfFamilies, recommended) || !strings.Contains(trafficEventsNow("x"), recommended) {
		t.Error("a read of the traffic events does not tell a strategy apart")
	}
}

// The speed reads settle on one plan: every parameter is read opaque.
func TestTheSpeedReadsSettle(t *testing.T) {
	req.Covers(t, "NFR-PERF-001")
	for _, n := range []string{"api_speed_official", "api_speed_official_place", "api_speed_osm"} {
		if !settles(n) {
			t.Errorf("%s is planned by its values", n)
		}
	}
}
