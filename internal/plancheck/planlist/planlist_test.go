package main

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/plancheck"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// The list in the tree is the list of this tree's statements: a statement
// without an entry, one whose text or types changed without its entry, an
// entry of a statement that is gone and an operation the list does not know
// are red here, before any generator runs (`make generate` writes the list
// anew; `make check-generated` compares the rest of it).
func TestTheListIsOfThisTreesStatements(t *testing.T) {
	req.Covers(t, "NFR-PERF-003")
	l, err := plancheck.ParseList(plancheck.Embedded())
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, s := range store.NamedStatements() {
		names[s.Name] = true
		switch e := l.Statements[s.Name]; {
		case e == nil:
			t.Errorf("%s has no entry in the statement list: run make generate", s.Name)
		case e.Text != plancheck.Fingerprint(s.SQL, s.Types):
			t.Errorf("%s: its text changed and its entry did not: run make generate", s.Name)
		case e.TwinOf != s.TwinOf:
			t.Errorf("%s: its entry says it is the twin of %q, and it is of %q: run make generate", s.Name, e.TwinOf, s.TwinOf)
		}
	}
	for n := range l.Statements {
		if !names[n] {
			t.Errorf("%s is in the statement list and no statement of the API: run make generate", n)
		}
	}
	if got, want := len(l.Endpoints)-1, len(httpapi.OperationIDs()); l.Endpoints[plancheck.Background] == nil || got != want {
		t.Errorf("the statement list has %d operations and the API %d: run make generate", got, want)
	}
}

// The repository is public, and the list's notes are written by hand.
func TestTheListNamesNothingPrivate(t *testing.T) {
	list := string(plancheck.Embedded())
	public := []string{"viafrei-api", "viafrei-database", "viafrei-mcp", "viafrei-web"}
	for _, n := range regexp.MustCompile(`viafrei-[a-z]+`).FindAllString(list, -1) {
		if !slices.Contains(public, n) {
			t.Errorf("the list names %s", n)
		}
	}
	if x := regexp.MustCompile(`\b\d{1,3}(\.\d{1,3}){3}\b|[\w.]+@[\w.]+|https?://|(?i:password|secret|token)`).FindString(list); x != "" {
		t.Errorf("the list holds %q", x)
	}
}

