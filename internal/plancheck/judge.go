// Package plancheck judges the plans and the time of the API's named
// statements on a running installation, from one answer of its own operation
// listStatementStats (GET /v1/ops/statements), against the list of
// statements this build was made with (statements.json, written by
// `make plan-list`). `viafrei-api plan-check` runs it; it asks nothing of the
// network or of a database.
//
// The rules, over the read's one window, for every statement under every
// endpoint that can run it:
//
//  1. Planned again: a statement with at least Rules.ReplanMinCalls calls is
//     red when more than Rules.ReplanMaxShare of them were planned. A plan on
//     every call is the defect; a live database plans again in groups after
//     a table is analysed and on each connection's first calls.
//  2. Its plan: a sequential scan of a relation of more than seqScanMaxRows
//     rows is red unless the list accepts it, and so are temp blocks. An
//     accepted scan is bound to the queryId it was measured on. When the text
//     has changed it still holds if the plan is the one measured and the mean
//     of the window's calls is within the scan's maxMs.
//  3. Its time: over the statement's budget per call is red, judged from
//     Rules.MinCalls calls on; under them it is red when the total alone is
//     over the budget of that many calls.
//  4. The list is whole: a listed statement the read does not report is red
//     (but for a twin whose other form it reports), and so is a reported one
//     the list does not hold.
//
// A budget (List.Budget) is 3 times the mean of production's read, at least
// 5 ms and at most the p95 of the operation's latency class; the class limit
// alone when that read held too few calls. A statement no operation runs and
// no read has measured has none: its plan is judged and the report names it,
// and from Rules.MinCalls calls on its time cannot be judged.
//
// What cannot be judged is never a pass: a statement with calls whose figures
// the database does not hold, a plan that is missing or failed, a scan of
// unknown size, or a read in which under Rules.MinExercised of the listed
// statements were called.
package plancheck

import (
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	// seqScanMaxRows is the largest relation a statement may scan whole.
	seqScanMaxRows = 10_000
	// minRowBytes is the least a heap row takes: its header (24 bytes,
	// aligned) and its line pointer (4). A relation smaller than
	// seqScanMaxRows of them cannot hold more rows than the limit, whatever
	// the planner knows of it.
	minRowBytes = 28
)

// The exits of the check.
const (
	Green     = 0
	Red       = 1
	Unchecked = 2
)

// Rules are the check's settings.
type Rules struct {
	MinExercised, MinCalls, ReplanMinCalls, ReplanMaxShare float64
}

// DefaultRules are the settings without a flag. 200 calls and a half stand
// above the plans a sound database makes in one window: 16 connections with
// five custom plans and a new generic one each are 96.
var DefaultRules = Rules{MinExercised: 0.25, MinCalls: 30, ReplanMinCalls: 200, ReplanMaxShare: 0.5}

// Verdict is the check's exit and its report.
type Verdict struct {
	Code  int
	Lines []string
}

func unchecked(err error) Verdict {
	return Verdict{Unchecked, []string{"✗ api plan gate: could not check — " + err.Error()}}
}

type judgement struct {
	list                 *List
	read                 *Read
	rules                Rules
	red, unjudged, lines []string
	idle, exercised, few map[string]bool
	unmeasured           map[string]bool
	accepted             map[string]string
}

// Judge judges the read against the list.
func Judge(l *List, r *Read, rules Rules) Verdict {
	j := &judgement{
		list: l, read: r, rules: rules,
		lines: []string{
			fmt.Sprintf("  window %s s, %s to %s", plain(r.Seconds), r.From, r.To),
			"  statement                                  calls    plans  re-planned  plan ms/s  exec ms/s  exec ms/call",
		},
		idle: map[string]bool{}, exercised: map[string]bool{}, few: map[string]bool{}, unmeasured: map[string]bool{}, accepted: map[string]string{},
	}
	for _, name := range r.order {
		if l.Statements[name] == nil {
			j.redf("(unlisted)", name, "the API reports it, and the statement list has no entry for it")
		}
	}
	for _, path := range slices.Sorted(maps.Keys(l.Endpoints)) {
		for _, name := range l.Endpoints[path].Statements {
			j.statement(path, name)
		}
	}
	return j.verdict()
}

func (j *judgement) redf(path, name, format string, args ...any) {
	j.red = append(j.red, fmt.Sprintf("✗ %s %s: ", path, name)+fmt.Sprintf(format, args...))
}

func (j *judgement) unjudgedf(path, name, format string, args ...any) {
	j.unjudged = append(j.unjudged, fmt.Sprintf("? %s %s: ", path, name)+fmt.Sprintf(format, args...))
}

// twin reports whether the read holds the other form of a statement of which
// a database serves one: its schema decides which.
func (j *judgement) twin(name string) bool {
	of := j.list.Statements[name].TwinOf
	for n := range j.read.statements {
		if s := j.list.Statements[n]; n == of || s != nil && s.TwinOf == name {
			return true
		}
	}
	return false
}

