package reqreport

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// A test past the bound is run again in the job that measured it, and its
// median is judged: one slow moment is no finding, a slow test is one.
func TestTheMedianOfATestsMeasurementsIsJudged(t *testing.T) {
	req.Covers(t, "TST-012")
	event := func(action, test string, took float64) string {
		return fmt.Sprintf(`{"Action":%q,"Package":"m/p","Test":%q,"Elapsed":%g}`+"\n", action, test, took)
	}
	read := func(events ...string) []TestResult {
		t.Helper()
		ts, err := ReadResults("unit", strings.NewReader(strings.Join(events, "")))
		if err != nil {
			t.Fatal(err)
		}
		return ts
	}
	first := read(event("pass", "TestMoment/a.b/c", 2.5), event("pass", "TestMoment/a.b", 2.5), event("pass", "TestMoment", 2.5),
		event("pass", "TestSlow", 2.1), event("pass", "TestFlaky", 2.1), event("pass", "TestAtTheBound", 2), event("fail", "TestRed", 3))
	runs := Again(first)
	want := [][]string{{"-run", `^TestMoment$/^a\.b$/^c$`, "m/p"}, {"-run", "^TestSlow$", "m/p"}, {"-run", "^TestFlaky$", "m/p"}}
	if !reflect.DeepEqual(runs, want) {
		t.Fatalf("measured again: %q", runs)
	}
	again := read(event("pass", "TestMoment/a.b/c", 0.4), event("pass", "TestMoment/a.b/c", 0.5),
		event("pass", "TestSlow", 1.9), event("pass", "TestSlow", 2.2),
		event("fail", "TestFlaky", 0.1), event("pass", "TestFlaky", 0.1), event("pass", "TestElsewhere", 9))
	r := Check(map[string]Requirement{}, nil, 1, Remeasured(first, again))
	got := strings.Join(r.Findings, "\n")
	for _, want := range []string{"TestSlow took 2.1s, over the 2s bound (TST-012), the median of 3", "failed: unit m/p.TestFlaky", "failed: unit m/p.TestRed"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "TestMoment") || strings.Contains(got, "TestElsewhere") {
		t.Errorf("findings:\n%s", got)
	}
	if first[0].Elapsed != 2500*time.Millisecond || len(first[0].took) != 1 {
		t.Errorf("the first measurement was changed: %+v", first[0])
	}
	// Another level's or package's test of the name is another test.
	for _, other := range []TestResult{{Level: "integration", Package: "m/p"}, {Level: "unit", Package: "m/q"}} {
		other.Name, other.Outcome, other.took = "TestSlow", "fail", []time.Duration{0, 0}
		if got := Remeasured(first, []TestResult{other})[3]; got.Outcome != "pass" || got.Elapsed != 2100*time.Millisecond {
			t.Errorf("%+v", got)
		}
	}
}

// Many past the bound at once are no slow moment of the machine: none is run
// again, so each is a finding.
func TestManySlowTestsAreJudgedAsTheyAre(t *testing.T) {
	req.Covers(t, "TST-012")
	var slow []TestResult
	for i := range mostAgain + 1 {
		slow = append(slow, TestResult{Package: "m/p", Name: fmt.Sprintf("TestN%d", i), Outcome: "pass", Elapsed: 3 * time.Second, leaf: true})
	}
	if runs := Again(slow); runs != nil {
		t.Errorf("%d runs", len(runs))
	}
	if runs := Again(slow[1:]); len(runs) != mostAgain {
		t.Errorf("%d runs, want %d", len(runs), mostAgain)
	}
}
