package conformance_test

import (
	"bytes"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// The fuzz inventory (TEST-006, TST-016): test/fuzz/targets.tsv names every
// parser of the service and the native fuzz target that covers it, and
// these rules keep it true. A parser the Test Strategy names has a line; a
// built parser has a target with a committed seed corpus; and every
// parser-shaped function of a package the service is built from is listed,
// so a parser added without a target fails here.

const fuzzInventory = "test/fuzz/targets.tsv"

// namedParsers are the parsers the Test Strategy and issue #16 name.
var namedParsers = []string{"configuration", "cursor", "key", "polyline", "location", "fields", "lang", "query-body"}

// parserShaped matches the names of functions that read untrusted input.
var parserShaped = regexp.MustCompile(`^(?i:parse|decode|unmarshal|load)`)

var plannedBy = regexp.MustCompile(`^#[1-9][0-9]*$`)

type fuzzLine struct {
	parser, pkg, target, issue string
	funcs                      []string
}

// fuzzPackage is what the inventory needs to know of one package.
type fuzzPackage struct {
	funcs   map[string]bool // functions and methods of non-test files
	targets map[string]bool // func FuzzX(*testing.F) of test files
	corpus  map[string]int  // target -> committed seed files in Go's corpus format
}

func readFuzzInventory(src []byte) ([]fuzzLine, []string) {
	var lines []fuzzLine
	var bad []string
	for _, l := range dataLines(src) {
		f := strings.Split(l, "\t")
		if len(f) != 5 {
			bad = append(bad, "inventory line does not have five tab-separated fields: "+l)
			continue
		}
		fl := fuzzLine{parser: f[0], pkg: f[1], target: f[3], issue: f[4]}
		if f[2] != "-" {
			fl.funcs = strings.Split(f[2], ",")
		}
		lines = append(lines, fl)
	}
	return lines, bad
}

// fuzzInventoryFindings judges the inventory against the packages it names
// (pkgs, by directory) and the service's own packages (service).
func fuzzInventoryFindings(lines []fuzzLine, pkgs map[string]fuzzPackage, service []string) []string {
	var out []string
	listed := map[string]bool{}
	byParser := map[string]bool{}
	for _, l := range lines {
		byParser[l.parser] = true
		if l.target == "-" {
			if l.pkg != "-" || len(l.funcs) > 0 || !plannedBy.MatchString(l.issue) {
				out = append(out, l.parser+": a planned parser names no package, functions or target, and names the issue that builds it")
			}
			continue
		}
		p, ok := pkgs[l.pkg]
		switch {
		case !ok:
			out = append(out, l.parser+": package "+l.pkg+" was not read")
			continue
		case l.issue != "-":
			out = append(out, l.parser+": has a target and still names a planning issue")
		case len(l.funcs) == 0:
			out = append(out, l.parser+": names no function")
		}
		if !p.targets[l.target] {
			out = append(out, l.parser+": "+l.pkg+" has no fuzz target "+l.target)
		}
		if p.corpus[l.target] < 3 {
			out = append(out, l.parser+": "+l.pkg+"/testdata/fuzz/"+l.target+" holds fewer than three seed files")
		}
		for _, fn := range l.funcs {
			if !p.funcs[fn] {
				out = append(out, l.parser+": "+l.pkg+" has no function "+fn)
			}
			listed[l.pkg+"."+fn] = true
		}
	}
	for _, name := range namedParsers {
		if !byParser[name] {
			out = append(out, name+": a parser the Test Strategy names has no inventory line")
		}
	}
	for _, dir := range service {
		for fn := range pkgs[dir].funcs {
			if parserShaped.MatchString(fn) && !listed[dir+"."+fn] {
				out = append(out, dir+"."+fn+": a parser without a fuzz target; list it in "+fuzzInventory)
			}
		}
	}
	sort.Strings(out)
	return out
}

// servicePackages lists the module directories cmd/viafrei-api is built
// from, relative to the repository root.
func servicePackages(t *testing.T) []string {
	t.Helper()
	// The packages ./cmd/viafrei-api builds from, walked in process with
	// go/build (the build constraints go list applies) rather than by a go
	// list subprocess, which took over the 2 s bound on a busy runner (TST-012).
	const module = "github.com/mavrovde/viafrei-api"
	seen := map[string]bool{}
	queue := []string{"cmd/viafrei-api"}
	var out []string
	for len(queue) > 0 {
		dir := queue[0]
		queue = queue[1:]
		if seen[dir] {
			continue
		}
		seen[dir] = true
		pkg, err := build.Default.ImportDir(filepath.Join(root, filepath.FromSlash(dir)), 0)
		if err != nil {
			t.Fatalf("read %s: %v", dir, err)
		}
		if dir != "cmd/viafrei-api" {
			out = append(out, dir)
		}
		for _, imp := range pkg.Imports {
			if rel, ok := strings.CutPrefix(imp, module+"/"); ok {
				queue = append(queue, rel)
			}
		}
	}
	slices.Sort(out)
	if len(out) < 5 {
		t.Fatalf("the import walk named %d service packages; it did not read the module", len(out))
	}
	return out
}

// fileFuncs are the functions a Go file declares: in a test file, its fuzz
// targets (FuzzX taking one argument) only.
func fileFuncs(path string) ([]string, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	test := strings.HasSuffix(path, "_test.go")
	// A test file without the word declares no fuzz target (an identifier
	// is spelt as it is written), and is not parsed.
	if test && !bytes.Contains(src, []byte("Fuzz")) {
		return nil, nil
	}
	f, err := parser.ParseFile(token.NewFileSet(), path, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok {
			continue
		}
		if !test || (strings.HasPrefix(fd.Name.Name, "Fuzz") && fd.Type.Params.NumFields() == 1) {
			out = append(out, fd.Name.Name)
		}
	}
	return out, nil
}

// readFuzzPackages are the functions, fuzz targets and seed corpora of each
// directory. The files are parsed at once by as many workers as the process
// has threads: parsed one after another, every file of the service took
// past the 2 s bound (TST-012), the generated border asset alone a tenth.
func readFuzzPackages(t *testing.T, dirs []string) map[string]fuzzPackage {
	t.Helper()
	dirs = slices.Compact(slices.Sorted(slices.Values(dirs)))
	type file struct{ dir, path string }
	var files []file
	for _, d := range dirs {
		paths, err := filepath.Glob(filepath.Join(root, d, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range paths {
			files = append(files, file{d, p})
		}
	}
	funcs := make([][]string, len(files))
	errs := make([]error, len(files))
	next := make(chan int)
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for i := range next {
				funcs[i], errs[i] = fileFuncs(files[i].path)
			}
		})
	}
	for i := range files {
		next <- i
	}
	close(next)
	wg.Wait()
	pkgs := make(map[string]fuzzPackage, len(dirs))
	for _, d := range dirs {
		pkgs[d] = fuzzPackage{funcs: map[string]bool{}, targets: map[string]bool{}, corpus: map[string]int{}}
	}
	for i, f := range files {
		if errs[i] != nil {
			t.Fatalf("read %s: %v", f.path, errs[i])
		}
		p := pkgs[f.dir]
		for _, fn := range funcs[i] {
			if strings.HasSuffix(f.path, "_test.go") {
				p.targets[fn] = true
			} else {
				p.funcs[fn] = true
			}
		}
	}
	for d, p := range pkgs {
		for target := range p.targets {
			seeds, _ := filepath.Glob(filepath.Join(root, d, "testdata", "fuzz", target, "*"))
			for _, s := range seeds {
				b, err := os.ReadFile(s)
				if err == nil && strings.HasPrefix(string(b), "go test fuzz v1\n") {
					p.corpus[target]++
				}
			}
		}
	}
	return pkgs
}

