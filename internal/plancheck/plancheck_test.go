package plancheck

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

type object = map[string]any

// answer is a read of 300 s with the statements given.
func answer(statements ...object) object {
	list := []any{}
	for _, s := range statements {
		list = append(list, s)
	}
	return object{"data": object{"window": object{"seconds": 300.0, "from": "2026-12-25T10:00:00.123456789Z", "to": "2026-12-25T10:05:00Z"}, "statements": list}}
}

// called is a sound statement with 100 calls of 1 ms, changed by the pairs
// of field and value.
func called(name string, change ...any) object {
	s := object{
		"name": name, "queryId": "7", "since": "2026-12-25T10:00:00Z", "held": true, "calls": 100.0, "plans": 2.0, "planMs": 1.0, "execMs": 100.0,
		"rows": 5.0, "sharedBlocksRead": 0.0, "tempBlocksRead": 0.0, "tempBlocksWritten": 0.0,
		"plan": []any{object{"type": "Index Scan", "relation": "public.t"}}, "seqScans": []any{}, "explainError": nil,
	}
	for i := 0; i < len(change); i += 2 {
		s[change[i].(string)] = change[i+1]
	}
	return s
}

func scans(relation string, size, rows any) []any {
	return []any{object{"relation": relation, "bytes": size, "rows": rows}}
}

