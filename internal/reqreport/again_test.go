package reqreport

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/testkit/pace"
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
	runs, left := Again(first)
	want := []string{"-run", `^TestMoment$/^a\.b$/^c$|^TestSlow$|^TestFlaky$`, "m/p"}
	if len(runs) != 1 || left != 0 || !reflect.DeepEqual(runs[0].Args(), want) {
		t.Fatalf("measured again: %q, %d left", runs, left)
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
	for i := range 41 {
		slow = append(slow, TestResult{Package: fmt.Sprint("m/p", i%2), Name: fmt.Sprintf("TestN%d", i), Outcome: "pass", Elapsed: mostAgain / 40, leaf: true})
	}
	if runs, left := Again(slow); runs != nil || left != 41 {
		t.Errorf("%d runs, %d left", len(runs), left)
	}
	if runs, left := Again(slow[1:]); len(runs) != 2 || len(runs[0].Tests) != 20 || len(runs[1].Tests) != 20 || left != 0 {
		t.Errorf("%q, %d left", runs, left)
	}
	// A test with subtests runs again whole, and counts whole.
	group := TestResult{Package: "m/p", Name: "TestGroup", Outcome: "pass", Elapsed: mostAgain + 1, own: []time.Duration{SetupBound + 1}}
	if runs, left := Again([]TestResult{group}); runs != nil || left != 1 {
		t.Errorf("%q, %d left", runs, left)
	}
}

// A second machine is asked about what is past its bound on the first, and only
// what it measured counts.
func TestTheSecondMachineIsAskedAboutTheSlowTests(t *testing.T) {
	req.Covers(t, "TST-012")
	at := func(name, outcome string, took ...time.Duration) TestResult {
		return TestResult{Level: "unit", Package: "m/p", Name: name, Outcome: outcome, leaf: true, took: took, Elapsed: pace.Median(took)}
	}
	group := func(own ...time.Duration) TestResult {
		return TestResult{Level: "unit", Package: "m/p", Name: "TestGroup", Outcome: "pass", took: own, own: own}
	}
	const slow, quick = TestBound + time.Second, TestBound / 2
	for name, c := range map[string]struct {
		first, second TestResult
		finding, note string
	}{
		"slow on both":              {at("TestA", "pass", slow), at("TestA", "pass", quick, slow, slow+1), "TestA took 3s, over the 2s bound (TST-012), the median of 1; on a second machine 3s, the median of 3", ""},
		"slow on the first":         {at("TestA", "pass", slow), at("TestA", "pass", slow, quick, quick), "", "TestA took 3s, over the 2s bound (TST-012), the median of 1; on a second machine 1s, the median of 3"},
		"quick on the first":        {at("TestA", "pass", quick), at("TestA", "pass", slow, slow, slow), "", ""},
		"skipped on the second":     {at("TestA", "pass", slow), at("TestA", "skip", 0, 0, 0), "TestA took 3s, over the 2s bound (TST-012), the median of 1", ""},
		"not measured":              {at("TestA", "pass", slow), at("TestB", "pass", 0), "TestA took 3s, over the 2s bound (TST-012), the median of 1", ""},
		"failed on the second":      {at("TestA", "pass", slow), at("TestA", "fail", quick), "failed: unit m/p.TestA", "TestA took 3s, over the 2s bound"},
		"a slow set-up on both":     {group(6 * slow), group(5 * slow), "TestGroup took 18s beside its subtests, over the 10s bound (TST-012), the median of 1; on a second machine 15s", ""},
		"a slow set-up on one only": {group(6 * slow), group(slow), "", "TestGroup took 18s beside its subtests, over the 10s bound"},
	} {
		r := Check(nil, nil, 1, Elsewhere([]TestResult{c.first}, []TestResult{c.second}))
		if got := strings.Join(r.Findings, "\n"); !strings.Contains(got, c.finding) || (c.finding == "") != (got == "") {
			t.Errorf("%s: findings %q", name, got)
		}
		if got := strings.Join(r.Notes, "\n"); !strings.Contains(got, c.note) || (c.note == "") != (got == "") {
			t.Errorf("%s: notes %q", name, got)
		}
		var report strings.Builder
		if err := WriteRequirementReport(&report, r, Meta{}); err != nil || !strings.Contains(report.String(), c.note) ||
			strings.Contains(report.String(), "first machine alone") != (c.note != "") {
			t.Errorf("%s: %v %s", name, err, report.String())
		}
	}
	// A skipped run on the same machine measured nothing either.
	if got := Remeasured([]TestResult{at("TestA", "pass", slow)}, []TestResult{at("TestA", "skip", 0, 0)}); !got[0].past() {
		t.Errorf("skipped twice: %+v", got[0])
	}
}

// A test within its bound that took more than 80 % of it is named, and fails
// nothing; one past it is a finding and not named twice.
func TestATestCloseToItsBoundIsNamed(t *testing.T) {
	req.Covers(t, "TST-012")
	for took, near := range map[time.Duration]int{
		TestBound * 8 / 10:                0,
		TestBound*8/10 + time.Millisecond: 1,
		TestBound:                         1,
		TestBound + 100*time.Millisecond:  0,
	} {
		r := Check(nil, nil, 1, []TestResult{{Level: "unit", Package: "m/p", Name: "TestA", Outcome: "pass", leaf: true, Elapsed: took, took: []time.Duration{took}}})
		if len(r.Near) != near || r.Failed() != (took > TestBound) {
			t.Errorf("%s: near %v, findings %v", took, r.Near, r.Findings)
		}
	}
}