func TestFuzzInventory(t *testing.T) {
	req.Covers(t, "TEST-006", "TST-016")
	src, err := os.ReadFile(filepath.Join(root, fuzzInventory))
	if err != nil {
		t.Fatal(err)
	}
	lines, bad := readFuzzInventory(src)
	for _, b := range bad {
		t.Error(b)
	}
	service := servicePackages(t)
	dirs := slices.Clone(service)
	for _, l := range lines {
		if l.pkg != "-" {
			dirs = append(dirs, l.pkg)
		}
	}
	pkgs := readFuzzPackages(t, dirs)
	active := 0
	for _, l := range lines {
		if l.target != "-" {
			active++
		}
	}
	if active < 3 {
		t.Fatalf("the inventory names %d fuzz targets; a check over too few proves nothing", active)
	}
	for _, f := range fuzzInventoryFindings(lines, pkgs, service) {
		t.Error(f)
	}
}

// fuzzTargetFindings (TST-010): a fuzzing job reaches the code under test
// (scripts/fuzz.sh, go test only) or the compose stack it starts
// (scripts/compose-smoke.sh, which refuses a target that is not the
// loopback), and nothing else: no URL in a fuzzing workflow, no network
// client in the fuzz script, and every run step is one of those two.
func fuzzTargetFindings(files map[string]string) []string {
	var out []string
	for _, name := range []string{"fuzz-nightly.yml", "fuzz.sh"} {
		if strings.Contains(files[name], "http://") || strings.Contains(files[name], "https://") {
			out = append(out, name+" names a URL; fuzzing reaches the code under test or the CI-started stack only")
		}
	}
	for _, client := range []string{"curl", "wget", "nc "} {
		if strings.Contains(files["fuzz.sh"], client) {
			out = append(out, "fuzz.sh calls "+strings.TrimSpace(client))
		}
	}
	if !strings.Contains(files["compose-smoke.sh"], loopbackGuard) {
		out = append(out, "compose-smoke.sh no longer refuses a target that is not the loopback")
	}
	runs := regexp.MustCompile(`(?m)^\s+run: (.+)$`).FindAllStringSubmatch(files["fuzz-nightly.yml"], -1)
	if len(runs) == 0 {
		out = append(out, "fuzz-nightly.yml has no run step")
	}
	for _, m := range runs {
		if !slices.ContainsFunc([]string{"scripts/fuzz.sh ", "make compose-test ", "cat fuzz-report.md ", "scripts/night.sh ", "scripts/pull-stack.sh ", "|", "${{ steps.plan.outputs.run }}"}, func(p string) bool { return strings.HasPrefix(m[1], p) }) {
			out = append(out, "fuzz-nightly.yml runs "+m[1]+", which is neither the fuzz script, the compose smoke nor the night's own")
		}
	}
	for _, want := range []string{`mapfile -t targets < <(scripts/fuzz.sh --parts)`, `night.sh plan "${targets[@]}" schema-1 schema-2 schema-3 schema-4 schema-links |`, `fuzz.sh --matrix "$BUDGET" "$PARTS" >>`, "include: ${{ fromJSON(needs.plan.outputs.targets) }}", `fuzz.sh "$BUDGET" fuzz-report.md`, `fuzz.sh --gather fuzz-nightly "$BUDGET"`} {
		if !strings.Contains(files["fuzz-nightly.yml"], want) {
			out = append(out, "fuzz-nightly.yml does not run every target of the inventory: no "+want)
		}
	}
	if strings.Contains(files["ci.yml"], "fuzz.sh --matrix") || strings.Contains(files["ci.yml"], "run: scripts/fuzz.sh") || strings.Contains(files["ci.yml"], "make compose-test") {
		out = append(out, "ci.yml fuzzes, which is the night's")
	}
	if !strings.Contains(files["fuzz-nightly.yml"], `SMOKE_MAX_RESPONSE_TIME: "2.05"`) {
		out = append(out, "fuzz-nightly.yml does not hold the schema-driven run to 2 s plus 50 ms")
	}
	// 500 examples for every operation, over parts that are together all of them.
	for _, want := range []string{`SMOKE_MAX_EXAMPLES: "500"`, `part: ["1", "2", "3", "4", links]`, "SMOKE_PART: ${{ matrix.part == 'links' && 'links' || format('{0}/4', matrix.part) }}"} {
		if !strings.Contains(files["fuzz-nightly.yml"], want) {
			out = append(out, "fuzz-nightly.yml does not give every operation its 500 examples: no "+want)
		}
	}
	sort.Strings(out)
	return out
}

