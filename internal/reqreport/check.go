package reqreport

import (
	"fmt"
	"sort"
)

// Report is the outcome of one check: the catalogue, the scope, every test
// read, which tests cover which requirement, and every finding that fails
// the build.
type Report struct {
	Catalogue map[string]Requirement
	Scope     []string
	Tests     []TestResult
	Files     int
	Covering  map[string][]TestResult // requirement ID -> tests carrying it
	Findings  []string
	// Notes are what fails nothing and is to be seen: the tests past their
	// bound on the first machine and within it on the second.
	Notes []string
	// Near are the tests that passed within their bound and took more than
	// nearly of it: the next to fail on a busy machine.
	Near []string
}

// nearly is the share of its bound a test may take before it is named.
const nearly = 0.8

// Failed reports whether any finding fails the build.
func (r *Report) Failed() bool { return len(r.Findings) > 0 }

// Check maps the tests to the catalogue and lists every finding:
//   - a test carrying an ID the catalogue does not hold (typo guard);
//   - a scope entry that is not in the catalogue, not a MUST row, or not
//     verified by an automated method;
//   - an in-scope requirement without a passing test;
//   - a leaf test that ran longer than TestBound, or one with subtests that
//     took longer than SetupBound beside them;
//   - a test that failed.
//
// A test within its bound that took more than 80 % of it is named and fails
// nothing.
func Check(cat map[string]Requirement, scope []string, files int, tests []TestResult) *Report {
	r := &Report{Catalogue: cat, Scope: scope, Tests: tests, Files: files, Covering: map[string][]TestResult{}}
	for _, t := range tests {
		r.checkTest(t)
	}
	for _, id := range scope {
		r.checkScope(id)
	}
	sort.Strings(r.Findings)
	sort.Strings(r.Notes)
	sort.Strings(r.Near)
	return r
}

func (r *Report) checkTest(t TestResult) {
	for _, id := range t.IDs {
		if _, ok := r.Catalogue[id]; !ok {
			r.Findings = append(r.Findings, fmt.Sprintf("unknown requirement %s carried by %s", id, t.Key()))
			continue
		}
		r.Covering[id] = append(r.Covering[id], t)
	}
	if t.Outcome == "fail" {
		r.Findings = append(r.Findings, "failed: "+t.Key())
	}
	if t.past() {
		r.Findings = append(r.Findings, t.timed())
	} else if t.second != nil {
		r.Notes = append(r.Notes, t.timed())
	} else if float64(t.judged()) > nearly*float64(t.bound()) {
		r.Near = append(r.Near, fmt.Sprintf("%s took %s of its %s (TST-012)", t.Key(), t.judged(), t.bound()))
	}
}

// timed says what a test past its bound took, on each machine that measured it.
func (t TestResult) timed() string {
	beside, where := "", ""
	if !t.leaf {
		beside = " beside its subtests"
	}
	if t.second != nil {
		where = fmt.Sprintf("; on a second machine %s, the median of %d", t.second.here(), len(t.second.took))
	}
	return fmt.Sprintf("%s took %s%s, over the %s bound (TST-012), the median of %d%s", t.Key(), t.here(), beside, t.bound(), len(t.took), where)
}

func (r *Report) checkScope(id string) {
	req, ok := r.Catalogue[id]
	switch {
	case !ok:
		r.Findings = append(r.Findings, "scope lists "+id+", which the catalogue does not hold")
	case req.Keyword != "MUST" || !req.Automated():
		r.Findings = append(r.Findings, fmt.Sprintf("scope lists %s, a %s row verified by %s; only automated MUST rows belong in scope", id, req.Keyword, req.Method))
	case !r.passing(id):
		r.Findings = append(r.Findings, "in-scope requirement "+id+" has no passing test")
	}
}

func (r *Report) passing(id string) bool {
	for _, t := range r.Covering[id] {
		if t.Outcome == "pass" {
			return true
		}
	}
	return false
}

// Summary is the one line the step prints: what it read and its verdict.
func (r *Report) Summary() string {
	verdict := "ok"
	if r.Failed() {
		verdict = fmt.Sprintf("FAILED with %d finding(s)", len(r.Findings))
	}
	return fmt.Sprintf("reqreport: %d requirements in the catalogue, %d in scope, %d tests from %d result file(s), %d requirement(s) covered: %s",
		len(r.Catalogue), len(r.Scope), len(r.Tests), r.Files, len(r.Covering), verdict)
}
