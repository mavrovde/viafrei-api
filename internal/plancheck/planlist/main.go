// Command planlist writes internal/plancheck/statements.json, the list the
// plan check (`viafrei-api plan-check`) judges by: every named statement of
// the API with the fingerprint of its text, which operations can run it, and
// what production measured of it.
//
//	planlist [-dir .] [-read FILE] [-min-calls 30]
//
// It takes the statements, the operations and their latency classes from this
// tree, and the figures from the list itself: a statement keeps those it has
// until a read (-read, one answer of GET /v1/ops/statements) measures it
// anew. A statement whose queryId the read reports unchanged keeps them too,
// so a statement cannot grow slower from release to release unseen.
//
// The notes a person writes stay as they are: cap, background, successor,
// remeasure and noStatements, and the accepted scans. `make generate` runs it
// without a read, and CI fails when the file then differs: a statement without
// an entry, or a changed text whose entry was not renewed, never merges.
package main

import (
	"bytes"
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/perf"
	"github.com/mavrovde/viafrei-api/internal/plancheck"
)

const (
	listFile = "internal/plancheck/statements.json"
	handlers = "internal/adapters/httpapi"
	// cards is the operation that asks others in the process, by their paths,
	// which no call shows: its statements are theirs and its own.
	cards = "/v1/place-cards"
)

const comment = "Every named statement of the API: its text's fingerprint, the operations that can run it (more than one request runs, never fewer) " +
	"and what production measured (queryId, the mean exec ms per call and whether there were enough calls for a budget, from the read that began at `from`; without it, not measured yet). " +
	"The rules and the budgets made of these are in the package's documentation (judge.go). " +
	"Written by `make generate`; write by hand only the notes: cap, background, successor, remeasure, noStatements and acceptedScans."

func main() {
	os.Exit(run(os.Args[1:], store.NamedStatements(), store.PlacePageStatements(), os.Stdout, os.Stderr))
}

func run(args []string, named []store.NamedStatement, page []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("planlist", flag.ContinueOnError)
	fl.SetOutput(stderr)
	dir := fl.String("dir", ".", "the module's directory")
	read := fl.String("read", "", "an answer of GET /v1/ops/statements to take new figures from")
	minCalls := fl.Float64("min-calls", plancheck.DefaultRules.MinCalls, "the fewest calls that measure a statement")
	if err := fl.Parse(args); err != nil {
		return 2
	}
	notes, err := write(*dir, *read, *minCalls, named, page)
	if err != nil {
		fmt.Fprintln(stderr, "planlist:", err)
		return 1
	}
	for _, n := range notes {
		fmt.Fprintln(stdout, n)
	}
	return 0
}

func write(dir, read string, minCalls float64, named []store.NamedStatement, page []string) ([]string, error) {
	file := filepath.Join(dir, listFile)
	raw, err := os.ReadFile(file) //nolint:gosec // the module's own list
	prior := &plancheck.List{}
	if !errors.Is(err, fs.ErrNotExist) {
		if prior, err = plancheck.DecodeList(raw); err != nil {
			return nil, err
		}
	}
	endpoints, err := endpointsOf(dir, named, page, prior)
	if err != nil {
		return nil, err
	}
	var figures []plancheck.Seen
	if read != "" {
		raw, err := os.ReadFile(read) //nolint:gosec // the operator names the file
		if err != nil {
			return nil, err
		}
		answer, err := plancheck.ParseRead(raw)
		if err != nil {
			return nil, err
		}
		figures = answer.Seen()
	}
	l, notes, err := renew(prior, endpoints, named, figures, minCalls)
	if err != nil {
		return nil, err
	}
	out := l.Render()
	if _, err := plancheck.ParseList(out); err != nil {
		return nil, err
	}
	return notes, os.WriteFile(file, out, 0o644) //nolint:gosec // a file of the repository
}

var (
	route    = regexp.MustCompile(`\{id: "(\w+)", method: http\.Method\w+, path: "([^"]+)"[^}]*register: (\w+)\}`)
	cardPath = regexp.MustCompile(`path: "(/v1/[^"]*)"`)
)

// endpointsOf maps every operation of the service to its class limit and the
// statements it can run, and the statements no operation runs to Background.
func endpointsOf(dir string, named []store.NamedStatement, page []string, prior *plancheck.List) (map[string]*plancheck.Endpoint, error) {
	texts := map[string][]byte{}
	for _, f := range []string{handlers + "/server.go", handlers + "/cards.go", "test/perf/classes.tsv", "test/perf/operations.tsv"} {
		raw, err := os.ReadFile(filepath.Join(dir, f)) //nolint:gosec // the module's own files
		if err != nil {
			return nil, err
		}
		texts[f] = raw
	}
	classes, err := budgets(texts)
	if err != nil {
		return nil, err
	}
	p, err := load(dir, "./...")
	if err != nil {
		return nil, err
	}
	names := make([]string, len(named))
	for i, s := range named {
		names[i] = s.Name
	}
	routes := route.FindAllStringSubmatch(string(texts[handlers+"/server.go"]), -1)
	if len(routes) != len(classes.Operations) {
		return nil, fmt.Errorf("%s/server.go: %d operations read, and test/perf/operations.tsv has %d", handlers, len(routes), len(classes.Operations))
	}
	out := map[string]*plancheck.Endpoint{}
	for _, m := range routes {
		id, path, register := m[1], m[2], m[3]
		class, ok := classes.Of(id)
		if !ok {
			return nil, fmt.Errorf("%s has no latency class", id)
		}
		root, err := p.function(handlers, register)
		if err != nil {
			return nil, err
		}
		out[path] = &plancheck.Endpoint{P95Ms: int(class.P95.Milliseconds()), Statements: slices.Sorted(maps.Keys(p.reach(root, names)))}
	}
	if err := composed(out, string(texts[handlers+"/cards.go"]), page, names); err != nil {
		return nil, err
	}
	reached := map[string]bool{}
	for path, e := range out {
		if len(e.Statements) == 0 && prior.Endpoints[path] != nil {
			e.NoStatements = prior.Endpoints[path].NoStatements
		}
		for _, n := range e.Statements {
			reached[n] = true
		}
	}
	rest := slices.DeleteFunc(names, func(n string) bool { return reached[n] })
	if len(rest) > 0 {
		out[plancheck.Background] = &plancheck.Endpoint{Statements: rest}
	}
	return out, nil
}