// module is a small service whose operations reach their statements in every
// way the real one does.
func module(t *testing.T, change func(map[string]string)) string {
	t.Helper()
	files := map[string]string{
		"go.mod":        "module example.org/m\n\ngo 1.26\n",
		"other/else.go": "package other\n\nfunc Far() string { return \"api_far\" }\n",
		handlers + "/server.go": `package httpapi

import "example.org/m/other"

type op struct {
	id, method, path string
	register         func()
}

var http = struct{ MethodGet, MethodPost string }{}

var ops = []op{
	{id: "direct", method: http.MethodGet, path: "/v1/direct", register: direct},
	{id: "values", method: http.MethodPost, path: "/v1/values", register: values},
	{id: "none", method: http.MethodGet, path: "/v1/none", register: none},
	{id: "cards", method: http.MethodGet, path: "/v1/place-cards", register: cards},
}

func Ops() int { return len(ops) }

var sink string

func ask(s string) { sink = s }

// a constant, a call into another package, a generic function and a stem
func direct() {
	ask("api_const")
	ask(other.Far())
	ask(generic(1))
	ask("api_needs_" + sink)
}

func generic[T any](T) string { return "api_generic" }

type reader interface{ read() }
type one struct{}
type two struct{ n int }

func (one) read()  { ask("api_one") }
func (*two) read() { ask("api_two") }

// what a package variable holds: a table, a function, another variable, and
// itself
type row struct {
	name string
	of   func()
}

var table = map[string][]row{"k": {{name: "api_table", of: held}}}
var from = follow(second, "x")
var second = "api_second"
var array = [2]row{{name: "api_array"}}
var tail = array[1:]
var numbers = 7

func init() { table["again"] = table["k"] }

func held()                    { ask("api_held") }
func follow(s, t string) string { ask("api_follow"); return s + t }

func values() {
	var r reader = one{}
	if sink == "" {
		r = &two{n: numbers}
	}
	r.read()
	for _, x := range table["k"] {
		x.of()
	}
	ask(from)
	ask(tail[0].name)
	run := func() { ask("api_closure") }
	run()
	base := "api_base"
	ask(base + "_folded")
	ask(format("api_page_%02d_x", 1))
	ask("api_%d_short")
}

func format(f string, n int) string { return f[:n] }

func none() {}

func cards() { ask("api_own") }
`,
		handlers + "/cards.go":     "package httpapi\n\ntype card struct{ path string }\n\nvar asked = []card{{path: \"/v1/direct\"}}\n",
		"test/perf/classes.tsv":    "conditional\t1\t10\t30\nnear\t60\t200\t500\n",
		"test/perf/operations.tsv": "direct\tnear\nvalues\tnear\nnone\tconditional\ncards\tnear\n",
		listFile:                   `{"comment":"","endpoints":{"/v1/none":{"noStatements":"no SQL"}},"statements":{},"acceptedScans":{"measured":"","scans":[]}}`,
	}
	if change != nil {
		change(files)
	}
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

var direct = []string{"api_const", "api_far", "api_generic", "api_needs_a", "api_needs_b"}

var values = []string{"api_array", "api_base", "api_base_folded", "api_closure", "api_follow", "api_held", "api_one", "api_page_01_x", "api_second", "api_table", "api_two"}

// named are statements by their names, their text the name.
func named(names ...string) []store.NamedStatement {
	var out []store.NamedStatement
	for _, n := range names {
		out = append(out, store.NamedStatement{Name: n, SQL: n})
	}
	return out
}

func statements() []store.NamedStatement {
	return named(slices.Concat(direct, values, []string{"api_own", "api_page", "api_lone"})...)
}

func generate(t *testing.T, dir string, stated []store.NamedStatement, page []string, args ...string) (int, string, *plancheck.List) {
	t.Helper()
	var out, errs bytes.Buffer
	code := run(append([]string{"-dir", dir}, args...), stated, page, &out, &errs)
	raw, err := os.ReadFile(filepath.Join(dir, listFile))
	if err != nil {
		return code, out.String() + errs.String(), nil
	}
	l, _ := plancheck.DecodeList(raw)
	return code, out.String() + errs.String(), l
}

func TestEveryWayAStatementIsReached(t *testing.T) {
	dir := module(t, nil)
	code, out, l := generate(t, dir, statements(), []string{"api_page"})
	if code != 0 || out != "" {
		t.Fatalf("exit %d: %s", code, out)
	}
	cards := append(slices.Clone(direct), "api_own", "api_page")
	slices.Sort(cards)
	for path, want := range map[string][]string{"/v1/direct": direct, "/v1/values": values, "/v1/none": nil, "/v1/place-cards": cards, plancheck.Background: {"api_lone"}} {
		if got := l.Endpoints[path]; got == nil || !slices.Equal(got.Statements, want) {
			t.Errorf("%s: %+v, want %v", path, got, want)
		}
	}
	if l.Endpoints["/v1/none"].NoStatements != "no SQL" || l.Endpoints["/v1/none"].P95Ms != 10 || l.Endpoints["/v1/direct"].P95Ms != 200 {
		t.Errorf("limits and reasons: %+v %+v", l.Endpoints["/v1/none"], l.Endpoints["/v1/direct"])
	}
	first := l.Render()
	if _, _, again := generate(t, dir, statements(), []string{"api_page"}); !bytes.Equal(again.Render(), first) {
		t.Error("a second run writes another list")
	}
}

func TestATreeTheListCannotBeMadeOf(t *testing.T) {
	edit := func(file, from, to string) func(map[string]string) {
		return func(f map[string]string) {
			if !strings.Contains(f[file], from) {
				t.Fatalf("%s has no %q", file, from)
			}
			f[file] = strings.Replace(f[file], from, to, 1)
		}
	}
	server := handlers + "/server.go"
	for name, c := range map[string]struct {
		change func(map[string]string)
		page   []string
		args   []string
		code   int
		want   string
	}{
		"a list of another form":       {edit(listFile, `"comment"`, `"komment"`), nil, nil, 1, "unknown field"},
		"no operations":                {func(f map[string]string) { delete(f, server) }, nil, nil, 1, "no such file"},
		"no classes":                   {edit("test/perf/classes.tsv", "conditional", "# conditional"), nil, nil, 1, "conditional"},
		"a class of an operation gone": {edit(server, `{id: "none", method: http.MethodGet, path: "/v1/none", register: none},`, ""), nil, nil, 1, "3 operations read, and test/perf/operations.tsv has 4"},
		"an operation without a class": {edit("test/perf/operations.tsv", "values", "valued"), nil, nil, 1, "values has no latency class"},
		"code that does not compile":   {edit(server, "func none() {}", "func none() { nothing() }"), nil, nil, 1, "undefined: nothing"},
		"a register that is no function": {func(f map[string]string) {
			edit(server, "register: none}", "register: bare}")(f)
			edit(server, "func none() {}", "var bare = func() {}")(f)
		}, nil, nil, 1, "no function bare in " + handlers},
		"a page of a name that is none": {nil, []string{"api_x"}, nil, 1, "the place page prepares api_x"},
		"a card of no operation":        {edit(handlers+"/cards.go", "/v1/direct", "/v1/gone"), nil, nil, 1, "a place card asks /v1/gone"},
		"no statement and no reason":    {edit(listFile, "no SQL", ""), nil, nil, 1, "/v1/none: it lists statements or says why it has none"},
		"no such read":                  {nil, nil, []string{"-read", "none.json"}, 1, "no such file"},
		"a read that is none":           {nil, nil, []string{"-read", "reach.go"}, 1, "the read is not JSON"},
		"no such flag":                  {nil, nil, []string{"-x"}, 2, "not defined"},
		"no place cards":                {edit(server, "/v1/place-cards", "/v1/other"), nil, nil, 0, ""},
	} {
		if code, out, _ := generate(t, module(t, c.change), statements(), c.page, c.args...); code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("%s: exit %d, want %d and %q\n%s", name, code, c.code, c.want, out)
		}
	}
	if _, err := load(filepath.Join(t.TempDir(), "none"), "./..."); err == nil {
		t.Error("a directory that is none is loaded")
	}
	if code, out, _ := generate(t, module(t, func(f map[string]string) {
		delete(f, listFile)
		edit(server, "func none() {}", `func none() { ask("api_const") }`)(f)
	}), statements(), nil); code != 1 || !strings.Contains(out, "no such file") {
		t.Errorf("the list's directory is missing: exit %d %s", code, out)
	}
}

