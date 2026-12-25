package plancheck

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// node is a node of a statement's plan; Relation is empty for one that reads
// no relation.
type node struct{ Type, Relation string }

// seqScan is a sequential scan of a plan: Bytes and Rows are nil where the
// answer holds null.
type seqScan struct {
	Relation    string
	Bytes, Rows *float64
}

// stats is what the read says of one statement. QueryID and ExplainError are
// empty, and Since is nil, where the answer holds null.
type stats struct {
	Name, QueryID, ExplainError  string
	Since                        *time.Time
	Held                         bool
	Calls, Plans, PlanMs, ExecMs float64
	TempRead, TempWritten        float64
	Plan                         []node
	SeqScans                     []seqScan
}

// Read is one answer of the operation listStatementStats: its window and
// every statement by its name.
type Read struct {
	Seconds    float64
	From, To   string
	to         time.Time
	order      []string
	statements map[string]stats
}

// fields reads an answer strictly: the first field that is missing or of
// another type is kept as err, and nothing after it is trusted.
type fields struct{ err error }

func (f *fields) fail(format string, args ...any) {
	if f.err == nil {
		f.err = fmt.Errorf(format, args...)
	}
}

func (f *fields) object(v any, what string) map[string]any {
	o, ok := v.(map[string]any)
	if !ok {
		f.fail("%s is not an object", what)
	}
	return o
}

func (f *fields) list(o map[string]any, key, where string) []any {
	l, ok := o[key].([]any)
	if !ok {
		f.fail("%s: %s is not a list", where, key)
	}
	return l
}

func (f *fields) number(o map[string]any, key, where string) float64 {
	n, ok := o[key].(float64)
	if !ok || n < 0 {
		f.fail("%s: %s is not a non-negative number", where, key)
	}
	return n
}

func (f *fields) text(o map[string]any, key, where string) string {
	s, ok := o[key].(string)
	if !ok || s == "" {
		f.fail("%s: %s is not a non-empty string", where, key)
	}
	return s
}

func (f *fields) instant(o map[string]any, key, where string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, f.text(o, key, where))
	if err != nil {
		f.fail("%s: %s is not a time", where, key)
	}
	return t
}

// null reports whether the field is there and null; a missing one is not.
func null(o map[string]any, key string) bool {
	v, ok := o[key]
	return ok && v == nil
}

func (f *fields) textOrNull(o map[string]any, key, where string) string {
	if null(o, key) {
		return ""
	}
	return f.text(o, key, where)
}

func (f *fields) numberOrNull(o map[string]any, key, where string) *float64 {
	if null(o, key) {
		return nil
	}
	n := f.number(o, key, where)
	return &n
}

// ParseRead reads the answer of listStatementStats strictly: a field that is
// missing or of another type is an error, never a pass.
func ParseRead(raw []byte) (*Read, error) {
	var body any
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, fmt.Errorf("the read is not JSON: %w", err)
	}
	f := &fields{}
	data := f.object(f.object(body, "the read")["data"], "the read's data")
	w := f.object(data["window"], "the read's window")
	r := &Read{Seconds: f.number(w, "seconds", "the window"), statements: map[string]stats{}}
	f.instant(w, "from", "the window")
	r.to = f.instant(w, "to", "the window")
	statements := f.list(data, "statements", "the read")
	if f.err != nil {
		return nil, f.err
	}
	r.From, r.To = w["from"].(string), w["to"].(string)
	if r.Seconds == 0 {
		return nil, errors.New("the read's window is 0 s")
	}
	for i, v := range statements {
		s := f.statement(v, fmt.Sprintf("statement %d", i))
		if _, twice := r.statements[s.Name]; twice {
			f.fail("statement %s is reported twice", s.Name)
		}
		if f.err != nil {
			return nil, f.err
		}
		r.statements[s.Name] = s
		r.order = append(r.order, s.Name)
	}
	return r, nil
}

func (f *fields) statement(v any, where string) stats {
	o := f.object(v, where)
	name := f.text(o, "name", where)
	held, ok := o["held"].(bool)
	if !ok {
		f.fail("%s: held is not a boolean", name)
	}
	s := stats{
		Name: name, Held: held, QueryID: f.textOrNull(o, "queryId", name), ExplainError: f.textOrNull(o, "explainError", name),
		Calls: f.number(o, "calls", name), Plans: f.number(o, "plans", name),
		PlanMs: f.number(o, "planMs", name), ExecMs: f.number(o, "execMs", name),
		TempRead: f.number(o, "tempBlocksRead", name), TempWritten: f.number(o, "tempBlocksWritten", name),
	}
	f.number(o, "rows", name)
	f.number(o, "sharedBlocksRead", name)
	if !null(o, "since") {
		t := f.instant(o, "since", name)
		s.Since = &t
	}
	for i, v := range f.list(o, "plan", name) {
		at := fmt.Sprintf("%s: plan[%d]", name, i)
		n := f.object(v, at)
		s.Plan = append(s.Plan, node{Type: f.text(n, "type", at), Relation: f.textOrNull(n, "relation", at)})
	}
	for i, v := range f.list(o, "seqScans", name) {
		at := fmt.Sprintf("%s: seqScans[%d]", name, i)
		n := f.object(v, at)
		s.SeqScans = append(s.SeqScans, seqScan{Relation: f.text(n, "relation", at), Bytes: f.numberOrNull(n, "bytes", at), Rows: f.numberOrNull(n, "rows", at)})
	}
	return s
}

// Seen is what a read measured of one statement, for the list.
type Seen struct {
	Name, QueryID, From string
	Calls, ExecMs       float64
}

// Seen is every statement of the read, in its order.
func (r *Read) Seen() []Seen {
	out := make([]Seen, 0, len(r.order))
	for _, n := range r.order {
		s := r.statements[n]
		out = append(out, Seen{Name: n, QueryID: s.QueryID, From: r.From, Calls: s.Calls, ExecMs: s.ExecMs})
	}
	return out
}