func (j *judgement) statement(path, name string) {
	s, reported := j.read.statements[name]
	if !reported {
		if !j.twin(name) {
			j.redf(path, name, "the API reports no such statement")
		}
		return
	}
	j.plan(path, s)
	if s.Calls == 0 {
		j.idle[name] = true
		j.lines = append(j.lines, fmt.Sprintf("  %-40s %7s  not exercised in the window", name, "0"))
		return
	}
	j.exercised[name] = true
	if why := s.unheld(); why != "" {
		j.unjudgedf(path, name, "%s, not judged", why)
		j.lines = append(j.lines, fmt.Sprintf("  %-40s %7s", name, plain(s.Calls)))
		return
	}
	j.figures(path, s)
}

// unheld says why the figures of a called statement are none.
func (s stats) unheld() string {
	if !s.Held {
		return "the database holds no statistics for it at the window's end (held: false)"
	}
	if s.Since == nil {
		return "only the newest sample asked for it, so its figures are zero (since: null)"
	}
	return ""
}

// plan is rule 2's scans.
func (j *judgement) plan(path string, s stats) {
	why := s.unplanned()
	for _, w := range why {
		j.unjudgedf(path, s.Name, "%s, not judged", w)
	}
	if len(why) > 0 {
		return
	}
	for _, t := range s.SeqScans {
		if n, _ := t.rows(); n > seqScanMaxRows {
			j.scan(path, s, t.Relation, n)
		}
	}
}

// unplanned says why the plan of a statement cannot be judged; none when it
// can.
func (s stats) unplanned() []string {
	if s.ExplainError != "" {
		return []string{"its last explain failed (" + s.ExplainError + ")"}
	}
	if len(s.Plan) == 0 {
		return []string{"no plan explained yet (an empty plan)"}
	}
	var why []string
	for _, t := range s.SeqScans {
		if _, known := t.rows(); !known {
			what := "rows"
			if t.Bytes == nil {
				what = "bytes"
			}
			why = append(why, fmt.Sprintf("sequential scan on %s of unknown size (%s: null)", t.Relation, what))
		}
	}
	return why
}

// rows is how many rows the scan reads: the planner's estimate; without one
// the most a small relation can hold; else unknown.
func (t seqScan) rows() (float64, bool) {
	if t.Bytes == nil {
		return 0, false
	}
	if t.Rows != nil {
		return *t.Rows, true
	}
	if *t.Bytes < seqScanMaxRows*minRowBytes {
		return math.Floor(*t.Bytes / minRowBytes), true
	}
	return 0, false
}

func (j *judgement) scan(path string, s stats, relation string, rows float64) {
	what := fmt.Sprintf("sequential scan on %s (%s rows)", relation, plain(rows))
	i := slices.IndexFunc(j.list.AcceptedScans.Scans, func(x *Scan) bool { return x.key() == s.Name+" "+relation })
	if i < 0 {
		j.redf(path, s.Name, "%s", what)
		return
	}
	x := j.list.AcceptedScans.Scans[i]
	carried := ""
	if x.QueryID != s.QueryID {
		if why := x.changed(s); why != "" {
			now := s.QueryID
			if now == "" {
				now = "no queryId"
			}
			j.redf(path, s.Name, "%s, accepted for queryId %s and the API runs %s: the statement changed, measure the scan again (%s)", what, x.QueryID, now, why)
			return
		}
		carried = ", measured on queryId " + x.QueryID + ", the text changed and the plan did not"
	}
	j.accepted[x.key()] = x.Kind + ": " + x.Why + carried
}

// changed says why a scan measured on another text of its statement does not
// hold for s; empty when it does.
func (x *Scan) changed(s stats) string {
	if s.QueryID == "" {
		return "the read gives no queryId"
	}
	if planPrint(s.Plan) != x.Plan {
		return "its plan is another"
	}
	if s.Calls == 0 || s.unheld() != "" {
		return "no call in the window, cost unknown"
	}
	if mean := s.ExecMs / s.Calls; mean > x.MaxMs {
		return fmt.Sprintf("%s ms per call is over the %s ms it may take", fixed(mean), plain(x.MaxMs))
	}
	return ""
}

var dayPartition = regexp.MustCompile(`_\d{8}$`)

// planPrint is a plan's fingerprint: each node's type and relation in order.
// Neighbouring reads of one table's day partitions are one node, as they
// change every day. The read says no more of a node: another index of the
// table, another filter or a branch that now runs shows only in the time.
func planPrint(plan []node) string {
	var kept []string
	last := ""
	for _, n := range plan {
		relation := n.Relation
		if relation == "" {
			relation = "-"
		}
		table := dayPartition.ReplaceAllString(relation, "_*")
		text := n.Type + " " + table
		if table == relation || text != last {
			kept = append(kept, text)
		}
		last = text
	}
	return short(strings.Join(kept, "\n"))
}

