package reqreport

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/mavrovde/viafrei-api/internal/testkit/pace"
)

// Marker is the line req.Covers writes (internal/testkit/req).
const Marker = "REQ-ID:"

// TestBound is the ceiling on one test (TST-012): a leaf test that took
// longer fails the report even when it passed, judged on the median of its
// measurements where it was measured again (Again), on both machines where a
// second one measured it (Elsewhere).
const TestBound = pace.Bound

// SetupBound is the ceiling on what a test with subtests does itself: the
// world its subtests share, a database of its own as a rule, which is made
// once and not per check. Each subtest keeps TestBound.
const SetupBound = 5 * TestBound

// TestResult is one test of one result file.
type TestResult struct {
	Level   string // the label of the result file: unit, integration, ...
	Package string
	Name    string
	Outcome string // pass, fail or skip
	Elapsed time.Duration
	IDs     []string
	leaf    bool
	took    []time.Duration // each measurement; Elapsed is their median
	// own is, for a test with subtests, what each run of it took beside those
	// it waited for; parallel is a subtest it did not wait for, which go test
	// counts to neither.
	own      []time.Duration
	parallel bool
	second   *TestResult // what a second machine measured of a time past its bound
}

// judged is the time of a test the bound is on, on both machines where two
// measured it.
func (t TestResult) judged() time.Duration {
	if t.second != nil {
		return pace.Across(t.here(), t.second.here())
	}
	return t.here()
}

// here is that time on the machine that measured t: a leaf's, and of a test
// with subtests what it took itself.
func (t TestResult) here() time.Duration {
	if t.leaf {
		return t.Elapsed
	}
	return pace.Median(t.own)
}

// past reports whether the test took longer than its bound.
func (t TestResult) past() bool { return t.judged() > t.bound() }

// bound is the ceiling on what judged says.
func (t TestResult) bound() time.Duration {
	if t.leaf {
		return TestBound
	}
	return SetupBound
}

// Key names the test the way the report prints it.
func (t TestResult) Key() string {
	return t.Level + " " + shortPackage(t.Package) + "." + t.Name
}

func shortPackage(p string) string {
	if i := strings.Index(p, "/internal/"); i >= 0 {
		return p[i+1:]
	}
	if i := strings.Index(p, "/cmd/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

type event struct {
	Action  string  `json:"Action"`
	Package string  `json:"Package"`
	Test    string  `json:"Test"`
	Output  string  `json:"Output"`
	Elapsed float64 `json:"Elapsed"`
}

// ReadResults reads one `go test -json` stream. A line that is not test
// JSON, or a stream with no test result at all, is an error (TST-011).
func ReadResults(level string, r io.Reader) ([]TestResult, error) {
	byKey := map[string]*TestResult{}
	var order []string
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1024*1024), 16*1024*1024)
	n := 0
	for sc.Scan() {
		n++
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		var e event
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil || e.Action == "" {
			return nil, fmt.Errorf("%s results, line %d is not test JSON", level, n)
		}
		if e.Test == "" {
			continue
		}
		k := e.Package + "\x00" + e.Test
		t, ok := byKey[k]
		if !ok {
			t = &TestResult{Level: level, Package: e.Package, Name: e.Test}
			byKey[k] = t
			order = append(order, k)
		}
		record(t, e)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	out := make([]TestResult, 0, len(order))
	for _, k := range order {
		if t := byKey[k]; t.Outcome != "" {
			out = append(out, *t)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s results hold no test result", level)
	}
	markLeaves(out)
	return out, nil
}

// markerLine is the line req.Covers writes through t.Log: the file:line
// prefix go test adds, then the marker. "REQ-ID:" anywhere else in a test's
// output (a message quoting it, a log of a fixture) is not a claim.
var markerLine = regexp.MustCompile(`^\s*[\w.-]+\.go:\d+: ` + regexp.QuoteMeta(Marker) + `(.*)$`)

func record(t *TestResult, e event) {
	switch e.Action {
	case "pause":
		t.parallel = true
	case "output":
		if m := markerLine.FindStringSubmatch(strings.TrimRight(e.Output, "\n")); m != nil {
			t.IDs = append(t.IDs, strings.Fields(m[1])...)
		}
	case "pass", "fail", "skip":
		if t.Outcome != "fail" { // one failure of several runs is a failure
			t.Outcome = e.Action
		}
		t.took = append(t.took, time.Duration(e.Elapsed*float64(time.Second)))
		t.Elapsed = pace.Median(t.took)
	}
}

// markLeaves flags the tests without subtests, and reckons what each other one
// took itself at the least: a parent's elapsed time holds its subtests', and
// thousands of short ones are printed as none. A subtest's own
// name may hold a slash (TestP runs "open/roads"), and then TestP/open is no
// test: a parent is the longest part of a name before a slash that is a test.
func markLeaves(ts []TestResult) {
	at := map[string]int{}
	for i := range ts {
		at[ts[i].Package+"\x00"+ts[i].Name] = i
		ts[i].leaf = true
	}
	children := map[int][]int{}
	for i, t := range ts {
		for end := strings.LastIndexByte(t.Name, '/'); end >= 0; end = strings.LastIndexByte(t.Name[:end], '/') {
			if p, ok := at[t.Package+"\x00"+t.Name[:end]]; ok {
				ts[p].leaf = false
				children[p] = append(children[p], i)
				break
			}
		}
	}
	for p, subs := range children {
		for run, own := range ts[p].took {
			for _, i := range subs {
				if !ts[i].parallel && run < len(ts[i].took) {
					own -= ts[i].took[run] + pace.Rounded
				}
			}
			ts[p].own = append(ts[p].own, max(own, 0))
		}
	}
}

// sortTests orders tests by their printed key.
func sortTests(ts []TestResult) {
	sort.Slice(ts, func(i, j int) bool { return ts[i].Key() < ts[j].Key() })
}