const loopbackGuard = `[[ $API_URL =~ ^http://(localhost|127\.0\.0\.1|\[::1\]):[0-9]+$ ]] ||`

func readFuzzJobFiles(t *testing.T) map[string]string {
	t.Helper()
	files := map[string]string{}
	for name, path := range map[string]string{
		"fuzz-nightly.yml": ".github/workflows/fuzz-nightly.yml",
		"ci.yml":           ".github/workflows/ci.yml",
		"fuzz.sh":          "scripts/fuzz.sh",
		"compose-smoke.sh": "scripts/compose-smoke.sh",
	} {
		b, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = string(b)
	}
	return files
}

func TestFuzzingTargetsOnlyTheCodeOrTheCIStack(t *testing.T) {
	req.Covers(t, "TST-010", "TST-016")
	files := readFuzzJobFiles(t)
	for _, f := range fuzzTargetFindings(files) {
		t.Error(f)
	}
	plants := map[string][2]string{
		"names a URL":              {"fuzz-nightly.yml", "\n# https://example.invalid\n"},
		"fuzz.sh calls curl":       {"fuzz.sh", "\ncurl -s x\n"},
		"neither the fuzz script":  {"fuzz-nightly.yml", "\n        run: ./bin/viafrei-api serve\n"},
		"no longer refuses":        {"compose-smoke.sh", ""},
		"ci.yml fuzzes":            {"ci.yml", "\n        run: scripts/fuzz.sh 20s fuzz-report.md\n"},
		"does not run every":       {"fuzz-nightly.yml", "-parts"},
		"does not hold the schema": {"fuzz-nightly.yml", ""},
		"does not give every":      {"fuzz-nightly.yml", "-examples"},
	}
	for want, p := range plants {
		planted := map[string]string{}
		for k, v := range files {
			planted[k] = v
		}
		switch p[1] {
		case "":
			planted[p[0]] = strings.NewReplacer(loopbackGuard, "", `SMOKE_MAX_RESPONSE_TIME: "2.05"`, "").Replace(planted[p[0]])
		case "-parts":
			planted[p[0]] = strings.Replace(planted[p[0]], `"${targets[@]}" schema-1`, "schema-1", 1)
		case "-examples":
			planted[p[0]] = strings.Replace(planted[p[0]], `SMOKE_MAX_EXAMPLES: "500"`, `SMOKE_MAX_EXAMPLES: "200"`, 1)
		default:
			planted[p[0]] += p[1]
		}
		got := fuzzTargetFindings(planted)
		if !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, want) }) {
			t.Errorf("planted %q, the rules said %v", want, got)
		}
	}
}

