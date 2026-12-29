package reqreport

import (
	"regexp"
	"slices"
	"strings"

	"github.com/mavrovde/viafrei-api/internal/testkit/pace"
)

// mostAgain is the most tests measured again: more past the bound at once are
// no slow moment of the machine, and are judged as they are.
const mostAgain = 20

// Again are the `go test` runs that measure again each passed test past
// TestBound, one with subtests with all of them, so that the report judges the
// median of pace.Measures: per run the arguments after the caller's own flags. None when no test is past it,
// or when more than mostAgain are.
func Again(tests []TestResult) [][]string {
	var runs [][]string
	for _, t := range tests {
		if t.Outcome != "pass" || t.judged() <= TestBound {
			continue
		}
		if len(runs) == mostAgain {
			return nil
		}
		var name []string
		for _, part := range strings.Split(t.Name, "/") {
			name = append(name, "^"+regexp.QuoteMeta(part)+"$")
		}
		runs = append(runs, []string{"-run", strings.Join(name, "/"), t.Package})
	}
	return runs
}

// Remeasured are the tests with what measuring some again took: each one's
// time is the median of all its measurements, and one that failed when it was
// run again has failed. A result of no test in tests is left out.
func Remeasured(tests, again []TestResult) []TestResult {
	out := slices.Clone(tests)
	for i, t := range out {
		for _, a := range again {
			if a.Level != t.Level || a.Package != t.Package || a.Name != t.Name {
				continue
			}
			out[i].took = append(slices.Clone(t.took), a.took...)
			out[i].Elapsed = pace.Median(out[i].took)
			out[i].own = append(slices.Clone(t.own), a.own...)
			if a.Outcome == "fail" {
				out[i].Outcome = "fail"
			}
		}
	}
	return out
}
