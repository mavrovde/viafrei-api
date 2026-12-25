package plancheck

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	_ "embed" // the list
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
)

//go:embed statements.json
var embedded []byte

// Embedded is the list this build was made with.
func Embedded() []byte { return embedded }

const (
	// budgetFactor times its mean exec ms per call is a measured statement's
	// budget, and budgetFloorMs the least one.
	budgetFactor  = 3
	budgetFloorMs = 5
	// Background is the path of the statements no operation reaches: the
	// service's own refreshes run them.
	Background = "(background)"
)

// List is every named statement of the API and every operation that runs
// one, with what each statement may cost and the large scans accepted.
type List struct {
	Comment       string                `json:"comment"`
	Endpoints     map[string]*Endpoint  `json:"endpoints"`
	Statements    map[string]*Statement `json:"statements"`
	AcceptedScans Scans                 `json:"acceptedScans"`
}

// Endpoint is an operation's path: the p95 of its latency class, which no
// statement of it may take longer than, and the statements it can run. One
// without any says why. Background has no class.
type Endpoint struct {
	P95Ms        int      `json:"p95Ms,omitempty"`
	NoStatements string   `json:"noStatements,omitempty"`
	Statements   []string `json:"statements,omitempty"`
}

// Statement is one named statement. Text is the fingerprint of its text and
// its parameters' types. QueryID and MeanMs, the mean exec ms per call, are
// what production's read that began at From measured, and Enough whether that
// read held enough calls for a budget (planlist -min-calls); how many is not
// told, the list is public. Without From it is not measured yet.
type Statement struct {
	Text    string  `json:"text"`
	TwinOf  string  `json:"twinOf,omitempty"`
	QueryID string  `json:"queryId,omitempty"`
	MeanMs  float64 `json:"meanMs,omitempty"`
	Enough  bool    `json:"enough,omitempty"`
	From    string  `json:"from,omitempty"`
	// Remeasure says why the figures no longer hold for the text: until the
	// next read the class limit is the budget.
	Remeasure  string     `json:"remeasure,omitempty"`
	Cap        *Cap       `json:"cap,omitempty"`
	Background *Figures   `json:"background,omitempty"`
	Successor  *Successor `json:"successor,omitempty"`
}

// Cap is the most ms per call a statement's budget may be, by decision.
type Cap struct {
	MaxMs float64 `json:"maxMs"`
	Basis string  `json:"basis"`
}

// Figures are the own measurement of a statement the service refreshes off
// the request path, which no request's class limits.
type Figures struct {
	MeanMs float64 `json:"meanMs"`
	P95Ms  float64 `json:"p95Ms,omitempty"`
	// BudgetMs is a tighter budget than the figures give, with its basis.
	BudgetMs    float64 `json:"budgetMs,omitempty"`
	BudgetBasis string  `json:"budgetBasis,omitempty"`
}

// Successor is a statement that replaced others and is not measured yet: at
// each path it keeps the lowest budget of those it replaced.
type Successor struct {
	Replaces []string           `json:"replaces"`
	Basis    string             `json:"basis"`
	Budgets  map[string]float64 `json:"budgets,omitempty"`
}

// Scans are the large sequential scans accepted, and when they were measured.
type Scans struct {
	Measured string  `json:"measured"`
	Scans    []*Scan `json:"scans"`
}

// Scan is one accepted scan, bound to the queryId of the statement it was
// measured on. Plan is the fingerprint of that plan and MaxMs the most a
// changed text with the same plan may take per call.
type Scan struct {
	Statement string  `json:"statement"`
	Relation  string  `json:"relation"`
	QueryID   string  `json:"queryId"`
	Kind      string  `json:"kind"`
	Why       string  `json:"why"`
	Evidence  string  `json:"evidence"`
	Basis     string  `json:"basis,omitempty"`
	RemovedBy string  `json:"removedBy,omitempty"`
	Plan      string  `json:"plan"`
	MeanMs    float64 `json:"meanMs"`
	MaxMs     float64 `json:"maxMs"`
}

// kinds are the scans the check accepts: a branch that does not run, an
// existence probe, an answer that needs every row, and a full scan accepted
// for its counted rarity.
var kinds = []string{"never-executed", "one-row", "whole-table", "rare"}