func TestFuzzInventoryCanSayNo(t *testing.T) {
	req.Covers(t, "TEST-006", "TST-016")
	good := func() ([]fuzzLine, map[string]fuzzPackage) {
		lines := []fuzzLine{{parser: "configuration", pkg: "p", funcs: []string{"Load"}, target: "FuzzLoad", issue: "-"}}
		for _, n := range namedParsers[1:] {
			lines = append(lines, fuzzLine{parser: n, pkg: "-", target: "-", issue: "#9"})
		}
		pkgs := map[string]fuzzPackage{"p": {funcs: map[string]bool{"Load": true, "helper": true}, targets: map[string]bool{"FuzzLoad": true}, corpus: map[string]int{"FuzzLoad": 3}}}
		return lines, pkgs
	}
	lines, pkgs := good()
	if f := fuzzInventoryFindings(lines, pkgs, []string{"p"}); len(f) != 0 {
		t.Fatalf("the good inventory has findings: %v", f)
	}
	plants := map[string]func([]fuzzLine, map[string]fuzzPackage) []fuzzLine{
		"a parser without a fuzz target": func(l []fuzzLine, p map[string]fuzzPackage) []fuzzLine {
			p["p"].funcs["DecodeCursor"] = true
			return l
		},
		"has no fuzz target FuzzLoad": func(l []fuzzLine, p map[string]fuzzPackage) []fuzzLine {
			delete(p["p"].targets, "FuzzLoad")
			return l
		},
		"fewer than three seed files": func(l []fuzzLine, p map[string]fuzzPackage) []fuzzLine {
			p["p"].corpus["FuzzLoad"] = 2
			return l
		},
		"has no function Load": func(l []fuzzLine, p map[string]fuzzPackage) []fuzzLine {
			delete(p["p"].funcs, "Load")
			return l
		},
		"names the issue that builds it": func(l []fuzzLine, _ map[string]fuzzPackage) []fuzzLine {
			l[1].issue = "-"
			return l
		},
		"has no inventory line": func(l []fuzzLine, _ map[string]fuzzPackage) []fuzzLine {
			return l[:len(l)-1]
		},
		"still names a planning issue": func(l []fuzzLine, _ map[string]fuzzPackage) []fuzzLine {
			l[0].issue = "#16"
			return l
		},
		"names no function": func(l []fuzzLine, _ map[string]fuzzPackage) []fuzzLine {
			l[0].funcs = nil
			return l
		},
		"was not read": func(l []fuzzLine, _ map[string]fuzzPackage) []fuzzLine {
			l[0].pkg = "q"
			return l
		},
	}
	for want, plant := range plants {
		lines, pkgs := good()
		got := fuzzInventoryFindings(plant(lines, pkgs), pkgs, []string{"p"})
		if !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, want) }) {
			t.Errorf("planted %q, the rules said %v", want, got)
		}
	}
	if _, bad := readFuzzInventory([]byte("a\tb\tc\n")); len(bad) != 1 {
		t.Errorf("a short line was read: %v", bad)
	}
}