// figures are rule 1, rule 2's temp blocks and rule 3.
func (j *judgement) figures(path string, s stats) {
	// its own span: since is later than the window's begin for a statement
	// explained anew inside it
	span := max(1, math.Round(float64(j.read.to.UnixMilli()-s.Since.UnixMilli())/1000))
	share, perCall, few := s.Plans/s.Calls, s.ExecMs/s.Calls, s.Calls < j.rules.MinCalls
	line := fmt.Sprintf("  %-40s %7s %8s %11s %10s %10s %13s", s.Name, plain(s.Calls), plain(s.Plans), fixed(share*100)+" %", fixed(s.PlanMs/span), fixed(s.ExecMs/span), fixed(perCall))
	if few {
		line += fmt.Sprintf("  not judged (%s calls)", plain(s.Calls))
	}
	j.lines = append(j.lines, line)
	if s.Calls >= j.rules.ReplanMinCalls && share > j.rules.ReplanMaxShare {
		j.redf(path, s.Name, "re-planned %s %% (%s plans in %s calls), over the %s %% allowed", fixed(share*100), plain(s.Plans), plain(s.Calls), fixed(j.rules.ReplanMaxShare*100))
	}
	if temp := s.TempRead + s.TempWritten; temp > 0 {
		j.redf(path, s.Name, "%s temp blocks (%s read, %s written)", plain(temp), plain(s.TempRead), plain(s.TempWritten))
	}
	budget := j.list.Budget(path, s.Name)
	if budget == nil {
		j.unmeasured[s.Name] = true
		if !few {
			j.unjudged = append(j.unjudged, fmt.Sprintf("? %s %s: exec %s ms per call in %s calls and no budget: no read has measured it, not judged", path, s.Name, fixed(perCall), plain(s.Calls)))
		}
		return
	}
	if !few {
		if perCall > *budget {
			j.redf(path, s.Name, "exec %s ms per call, over its budget of %s ms", fixed(perCall), plain(*budget))
		}
		return
	}
	// over the budget of that many calls, had every missing one cost nothing
	if s.ExecMs > *budget*j.rules.MinCalls {
		j.redf(path, s.Name, "exec %s ms in %s calls, over its budget %s ms × %s calls", fixed(s.ExecMs), plain(s.Calls), plain(*budget), plain(j.rules.MinCalls))
		return
	}
	j.few[s.Name] = true
}

func (j *judgement) verdict() Verdict {
	listed := len(j.idle) + len(j.exercised)
	if share := float64(len(j.exercised)) / math.Max(1, float64(listed)); share < j.rules.MinExercised {
		j.unjudged = append(j.unjudged, fmt.Sprintf("? %d of %d listed statement(s) had calls in the window (%s %%), under the %s %% asked: an idle or wrong instance, not judged",
			len(j.exercised), listed, fixed(share*100), fixed(j.rules.MinExercised*100)))
	}
	if n := len(j.idle); n > 0 {
		j.lines = append(j.lines, fmt.Sprintf("  %d statement(s) not exercised in the window: plans judged, figures not", n))
	}
	if n := len(j.few); n > 0 {
		j.lines = append(j.lines, fmt.Sprintf("  %d statement(s) not judged on their exec ms per call, under the %s calls asked: %s", n, plain(j.rules.MinCalls), names(j.few)))
	}
	if n := len(j.unmeasured); n > 0 {
		j.lines = append(j.lines, fmt.Sprintf("  %d statement(s) no operation runs, not measured yet, not judged on their exec ms per call: %s", n, names(j.unmeasured)))
	}
	if n := len(j.accepted); n > 0 {
		var of []string
		for _, k := range slices.Sorted(maps.Keys(j.accepted)) {
			of = append(of, k+" ("+j.accepted[k]+")")
		}
		j.lines = append(j.lines, fmt.Sprintf("  %d large scan(s) accepted (measured %s, each on its queryId): %s", n, j.list.AcceptedScans.Measured, strings.Join(of, "; ")))
	}
	if len(j.red) > 0 {
		return Verdict{Red, slices.Concat(j.lines, j.red, j.unjudged, []string{fmt.Sprintf("✗ api plan gate: %d problem(s)", len(j.red))})}
	}
	if len(j.unjudged) > 0 {
		return Verdict{Unchecked, slices.Concat(j.lines, j.unjudged, []string{fmt.Sprintf("✗ api plan gate: could not check — %d finding(s) not judged", len(j.unjudged))})}
	}
	return Verdict{Green, append(j.lines, fmt.Sprintf("✓ api plan gate: %d endpoint(s), no statement re-planned on most of its calls, no large scan, no temp blocks; the %d judged inside their budgets, %d under %s calls and %d not measured yet (exec not judged), %d not exercised (figures not judged)",
		len(j.list.Endpoints), len(j.exercised)-len(j.few)-len(j.unmeasured), len(j.few), plain(j.rules.MinCalls), len(j.unmeasured), len(j.idle)))}
}

func names(m map[string]bool) string { return strings.Join(slices.Sorted(maps.Keys(m)), ", ") }

func plain(n float64) string { return strconv.FormatFloat(n, 'f', -1, 64) }

// fixed is n to one decimal, a half rounded up: the report's form.
func fixed(n float64) string {
	if math.Mod(n, 1) == 0.25 { // the one half of a tenth %.1f would round down
		n += 0.01
	}
	return strconv.FormatFloat(n, 'f', 1, 64)
}