var queryIDForm = regexp.MustCompile(`^-?\d{1,20}$`)

// Fingerprint is the list's form of a statement's text and its types.
func Fingerprint(sql string, types []string) string {
	return short(sql + "\n" + strings.Join(types, ","))
}

func short(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:8])
}

// DecodeList reads a list's form alone: what the generator starts from, whose
// notes may name statements the list does not hold yet.
func DecodeList(raw []byte) (*List, error) {
	l := &List{}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(l); err != nil {
		return nil, fmt.Errorf("the statement list: %w", err)
	}
	return l, nil
}

// ParseList reads a list strictly.
func ParseList(raw []byte) (*List, error) {
	l, err := DecodeList(raw)
	if err != nil {
		return nil, err
	}
	if err := l.validate(); err != nil {
		return nil, fmt.Errorf("the statement list: %w", err)
	}
	return l, nil
}

// validate refuses a list that would let a statement pass unjudged.
func (l *List) validate() error {
	if len(l.Endpoints) == 0 || len(l.Statements) == 0 {
		return errors.New("no endpoint or no statement")
	}
	reached := map[string]bool{}
	for _, path := range slices.Sorted(maps.Keys(l.Endpoints)) {
		e := l.Endpoints[path]
		if e == nil {
			return fmt.Errorf("%s: no entry", path)
		}
		if (len(e.Statements) == 0) == (blank(e.NoStatements)) {
			return fmt.Errorf("%s: it lists statements or says why it has none, one of the two", path)
		}
		if (path == Background) != (e.P95Ms <= 0) {
			return fmt.Errorf("%s: no latency class limit", path)
		}
		for _, n := range e.Statements {
			if l.Statements[n] == nil {
				return fmt.Errorf("%s: %s has no entry", path, n)
			}
			reached[n] = true
		}
	}
	for _, n := range slices.Sorted(maps.Keys(l.Statements)) {
		if !reached[n] {
			return fmt.Errorf("%s: under no endpoint", n)
		}
		if err := l.Statements[n].validate(n); err != nil {
			return fmt.Errorf("%s: %w", n, err)
		}
		if t := l.Statements[n].TwinOf; t != "" && l.Statements[t] == nil {
			return fmt.Errorf("%s: the twin of %s, which has no entry", n, t)
		}
		for path := range l.Endpoints {
			if s := l.Statements[n].Successor; s != nil && slices.Contains(l.Endpoints[path].Statements, n) && s.Budgets[path] < 1 {
				return fmt.Errorf("%s: a successor without a budget under %s", n, path)
			}
		}
	}
	return l.AcceptedScans.validate(l.Statements)
}

func blank(s string) bool { return strings.TrimSpace(s) == "" }

func (s *Statement) validate(name string) error {
	if blank(s.Text) {
		return errors.New("no text fingerprint")
	}
	if s.MeanMs < 0 {
		return errors.New("a figure below 0")
	}
	if s.From == "" && (s.Enough || s.MeanMs > 0) {
		return errors.New("figures without the read they are from")
	}
	if s.QueryID != "" && !queryIDForm.MatchString(s.QueryID) {
		return errors.New("its queryId is not a signed 64-bit integer")
	}
	if s.Cap != nil && (s.Cap.MaxMs <= 0 || blank(s.Cap.Basis)) {
		return errors.New("a cap needs its ms and its basis")
	}
	if x := s.Successor; x != nil {
		if len(x.Replaces) == 0 || slices.Contains(x.Replaces, name) || blank(x.Basis) {
			return errors.New("a successor needs the other statements it replaces and its basis")
		}
		if s.From != "" {
			return errors.New("a successor that is measured carries no budget")
		}
	}
	if s.Background != nil {
		return s.Background.validate()
	}
	return nil
}

func (b *Figures) validate() error {
	if b.MeanMs < 0 || b.P95Ms < 0 {
		return errors.New("a figure below 0")
	}
	if b.BudgetMs == 0 {
		return nil
	}
	if b.BudgetMs < budgetFloorMs || b.BudgetMs > b.derived() || blank(b.BudgetBasis) {
		return fmt.Errorf("a background budget may only tighten, from %d to %v ms, and needs its basis", budgetFloorMs, b.derived())
	}
	return nil
}