// ends are the endpoints of a list with one operation of these statements.
func ends(names ...string) map[string]*plancheck.Endpoint {
	return map[string]*plancheck.Endpoint{"/v1/x": {P95Ms: 120, Statements: names}}
}

func TestWhatALaterListKeeps(t *testing.T) {
	entry := func(change func(*plancheck.Statement)) *plancheck.Statement {
		s := &plancheck.Statement{Text: plancheck.Fingerprint("api_a", nil), QueryID: "7", MeanMs: 1, Enough: true, From: "old", Cap: &plancheck.Cap{MaxMs: 9, Basis: "b"}}
		if change != nil {
			change(s)
		}
		return s
	}
	seen := func(id string, calls float64) []plancheck.Seen {
		return []plancheck.Seen{{Name: "api_a", QueryID: id, From: "new", Calls: calls, ExecMs: 9 * calls}, {Name: "api_unknown"}}
	}
	for name, c := range map[string]struct {
		prior  *plancheck.Statement
		read   []plancheck.Seen
		id     string
		enough bool
		from   string
		again  string // what is left of remeasure
	}{
		"no read":                               {entry(nil), nil, "7", true, "old", ""},
		"the same text":                         {entry(nil), seen("7", 500), "7", true, "old", ""},
		"a new text, measured":                  {entry(nil), seen("8", 30), "8", true, "new", ""},
		"a new text, too few calls":             {entry(nil), seen("8", 29), "8", true, "old", ""},
		"a new text, and too few before":        {entry(func(s *plancheck.Statement) { s.Enough = false }), seen("8", 5), "8", false, "new", ""},
		"a new text, and no call":               {entry(func(s *plancheck.Statement) { s.Enough = false }), []plancheck.Seen{{Name: "api_a", QueryID: "8", From: "none"}}, "8", false, "none", ""},
		"never measured":                        {entry(func(s *plancheck.Statement) { *s = plancheck.Statement{} }), seen("8", 5), "8", false, "new", ""},
		"the read knows no queryId":             {entry(nil), seen("", 40), "7", true, "new", ""},
		"to be measured again, and measured":    {entry(func(s *plancheck.Statement) { s.Remeasure = "why" }), seen("7", 30), "7", true, "new", ""},
		"to be measured again, and hardly run":  {entry(func(s *plancheck.Statement) { s.Remeasure = "why" }), seen("8", 29), "8", true, "old", "why"},
		"to be measured again, few before, too": {entry(func(s *plancheck.Statement) { s.Remeasure, s.Enough = "why", false }), seen("8", 29), "8", false, "old", "why"},
	} {
		l, notes, err := renew(&plancheck.List{Statements: map[string]*plancheck.Statement{"api_a": c.prior}}, ends("api_a"), named("api_a"), c.read, 30)
		if err != nil || len(notes) > 0 || len(l.Statements) != 1 {
			t.Fatalf("%s: %v %v %v", name, err, notes, l.Statements)
		}
		s := l.Statements["api_a"]
		if s.QueryID != c.id || s.Enough != c.enough || s.From != c.from || s.Remeasure != c.again || s.Text != plancheck.Fingerprint("api_a", nil) || (s.Cap == nil) != (c.prior.Cap == nil) {
			t.Errorf("%s: %+v", name, s)
		}
		if c.from == "new" && s.MeanMs != 9 || c.from == "old" && s.MeanMs != 1 || c.from == "none" && s.MeanMs != 0 {
			t.Errorf("%s: %v ms", name, s.MeanMs)
		}
	}
}

