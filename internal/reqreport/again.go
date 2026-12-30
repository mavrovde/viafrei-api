package reqreport

import (
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/mavrovde/viafrei-api/internal/testkit/pace"
)

// mostAgain is the most time the tests of one result file past their bounds
// may have taken together, each with all its subtests, which run again with it,
// so that measuring them ends within the job: some fifty leaf tests.
const mostAgain = 60 * TestBound

// Run is one `go test` run that measures tests of a package again.
type Run struct {
	Package string
	Tests   []string
}

// Args are the run's arguments after the caller's own flags.
func (r Run) Args() []string {
	var patterns []string
	for _, t := range r.Tests {
		var name []string
		for _, part := range strings.Split(t, "/") {
			name = append(name, "^"+regexp.QuoteMeta(part)+"$")
		}
		patterns = append(patterns, strings.Join(name, "/"))
	}
	return []string{"-run", strings.Join(patterns, "|"), r.Package}
}

// Again are the runs, one per package, that measure again each passed test
// past its bound, one with subtests with all of them. When those took more than
// mostAgain together, none is measured, left counts them, and each is judged by
// the time it has.
func Again(tests []TestResult) (runs []Run, left int) {
	var total time.Duration
	n := 0
	for _, t := range tests {
		if t.Outcome != "pass" || !t.past() {
			continue
		}
		n++
		total += t.Elapsed
		i := slices.IndexFunc(runs, func(r Run) bool { return r.Package == t.Package })
		if i < 0 {
			i, runs = len(runs), append(runs, Run{Package: t.Package})
		}
		runs[i].Tests = append(runs[i].Tests, t.Name)
	}
	if total > mostAgain {
		return nil, n
	}
	return runs, 0
}

// Remeasured are the tests with what measuring some again on the same machine
// took: each one's time is the median of all its measurements.
func Remeasured(tests, again []TestResult) []TestResult {
	return with(tests, again, func(t *TestResult, a TestResult) {
		t.took = append(slices.Clone(t.took), a.took...)
		t.Elapsed = pace.Median(t.took)
		t.own = append(slices.Clone(t.own), a.own...)
	})
}

// Elsewhere are the tests with what a second machine measured of those past
// their bound on the first: the time judged of such a test is pace.Across of
// the two machines' medians. One the second machine did not measure keeps the
// first's time, past its bound.
func Elsewhere(tests, second []TestResult) []TestResult {
	return with(tests, second, func(t *TestResult, a TestResult) {
		if t.past() {
			t.second = &a
		}
	})
}

// with are the tests, each that has a result in more changed by it, and failed
// when that one did. A result of no test in tests is left out, and so is a
// skipped one, which measured nothing.
func with(tests, more []TestResult, change func(t *TestResult, a TestResult)) []TestResult {
	out := slices.Clone(tests)
	for i, t := range out {
		for _, a := range more {
			if a.Level != t.Level || a.Package != t.Package || a.Name != t.Name || a.Outcome == "skip" {
				continue
			}
			change(&out[i], a)
			if a.Outcome == "fail" {
				out[i].Outcome = "fail"
			}
		}
	}
	return out
}