func (a Scans) validate(statements map[string]*Statement) error {
	if len(a.Scans) > 0 && blank(a.Measured) {
		return errors.New("acceptedScans does not say when they were measured")
	}
	seen := map[string]bool{}
	for i, x := range a.Scans {
		at := fmt.Sprintf("acceptedScans.scans[%d]", i)
		if x == nil {
			return fmt.Errorf("%s is null", at)
		}
		for k, v := range map[string]string{"relation": x.Relation, "why": x.Why, "evidence": x.Evidence, "plan": x.Plan} {
			if blank(v) {
				return fmt.Errorf("%s has no %s", at, k)
			}
		}
		if statements[x.Statement] == nil {
			return fmt.Errorf("%s: %s has no entry", at, x.Statement)
		}
		if !queryIDForm.MatchString(x.QueryID) {
			return fmt.Errorf("%s: its queryId is not a signed 64-bit integer", at)
		}
		if !slices.Contains(kinds, x.Kind) {
			return fmt.Errorf("%s: kind %s is not one of %s", at, x.Kind, strings.Join(kinds, ", "))
		}
		if x.Kind == "rare" && (blank(x.Basis) || blank(x.RemovedBy)) {
			return fmt.Errorf("%s: a rare scan needs its basis and what it is removed by", at)
		}
		if x.MaxMs <= 0 {
			return fmt.Errorf("%s has no maxMs", at)
		}
		if seen[x.key()] {
			return fmt.Errorf("%s: %s is accepted twice", at, x.key())
		}
		seen[x.key()] = true
	}
	return nil
}

func (x *Scan) key() string { return x.Statement + " " + x.Relation }

func (b *Figures) derived() float64 {
	return max(budgetFloorMs, math.Ceil(budgetFactor*b.MeanMs), math.Ceil(b.P95Ms))
}

// Budget is the most exec ms per call the statement name may take under
// path; nil for one that is not measured and that no operation runs. The
// figures of too few calls are no measure: the class limit holds.
func (l *List) Budget(path, name string) *float64 {
	s := l.Statements[name]
	out := s.uncapped(path, float64(l.Endpoints[path].P95Ms))
	if s.Cap != nil {
		out = min(cmp.Or(out, s.Cap.MaxMs), s.Cap.MaxMs)
	}
	if out == 0 {
		return nil
	}
	return &out
}

// uncapped is the budget before the cap, 0 for none; limit is the class
// limit of path, 0 for none.
func (s *Statement) uncapped(path string, limit float64) float64 {
	if s.Background != nil {
		return cmp.Or(s.Background.BudgetMs, s.Background.derived())
	}
	if s.Successor != nil {
		return s.Successor.Budgets[path]
	}
	if !s.Enough || s.Remeasure != "" {
		return limit
	}
	own := max(budgetFloorMs, math.Ceil(budgetFactor*s.MeanMs))
	if limit == 0 {
		return own
	}
	return min(own, limit)
}

// Render is the list's file: one line for each endpoint, statement and scan,
// so a change shows as the lines it changes.
func (l *List) Render() []byte {
	var b bytes.Buffer
	line := func(v any) string {
		var o bytes.Buffer
		e := json.NewEncoder(&o)
		e.SetEscapeHTML(false)
		_ = e.Encode(v) // plain data: it cannot fail
		return strings.TrimSuffix(o.String(), "\n")
	}
	fmt.Fprintf(&b, "{\n\"comment\": %s,\n\"endpoints\": {\n", line(l.Comment))
	members(&b, l.Endpoints, line)
	b.WriteString("},\n\"statements\": {\n")
	members(&b, l.Statements, line)
	fmt.Fprintf(&b, "},\n\"acceptedScans\": {\"measured\": %s, \"scans\": [", line(l.AcceptedScans.Measured))
	for i, x := range l.AcceptedScans.Scans {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString("\n" + line(x))
	}
	b.WriteString("\n]}\n}\n")
	return b.Bytes()
}

func members[T any](b *bytes.Buffer, m map[string]T, line func(any) string) {
	for i, k := range slices.Sorted(maps.Keys(m)) {
		if i > 0 {
			b.WriteString(",\n")
		}
		b.WriteString(line(k) + ": " + line(m[k]))
	}
	b.WriteString("\n")
}