func TestWhatALaterListSays(t *testing.T) {
	prior := &plancheck.List{Statements: map[string]*plancheck.Statement{"api_a": {Text: "before"}, "api_gone": {Text: "x"}}}
	prior.AcceptedScans = plancheck.Scans{Measured: "then", Scans: []*plancheck.Scan{{Statement: "api_gone"}, {Statement: "api_a"}}}
	l, notes, err := renew(prior, ends("api_a", "api_new"), named("api_a", "api_new"), nil, 30)
	if err != nil || len(notes) != 2 || !strings.HasPrefix(notes[0], "api_a: its text changed; it keeps the budget") || !strings.HasPrefix(notes[1], "api_gone: no longer a statement") {
		t.Errorf("%v %q", err, notes)
	}
	if a := l.AcceptedScans; a.Measured != "then" || len(a.Scans) != 1 || a.Scans[0].Statement != "api_a" {
		t.Errorf("scans %+v", a)
	}
	if prior.Statements["api_a"].Text != "before" {
		t.Error("the list before was changed")
	}
	dir := module(t, func(f map[string]string) {
		f[listFile] = strings.Replace(f[listFile], `"statements":{}`, `"statements":{"api_const":{"text":"before"}}`, 1)
	})
	if code, out, _ := generate(t, dir, statements(), nil); code != 0 || !strings.HasPrefix(out, "api_const: its text changed") {
		t.Errorf("exit %d: %s", code, out)
	}
}