func text(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// small is a list of two statements of one operation (its limit 120 ms):
// api_a, budgeted 3 ms and so the floor of 5, and api_b, which too few calls
// measured.
func small() *List {
	return &List{
		Comment:    "a <list>",
		Endpoints:  map[string]*Endpoint{"/v1/x": {P95Ms: 120, Statements: []string{"api_a", "api_b"}}, "/v1/none": {P95Ms: 40, NoStatements: "no SQL"}},
		Statements: map[string]*Statement{"api_a": {Text: "aa", QueryID: "7", MeanMs: 1, Enough: true, From: "f"}, "api_b": {Text: "bb", QueryID: "7", MeanMs: 1, From: "f"}},
	}
}

func check(t *testing.T, l *List, read string, args ...string) (int, string) {
	t.Helper()
	var out, errs bytes.Buffer
	code := Command(append([]string{"-api-version", "v1.2.3"}, args...), "1.2.3", l.Render(), strings.NewReader(read), &out, &errs)
	return code, out.String() + errs.String()
}

func TestEveryRuleOfThePlanCheck(t *testing.T) {
	req.Covers(t, "NFR-PERF-003")
	a := func(change ...any) object { return called("api_a", change...) }
	b := called("api_b")
	for name, c := range map[string]struct {
		a, b object
		list func(*List)
		args []string
		code int
		want []string
	}{
		"green": {a: a(), b: b, code: Green, want: []string{
			"window 300 s, 2026-12-25T10:00:00.123456789Z to 2026-12-25T10:05:00Z",
			"  api_a                                        100        2       2.0 %        0.0        0.3           1.0\n",
			"✓ api plan gate: 2 endpoint(s), no statement re-planned on most of its calls, no large scan, no temp blocks; the 2 judged inside their budgets, 0 under 30 calls",
		}},
		"its own span":                  {a: a("since", "2026-12-25T10:04:50Z"), b: b, code: Green, want: []string{"0.1       10.0           1.0\n"}},
		"a span of no time is a second": {a: a("since", "2026-12-25T10:05:00Z"), b: b, code: Green, want: []string{"1.0      100.0           1.0\n"}},
		// 1: planned again
		"planned on over half of 200 calls":     {a: a("calls", 200.0, "plans", 101.0), b: b, code: Red, want: []string{"✗ /v1/x api_a: re-planned 50.5 % (101 plans in 200 calls), over the 50.0 % allowed\n", "✗ api plan gate: 1 problem(s)\n"}},
		"planned on half":                       {a: a("calls", 200.0, "plans", 100.0), b: b, code: Green},
		"planned on every one of 199 calls":     {a: a("calls", 199.0, "plans", 199.0), b: b, code: Green},
		"the floor of the calls is a setting":   {a: a("plans", 100.0), b: b, args: []string{"-replan-min-calls", "100"}, code: Red, want: []string{"re-planned 100.0 %"}},
		"the share is a setting, none included": {a: a("calls", 200.0, "plans", 1.0), b: b, args: []string{"-replan-max-share", "0"}, code: Red, want: []string{"re-planned 0.5 % (1 plans in 200 calls), over the 0.0 % allowed"}},
		// 2: its plan
		"a scan of more rows than the limit": {a: a("seqScans", scans("public.big", 1.0, 10001.0)), b: b, code: Red, want: []string{"✗ /v1/x api_a: sequential scan on public.big (10001 rows)\n"}},
		"a scan of a statement without a call": {a: a("calls", 0.0, "seqScans", scans("public.big", 1.0, 10001.0)), b: b, code: Red, want: []string{
			"sequential scan on public.big (10001 rows)\n", "  api_a                                          0  not exercised in the window\n", "  1 statement(s) not exercised in the window: plans judged, figures not\n",
		}},
		"a scan at the limit":                            {a: a("seqScans", scans("public.big", 1.0, 10000.0)), b: b, code: Green},
		"no estimate, and too small to hold the limit":   {a: a("seqScans", scans("public.big", 279999.0, nil)), b: b, code: Green},
		"no estimate, and large enough to hold it":       {a: a("seqScans", scans("public.big", 280000.0, nil)), b: b, code: Unchecked, want: []string{"? /v1/x api_a: sequential scan on public.big of unknown size (rows: null), not judged\n", "✗ api plan gate: could not check — 1 finding(s) not judged\n"}},
		"no size, whatever the estimate":                 {a: a("seqScans", scans("public.big", nil, 5.0)), b: b, code: Unchecked, want: []string{"of unknown size (bytes: null)"}},
		"an unknown size does not hide the time":         {a: a("seqScans", scans("public.big", nil, 5.0), "execMs", 600.0), b: b, code: Red, want: []string{"exec 6.0 ms per call, over its budget of 5 ms", "? /v1/x api_a"}},
		"a failed explain":                               {a: a("explainError", "permission denied"), b: b, code: Unchecked, want: []string{"its last explain failed (permission denied), not judged"}},
		"no plan":                                        {a: a("plan", []any{}), b: b, code: Unchecked, want: []string{"no plan explained yet (an empty plan), not judged"}},
		"temp blocks read":                               {a: a("tempBlocksRead", 1.0), b: b, code: Red, want: []string{"✗ /v1/x api_a: 1 temp blocks (1 read, 0 written)"}},
		"temp blocks written, of a statement seldom run": {a: a(), b: called("api_b", "calls", 1.0, "execMs", 1.0, "tempBlocksWritten", 2.0), code: Red, want: []string{"✗ /v1/x api_b: 2 temp blocks (0 read, 2 written)"}},
		// 3: its time
		"at its budget":   {a: a("execMs", 500.0), b: b, code: Green},
		"over its budget": {a: a("execMs", 501.0), b: b, code: Red, want: []string{"✗ /v1/x api_a: exec 5.0 ms per call, over its budget of 5 ms\n"}},
		"at the class limit of one little measured": {a: a(), b: called("api_b", "execMs", 12000.0), code: Green},
		"over the class limit":                      {a: a(), b: called("api_b", "execMs", 12025.0), code: Red, want: []string{"✗ /v1/x api_b: exec 120.3 ms per call, over its budget of 120 ms"}},
		"too few calls for a mean": {a: a("calls", 29.0, "execMs", 150.0), b: b, code: Green, want: []string{
			"5.2  not judged (29 calls)\n", "  1 statement(s) not judged on their exec ms per call, under the 30 calls asked: api_a\n", "the 1 judged inside their budgets, 1 under 30 calls",
		}},
		"too few calls, and over the budget of enough": {a: a("calls", 29.0, "execMs", 150.5), b: b, code: Red, want: []string{"✗ /v1/x api_a: exec 150.5 ms in 29 calls, over its budget 5 ms × 30 calls"}},
		"30 calls are enough":                          {a: a("calls", 30.0, "execMs", 151.0), b: b, code: Red, want: []string{"exec 5.0 ms per call"}},
		"the calls are a setting":                      {a: a("calls", 3.0, "execMs", 15.5), b: b, args: []string{"-min-calls", "3"}, code: Red, want: []string{"✗ /v1/x api_a: exec 5.2 ms per call, over its budget of 5 ms"}},
		"figures the database does not hold":           {a: a("held", false), b: b, code: Unchecked, want: []string{"? /v1/x api_a: the database holds no statistics for it at the window's end (held: false), not judged", "  api_a                                        100\n"}},
		"figures of the newest sample alone":           {a: a("since", nil), b: b, code: Unchecked, want: []string{"so its figures are zero (since: null), not judged"}},
		"not held and not called":                      {a: a("held", false, "calls", 0.0), b: b, code: Green},
		// 4: the list is whole
		"a listed statement that is not reported": {a: a(), b: called("api_a_twin"), list: func(l *List) {
			l.Statements["api_a_twin"] = &Statement{Text: "t"}
			l.Endpoints["/v1/x"].Statements = append(l.Endpoints["/v1/x"].Statements, "api_a_twin")
		}, code: Red, want: []string{"✗ /v1/x api_b: the API reports no such statement"}},
		"a reported one that is not listed": {a: a(), b: b, list: func(l *List) {
			delete(l.Statements, "api_b")
			l.Endpoints["/v1/x"].Statements = []string{"api_a"}
		}, code: Red, want: []string{"✗ (unlisted) api_b: the API reports it, and the statement list has no entry for it"}},
		"the twin is reported": {a: a(), b: called("api_b_folded"), list: func(l *List) {
			l.Statements["api_b_folded"] = &Statement{Text: "t", TwinOf: "api_b"}
			l.Endpoints["/v1/x"].Statements = append(l.Endpoints["/v1/x"].Statements, "api_b_folded")
		}, code: Green},
		"the statement is reported, not its twin": {a: a(), b: b, list: func(l *List) {
			l.Statements["api_b_folded"] = &Statement{Text: "t", TwinOf: "api_b"}
			l.Endpoints["/v1/x"].Statements = append(l.Endpoints["/v1/x"].Statements, "api_b_folded")
		}, code: Green},
		// what no operation runs
		"no operation runs it, no read measured it, and 30 calls": {a: a(), b: called("api_b", "calls", 30.0, "execMs", 60.0), list: func(l *List) {
			l.Endpoints["/v1/x"].Statements = []string{"api_a"}
			l.Endpoints[Background] = &Endpoint{Statements: []string{"api_b"}}
		}, code: Unchecked, want: []string{"? (background) api_b: exec 2.0 ms per call in 30 calls and no budget: no read has measured it, not judged\n", "✗ api plan gate: could not check — 1 finding(s) not judged"}},
		"no operation runs it, and no read measured it": {a: a(), b: called("api_b", "calls", 29.0, "execMs", 1e6), list: func(l *List) {
			l.Endpoints["/v1/x"].Statements = []string{"api_a"}
			l.Endpoints[Background] = &Endpoint{Statements: []string{"api_b"}}
		}, code: Green, want: []string{"  1 statement(s) no operation runs, not measured yet, not judged on their exec ms per call: api_b\n", "the 1 judged inside their budgets, 0 under 30 calls and 1 not measured yet"}},
		"its plan is judged all the same": {a: a(), b: called("api_b", "seqScans", scans("public.big", 1.0, 10001.0)), list: func(l *List) {
			l.Endpoints["/v1/x"].Statements = []string{"api_a"}
			l.Endpoints[Background] = &Endpoint{Statements: []string{"api_b"}}
		}, code: Red, want: []string{"✗ (background) api_b: sequential scan on public.big"}},
		"no operation runs it, and a read measured it": {a: a("execMs", 501.0), b: b, list: func(l *List) {
			l.Endpoints["/v1/x"].Statements = []string{"api_b"}
			l.Endpoints[Background] = &Endpoint{Statements: []string{"api_a"}}
		}, code: Red, want: []string{"✗ (background) api_a: exec 5.0 ms per call, over its budget of 5 ms"}},
		// an idle instance
		"too few of the statements were called": {a: a("calls", 0.0), b: b, args: []string{"-min-exercised", "0.6"}, code: Unchecked, want: []string{"? 1 of 2 listed statement(s) had calls in the window (50.0 %), under the 60.0 % asked: an idle or wrong instance, not judged"}},
		"just enough were called":               {a: a("calls", 0.0), b: b, args: []string{"-min-exercised", "0.5"}, code: Green},
	} {
		t.Run(name, func(t *testing.T) {
			l := small()
			if c.list != nil {
				c.list(l)
			}
			code, out := check(t, l, text(t, answer(c.a, c.b)), c.args...)
			if code != c.code {
				t.Errorf("exit %d, want %d\n%s", code, c.code, out)
			}
			for _, w := range c.want {
				if !strings.Contains(out, w) {
					t.Errorf("no %q in\n%s", w, out)
				}
			}
		})
	}
	_, out := check(t, small(), text(t, answer(a(), b)), "-min-calls", "1", "-window", "1", "-min-exercised", "1", "-replan-min-calls", "1")
	if lines := strings.Split(strings.TrimSpace(out), "\n"); len(lines) != 5 {
		t.Errorf("a sound read has %d lines, want the window, the head, its two statements and the verdict\n%s", len(lines), out)
	}
	if code, out := check(t, small(), text(t, answer())); code != Red || !strings.Contains(out, "0 of 0") {
		t.Errorf("a read of nothing: exit %d\n%s", code, out)
	}
}

func TestAnAcceptedScanIsBoundToWhatWasMeasured(t *testing.T) {
	plan := []any{object{"type": "Seq Scan", "relation": "public.big"}, object{"type": "Limit", "relation": nil}}
	l := small()
	l.AcceptedScans = Scans{Measured: "2026-12-01", Scans: []*Scan{{Statement: "api_a", Relation: "public.big", QueryID: "7", Kind: "one-row", Why: "a probe", Evidence: "e",
		Plan: planPrint([]node{{"Seq Scan", "public.big"}, {"Limit", ""}}), MeanMs: 1, MaxMs: 2}}}
	big := scans("public.big", 1.0, 20000.0)
	for name, c := range map[string]struct {
		a    object
		code int
		want string
	}{
		"the text measured":                 {called("api_a", "seqScans", big), Green, "  1 large scan(s) accepted (measured 2026-12-01, each on its queryId): api_a public.big (one-row: a probe)\n"},
		"another relation":                  {called("api_a", "seqScans", scans("public.other", 1.0, 20000.0)), Red, "sequential scan on public.other (20000 rows)\n"},
		"a new text, plan and cost as then": {called("api_a", "seqScans", big, "queryId", "8", "plan", plan, "execMs", 200.0), Green, "a probe, measured on queryId 7, the text changed and the plan did not)"},
		"a new text, dearer":                {called("api_a", "seqScans", big, "queryId", "8", "plan", plan, "execMs", 201.0), Red, "✗ /v1/x api_a: sequential scan on public.big (20000 rows), accepted for queryId 7 and the API runs 8: the statement changed, measure the scan again (2.0 ms per call is over the 2 ms it may take)"},
		"a new text, another plan":          {called("api_a", "seqScans", big, "queryId", "8"), Red, "measure the scan again (its plan is another)"},
		"a new text, not called":            {called("api_a", "seqScans", big, "queryId", "8", "plan", plan, "calls", 0.0), Red, "(no call in the window, cost unknown)"},
		"a new text, no figures":            {called("api_a", "seqScans", big, "queryId", "8", "plan", plan, "held", false), Red, "(no call in the window, cost unknown)"},
		"no queryId":                        {called("api_a", "seqScans", big, "queryId", nil, "plan", plan), Red, "the API runs no queryId: the statement changed, measure the scan again (the read gives no queryId)"},
	} {
		t.Run(name, func(t *testing.T) {
			if code, out := check(t, l, text(t, answer(c.a, called("api_b")))); code != c.code || !strings.Contains(out, c.want) {
				t.Errorf("exit %d, want %d and %q\n%s", code, c.code, c.want, out)
			}
		})
	}
}

func TestAPlansFingerprintDoesNotSeeTheDay(t *testing.T) {
	day := func(d ...string) string {
		plan := []node{{"Append", ""}}
		for _, x := range d {
			plan = append(plan, node{"Index Scan", "public.ticks_" + x})
		}
		return planPrint(plan)
	}
	if day("20261224", "20261225") != day("20261226") {
		t.Error("the partitions of other days are another plan")
	}
	index := node{"Index Scan", "public.t"}
	for name, other := range map[string][]node{
		"a table read twice":      {index, index},
		"another node":            {{"Seq Scan", "public.t"}},
		"another table":           {{"Index Scan", "public.u"}},
		"a partition, no table":   {{"Index Scan", "public.t_20261225"}},
		"a node with no relation": {{"Index Scan", ""}},
	} {
		if planPrint(other) == planPrint([]node{index}) {
			t.Errorf("%s is the same plan", name)
		}
	}
	// The form the scans already accepted were fingerprinted in: sha256 of "Seq Scan public.t\nLimit -".
	if got := planPrint([]node{{"Seq Scan", "public.t"}, {"Limit", ""}}); got != short("Seq Scan public.t\nLimit -") || len(got) != 16 {
		t.Errorf("print %q", got)
	}
}

func TestABudgetNeverLoosensUnmeasured(t *testing.T) {
	l := &List{Endpoints: map[string]*Endpoint{"/p": {P95Ms: 120}, Background: {}}, Statements: map[string]*Statement{
		"measured":  {MeanMs: 10.0333, Enough: true},
		"floor":     {MeanMs: 1, Enough: true},
		"dear":      {MeanMs: 41, Enough: true},
		"few":       {MeanMs: 1},
		"none":      {},
		"changed":   {MeanMs: 10.0333, Enough: true, Remeasure: "a new join"},
		"capped":    {MeanMs: 10.0333, Enough: true, Cap: &Cap{MaxMs: 9}},
		"loose cap": {MeanMs: 10.0333, Enough: true, Cap: &Cap{MaxMs: 90}},
		"cap alone": {Cap: &Cap{MaxMs: 9}},
		"kept":      {MeanMs: 1, Enough: true, Background: &Figures{MeanMs: 100.1, P95Ms: 250}},
		"kept p95":  {Background: &Figures{MeanMs: 100, P95Ms: 300.5}},
		"kept low":  {Background: &Figures{MeanMs: 1}},
		"kept set":  {Background: &Figures{MeanMs: 41, P95Ms: 90, BudgetMs: 60}},
		"successor": {Successor: &Successor{Budgets: map[string]float64{"/p": 14, Background: 15}}},
	}}
	for name, want := range map[string][2]float64{ // under the operation, and where no operation runs it; 0 is none
		"measured": {31, 31}, "floor": {5, 5}, "dear": {120, 123}, "few": {120, 0}, "none": {120, 0}, "changed": {120, 0}, "capped": {9, 9}, "loose cap": {31, 31},
		"cap alone": {9, 9}, "kept": {301, 301}, "kept p95": {301, 301}, "kept low": {5, 5}, "kept set": {60, 60}, "successor": {14, 15},
	} {
		for i, path := range []string{"/p", Background} {
			got := 0.0
			if b := l.Budget(path, name); b != nil {
				got = *b
			}
			if got != want[i] {
				t.Errorf("%s under %s: %v ms, want %v", name, path, got, want[i])
			}
		}
	}
}

func TestAReadOfAnotherFormIsNoPass(t *testing.T) {
	good := text(t, answer(called("api_a"), called("api_b")))
	field := func(k string, v any) string { return text(t, answer(called("api_a", k, v), called("api_b"))) }
	bad := map[string]string{
		"not JSON": "x", "no object": "[]", "no data": "{}", "no window": `{"data":{"statements":[]}}`,
		"no statements":         `{"data":{"window":{"seconds":1,"from":"2026-12-25T10:00:00Z","to":"2026-12-25T10:00:00Z"}}}`,
		"window of 0":           strings.Replace(good, `"seconds":300`, `"seconds":0`, 1),
		"a from that is none":   strings.Replace(good, "2026-12-25T10:00:00.123456789Z", "today", 1),
		"a statement twice":     text(t, answer(called("api_a"), called("api_a"))),
		"a statement no object": `{"data":{"window":{"seconds":1,"from":"2026-12-25T10:00:00Z","to":"2026-12-25T10:00:00Z"},"statements":[1]}}`,
		"no name":               field("name", ""), "held no boolean": field("held", "yes"), "calls below 0": field("calls", -1.0), "since no time": field("since", "soon"),
		"a node no object": field("plan", []any{1.0}), "a node without a type": field("plan", []any{object{"relation": nil}}), "a node without its relation": field("plan", []any{object{"type": "Limit"}}),
		"a scan without a relation": field("seqScans", []any{object{"bytes": 1.0, "rows": 1.0}}), "a scan without rows": field("seqScans", []any{object{"relation": "public.t", "bytes": 1.0}}),
		"a window too short": strings.Replace(good, `"seconds":300`, `"seconds":299`, 1),
	}
	for k := range called("api_a") {
		s := called("api_a")
		delete(s, k)
		bad["without "+k] = text(t, answer(s, called("api_b")))
	}
	for name, read := range bad {
		if code, out := check(t, small(), read); code != Unchecked || !strings.HasPrefix(out, "✗ api plan gate: could not check — ") {
			t.Errorf("%s: exit %d\n%s", name, code, out)
		}
	}
	if code, out := check(t, small(), strings.Replace(good, `"seconds":300`, `"seconds":60`, 1), "-window", "60"); code != Green {
		t.Errorf("a shorter window that was asked for: exit %d\n%s", code, out)
	}
	r, err := ParseRead([]byte(good))
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Seen(); len(got) != 2 || got[0] != (Seen{Name: "api_a", QueryID: "7", From: "2026-12-25T10:00:00.123456789Z", Calls: 100, ExecMs: 100}) {
		t.Errorf("seen %+v", got)
	}
}

func TestTheCommandsInputs(t *testing.T) {
	good := text(t, answer(called("api_a"), called("api_b")))
	file := filepath.Join(t.TempDir(), "read.json")
	if err := os.WriteFile(file, []byte(good), 0o600); err != nil {
		t.Fatal(err)
	}
	list := small().Render()
	for name, c := range map[string]struct {
		args    []string
		version string
		list    []byte
		code    int
		want    string
	}{
		"a file":            {[]string{"-api-version", "1.2.3", "-read", file}, "v1.2.3", list, Green, "✓"},
		"no such file":      {[]string{"-api-version", "1.2.3", "-read", file + "x"}, "1.2.3", list, Unchecked, "no such file"},
		"an unreadable one": {[]string{"-api-version", "1.2.3"}, "1.2.3", list, Unchecked, "broken"},
		"another version":   {[]string{"-api-version", "v1.2.4", "-read", file}, "1.2.3", list, Unchecked, "the statement list is of viafrei-api 1.2.3, the read of 1.2.4"},
		"no version":        {[]string{"-read", file}, "1.2.3", list, Unchecked, "-api-version must be the version"},
		"no release":        {[]string{"-api-version", "v1.2.3", "-read", file}, "dev", list, Unchecked, "no release version"},
		"no list":           {[]string{"-api-version", "v1.2.3", "-read", file}, "1.2.3", nil, Unchecked, "the statement list"},
		"a list of nothing": {[]string{"-api-version", "v1.2.3", "-read", file}, "1.2.3", []byte("{}"), Unchecked, "no endpoint"},
		"an argument":       {[]string{"-api-version", "v1.2.3", "read"}, "1.2.3", list, Unchecked, `unknown argument "read"`},
		"no such flag":      {[]string{"-x"}, "1.2.3", list, Unchecked, "not defined"},
		"window 0":          {[]string{"-window", "0"}, "1.2.3", list, Unchecked, "-window"},
		"window 301":        {[]string{"-window", "301"}, "1.2.3", list, Unchecked, "-window"},
		"window 1.5":        {[]string{"-window", "1.5"}, "1.2.3", list, Unchecked, "-window"},
		"exercised 0":       {[]string{"-min-exercised", "0"}, "1.2.3", list, Unchecked, "-min-exercised"},
		"exercised NaN":     {[]string{"-min-exercised", "NaN"}, "1.2.3", list, Unchecked, "-min-exercised"},
		"exercised 1.1":     {[]string{"-min-exercised", "1.1"}, "1.2.3", list, Unchecked, "-min-exercised"},
		"calls 0":           {[]string{"-min-calls", "0"}, "1.2.3", list, Unchecked, "-min-calls"},
		"calls Inf":         {[]string{"-min-calls", "Inf"}, "1.2.3", list, Unchecked, "-min-calls"},
		"replan calls 0.5":  {[]string{"-replan-min-calls", "0.5"}, "1.2.3", list, Unchecked, "-replan-min-calls"},
		"replan share 1":    {[]string{"-replan-max-share", "1"}, "1.2.3", list, Unchecked, "-replan-max-share"},
		"replan share -1":   {[]string{"-replan-max-share", "-1"}, "1.2.3", list, Unchecked, "-replan-max-share"},
	} {
		var out, errs bytes.Buffer
		if code := Command(c.args, c.version, c.list, iotest.ErrReader(os.ErrClosed), &out, &errs); code != c.code || !strings.Contains(strings.Replace(out.String()+errs.String(), "file already closed", "broken", 1), c.want) {
			t.Errorf("%s: exit %d, want %d and %q\n%s%s", name, code, c.code, c.want, out.String(), errs.String())
		}
	}
}

func TestAListThatLetsAStatementPassIsRefused(t *testing.T) {
	scan := func(change func(*Scan)) func(*List) {
		return func(l *List) {
			x := &Scan{Statement: "api_a", Relation: "public.t", QueryID: "7", Kind: "rare", Why: "w", Evidence: "e", Basis: "b", RemovedBy: "r", Plan: "p", MeanMs: 1, MaxMs: 2}
			change(x)
			l.AcceptedScans = Scans{Measured: "m", Scans: []*Scan{x}}
		}
	}
	a := func(change func(*Statement)) func(*List) { return func(l *List) { change(l.Statements["api_a"]) } }
	kept := func(f Figures) func(*List) { return a(func(s *Statement) { s.Background = &f }) }
	for name, c := range map[string]struct {
		change func(*List)
		want   string // empty: it is a sound list
	}{
		"sound":                    {func(*List) {}, ""},
		"sound, with a scan":       {scan(func(*Scan) {}), ""},
		"sound, kept":              {kept(Figures{MeanMs: 41, P95Ms: 90, BudgetMs: 123, BudgetBasis: "b"}), ""},
		"sound, kept at the floor": {kept(Figures{MeanMs: 41, BudgetMs: 5, BudgetBasis: "b"}), ""},
		"sound, kept at no cost":   {kept(Figures{}), ""},
		"sound, a successor of 1 ms": {a(func(s *Statement) {
			*s = Statement{Text: "a", Successor: &Successor{Basis: "b", Replaces: []string{"api_z"}, Budgets: map[string]float64{"/v1/x": 1}}}
		}), ""},
		"no statement":              {func(l *List) { l.Statements = nil }, "no endpoint or no statement"},
		"an operation that is null": {func(l *List) { l.Endpoints["/v1/none"] = nil }, "/v1/none: no entry"},
		"a scan that is null":       {func(l *List) { l.AcceptedScans = Scans{Measured: "m", Scans: []*Scan{nil}} }, "acceptedScans.scans[0] is null"},
		"no reason":                 {func(l *List) { l.Endpoints["/v1/none"].NoStatements = " " }, "/v1/none: it lists statements or says why"},
		"a reason and statements":   {func(l *List) { l.Endpoints["/v1/x"].NoStatements = "none" }, "/v1/x: it lists statements or says why"},
		"no limit":                  {func(l *List) { l.Endpoints["/v1/x"].P95Ms = 0 }, "/v1/x: no latency class limit"},
		"a name without an entry":   {func(l *List) { delete(l.Statements, "api_b") }, "/v1/x: api_b has no entry"},
		"an entry nowhere":          {func(l *List) { l.Statements["api_c"] = &Statement{Text: "c"} }, "api_c: under no endpoint"},
		"no text":                   {a(func(s *Statement) { s.Text = "" }), "api_a: no text fingerprint"},
		"ms below 0":                {a(func(s *Statement) { s.MeanMs = -1 }), "a figure below 0"},
		"enough of no read":         {a(func(s *Statement) { s.From, s.MeanMs = "", 0 }), "figures without the read they are from"},
		"time of no read":           {a(func(s *Statement) { s.From, s.Enough = "", false }), "figures without the read they are from"},
		"a queryId that is none":    {a(func(s *Statement) { s.QueryID = "x" }), "its queryId is not"},
		"a twin of nothing":         {a(func(s *Statement) { s.TwinOf = "api_z" }), "api_a: the twin of api_z, which has no entry"},
		"a cap of 0":                {a(func(s *Statement) { s.Cap = &Cap{Basis: "b"} }), "a cap needs"},
		"a cap without a basis":     {a(func(s *Statement) { s.Cap = &Cap{MaxMs: 1} }), "a cap needs"},
		"kept below 0":              {kept(Figures{MeanMs: -1}), "a figure below 0"},
		"kept p95 below 0":          {kept(Figures{P95Ms: -1}), "a figure below 0"},
		"kept, looser":              {kept(Figures{MeanMs: 41, BudgetMs: 124, BudgetBasis: "b"}), "may only tighten, from 5 to 123 ms"},
		"kept, under the floor":     {kept(Figures{MeanMs: 41, BudgetMs: 4, BudgetBasis: "b"}), "may only tighten"},
		"kept, no basis":            {kept(Figures{MeanMs: 41, BudgetMs: 60}), "may only tighten"},
		"a successor of none":       {a(func(s *Statement) { s.Successor = &Successor{Basis: "b"} }), "a successor needs"},
		"a successor of itself":     {a(func(s *Statement) { s.Successor = &Successor{Basis: "b", Replaces: []string{"api_a"}} }), "a successor needs"},
		"a successor, no basis":     {a(func(s *Statement) { s.Successor = &Successor{Replaces: []string{"api_z"}} }), "a successor needs"},
		"a successor, measured":     {a(func(s *Statement) { s.Successor = &Successor{Basis: "b", Replaces: []string{"api_z"}} }), "that is measured carries no budget"},
		"a successor, no budget": {a(func(s *Statement) {
			*s = Statement{Text: "a", Successor: &Successor{Basis: "b", Replaces: []string{"api_z"}}}
		}), "a successor without a budget under /v1/x"},
		"scans of no day":          {func(l *List) { scan(func(*Scan) {})(l); l.AcceptedScans.Measured = "" }, "does not say when"},
		"a scan of no statement":   {scan(func(x *Scan) { x.Statement = "api_z" }), "api_z has no entry"},
		"a scan of no relation":    {scan(func(x *Scan) { x.Relation = "" }), "has no relation"},
		"a scan without why":       {scan(func(x *Scan) { x.Why = "" }), "has no why"},
		"a scan without evidence":  {scan(func(x *Scan) { x.Evidence = "" }), "has no evidence"},
		"a scan without its plan":  {scan(func(x *Scan) { x.Plan = "" }), "has no plan"},
		"a scan without a queryId": {scan(func(x *Scan) { x.QueryID = "" }), "its queryId is not"},
		"a scan of another kind":   {scan(func(x *Scan) { x.Kind = "fine" }), "kind fine is not one of never-executed, one-row, whole-table, rare"},
		"a rare one, no basis":     {scan(func(x *Scan) { x.Basis = "" }), "a rare scan needs"},
		"a rare one that stays":    {scan(func(x *Scan) { x.RemovedBy = "" }), "a rare scan needs"},
		"a scan without a limit":   {scan(func(x *Scan) { x.MaxMs = 0 }), "has no maxMs"},
		"a scan twice": {func(l *List) {
			scan(func(*Scan) {})(l)
			l.AcceptedScans.Scans = append(l.AcceptedScans.Scans, l.AcceptedScans.Scans[0])
		}, "api_a public.t is accepted twice"},
	} {
		l := small()
		c.change(l)
		back, err := ParseList(l.Render())
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case c.want == "" && !bytes.Equal(back.Render(), l.Render()):
			t.Errorf("%s: read back as another list", name)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	if _, err := ParseList([]byte(`{"budget": 1}`)); err == nil {
		t.Error("a field the list does not know is read")
	}
}

func TestAChangedTypeIsAChangedText(t *testing.T) {
	prints := []string{Fingerprint("select $1", []string{"text"}), Fingerprint("select $1", []string{"int"}), Fingerprint("select  $1", []string{"text"})}
	slices.Sort(prints)
	if len(slices.Compact(prints)) != 3 {
		t.Errorf("fingerprints %v", prints)
	}
}