func budgets(texts map[string][]byte) (perf.Budgets, error) {
	// the ceiling of a request's time is the budgets' own test's matter
	return perf.Load(bytes.NewReader(texts["test/perf/classes.tsv"]), bytes.NewReader(texts["test/perf/operations.tsv"]), time.Duration(math.MaxInt64))
}

// composed gives the place cards the statements of the operations they ask
// and those the place page prepares.
func composed(out map[string]*plancheck.Endpoint, cardsGo string, page, names []string) error {
	e := out[cards]
	if e == nil {
		return nil
	}
	all := append(slices.Clone(e.Statements), page...)
	for _, n := range page {
		if !slices.Contains(names, n) {
			return fmt.Errorf("the place page prepares %s, which is no named statement", n)
		}
	}
	for _, m := range cardPath.FindAllStringSubmatch(cardsGo, -1) {
		if out[m[1]] == nil {
			return fmt.Errorf("a place card asks %s, which is no operation", m[1])
		}
		all = append(all, out[m[1]].Statements...)
	}
	slices.Sort(all)
	e.Statements = slices.Compact(all)
	return nil
}

// renew is the list of this tree: prior's figures and notes, the read's where
// it measures a statement anew. The notes it answers say what a person has to
// look at.
func renew(prior *plancheck.List, endpoints map[string]*plancheck.Endpoint, named []store.NamedStatement, read []plancheck.Seen, minCalls float64) (*plancheck.List, []string, error) {
	l := &plancheck.List{Comment: comment, Endpoints: endpoints, Statements: map[string]*plancheck.Statement{}}
	l.AcceptedScans.Measured = prior.AcceptedScans.Measured
	var notes []string
	for _, n := range named {
		s := &plancheck.Statement{}
		if old := prior.Statements[n.Name]; old != nil {
			kept := *old
			s = &kept
		}
		text := plancheck.Fingerprint(n.SQL, n.Types)
		if s.Text != "" && s.Text != text {
			notes = append(notes, n.Name+": its text changed; it keeps the budget of the text before until a read measures it (or its entry says why not: remeasure)")
		}
		s.Text, s.TwinOf = text, n.TwinOf
		l.Statements[n.Name] = s
	}
	for _, r := range read {
		if s := l.Statements[r.Name]; s != nil {
			measure(s, r, minCalls)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(l.Statements)) {
		if s := l.Statements[name]; s.Successor != nil {
			if err := carry(l, prior, name, s.Successor); err != nil {
				return nil, nil, fmt.Errorf("successor %s: %w", name, err)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(prior.Statements)) {
		if l.Statements[name] == nil {
			notes = append(notes, name+": no longer a statement of the API, its entry is gone")
		}
	}
	for _, x := range prior.AcceptedScans.Scans {
		if l.Statements[x.Statement] != nil {
			l.AcceptedScans.Scans = append(l.AcceptedScans.Scans, x)
		}
	}
	return l, notes, nil
}

// measure gives s the read's figures. A text production knows already keeps
// its own, and so does a new text the read holds too few calls of when the
// one before had enough: a measurement loosens a budget, never the lack of one.
func measure(s *plancheck.Statement, r plancheck.Seen, minCalls float64) {
	mean := 0.0
	if r.Calls > 0 {
		mean = math.Round(r.ExecMs/r.Calls*1e4) / 1e4
	}
	known := s.QueryID != "" && r.QueryID != ""
	enough := r.Calls >= minCalls
	switch {
	case known && s.QueryID == r.QueryID && s.Remeasure == "":
	case known && !enough && (s.Enough || s.Remeasure != ""):
		s.QueryID = r.QueryID
	default:
		s.QueryID, s.MeanMs, s.Enough, s.From, s.Remeasure, s.Successor = cmp.Or(r.QueryID, s.QueryID), mean, enough, r.From, "", nil
	}
}

// carry gives a successor, at each path that lists it, the lowest budget a
// statement it replaced had there in the list before.
func carry(l, prior *plancheck.List, name string, x *plancheck.Successor) error {
	if x.Budgets != nil {
		return nil // carried when it was new
	}
	for _, r := range x.Replaces {
		if prior.Statements[r] == nil {
			return fmt.Errorf("the list held no %s", r)
		}
		if l.Statements[r] != nil {
			return fmt.Errorf("the API still has %s, which it replaces", r)
		}
	}
	budgets := map[string]float64{}
	for path, e := range l.Endpoints {
		if !slices.Contains(e.Statements, name) {
			continue
		}
		was := prior.Endpoints[path]
		for _, r := range x.Replaces {
			if was == nil || !slices.Contains(was.Statements, r) {
				continue
			}
			if b := prior.Budget(path, r); b != nil && (budgets[path] == 0 || *b < budgets[path]) {
				budgets[path] = *b
			}
		}
		if budgets[path] == 0 {
			return fmt.Errorf("none of those it replaces had a budget under %s", path)
		}
	}
	x.Budgets = budgets
	return nil
}