func TestASuccessorCarriesTheLowestBudget(t *testing.T) {
	prior := func() *plancheck.List {
		return &plancheck.List{
			Endpoints: map[string]*plancheck.Endpoint{"/v1/x": {P95Ms: 120, Statements: []string{"api_o", "api_p"}}, "/v1/y": {P95Ms: 120, Statements: []string{"api_o"}}},
			Statements: map[string]*plancheck.Statement{
				"api_o": {Text: "o", MeanMs: 10, Enough: true, From: "f"}, "api_p": {Text: "p", MeanMs: 5, Enough: true, From: "f"}, "api_q": {Text: "q"},
				"api_new": {Successor: &plancheck.Successor{Replaces: []string{"api_o", "api_p"}, Basis: "one read of both"}},
			},
		}
	}
	at := map[string]*plancheck.Endpoint{"/v1/x": {P95Ms: 120, Statements: []string{"api_new"}}, "/v1/y": {P95Ms: 120, Statements: []string{"api_new"}}, "/v1/z": {P95Ms: 9, Statements: []string{"api_q"}}}
	l, _, err := renew(prior(), at, named("api_new", "api_q"), nil, 30)
	if err != nil {
		t.Fatal(err)
	}
	if got := l.Statements["api_new"].Successor.Budgets; !maps.Equal(got, map[string]float64{"/v1/x": 15, "/v1/y": 30}) {
		t.Errorf("budgets %v", got)
	}
	// the next list holds none of those it replaced, and keeps the budgets
	l, _, err = renew(l, at, named("api_new", "api_q"), nil, 30)
	if err != nil || l.Statements["api_new"].Successor.Budgets["/v1/x"] != 15 {
		t.Errorf("kept: %v", err)
	}
	l, _, err = renew(l, at, named("api_new", "api_q"), []plancheck.Seen{{Name: "api_new", QueryID: "9", From: "new", Calls: 2, ExecMs: 2}}, 30)
	if err != nil || l.Statements["api_new"].Successor != nil || l.Statements["api_new"].From != "new" {
		t.Errorf("measured: %v %+v", err, l.Statements["api_new"])
	}
	for name, c := range map[string]struct {
		replaces []string
		at       map[string]*plancheck.Endpoint
		want     string
	}{
		"a statement the list never held": {[]string{"api_z"}, at, "successor api_new: the list held no api_z"},
		"one that still is":               {[]string{"api_q"}, at, "the API still has api_q, which it replaces"},
		"none under the operation":        {[]string{"api_p"}, map[string]*plancheck.Endpoint{"/v1/y": {P95Ms: 120, Statements: []string{"api_new"}}}, "none of those it replaces had a budget under /v1/y"},
		"an operation the list is new to": {[]string{"api_p"}, map[string]*plancheck.Endpoint{"/v1/w": {P95Ms: 120, Statements: []string{"api_new"}}}, "none of those it replaces had a budget under /v1/w"},
	} {
		was := prior()
		was.Statements["api_new"].Successor.Replaces = c.replaces
		if _, _, err := renew(was, c.at, named("api_new", "api_q"), nil, 30); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	dir := module(t, func(f map[string]string) {
		f[listFile] = strings.Replace(f[listFile], `"statements":{}`, `"statements":{"api_const":{"text":"","successor":{"replaces":["api_z"],"basis":"b"}}}`, 1)
	})
	if code, out, _ := generate(t, dir, statements(), nil); code != 1 || !strings.Contains(out, "successor api_const") {
		t.Errorf("exit %d: %s", code, out)
	}
}

func TestAReadIsTakenIntoTheList(t *testing.T) {
	dir := module(t, nil)
	read := filepath.Join(t.TempDir(), "read.json")
	body := `{"data":{"window":{"seconds":300,"from":"2026-12-25T10:00:00Z","to":"2026-12-25T10:05:00Z"},"statements":[{"name":"api_const","queryId":"7",` +
		`"since":null,"held":true,"calls":40,"plans":0,"planMs":0,"execMs":80,"rows":0,"sharedBlocksRead":0,"tempBlocksRead":0,"tempBlocksWritten":0,"plan":[],"seqScans":[],"explainError":null}]}}`
	if err := os.WriteFile(read, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, l := generate(t, dir, statements(), nil, "-read", read)
	if code != 0 {
		t.Fatal(out)
	}
	if s := l.Statements["api_const"]; s.QueryID != "7" || !s.Enough || s.MeanMs != 2 || s.From != "2026-12-25T10:00:00Z" {
		t.Errorf("%+v", s)
	}
}
