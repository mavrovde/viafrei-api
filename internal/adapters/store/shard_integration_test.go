//go:build integration

package store_test

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// shard splits the parity set across jobs that run side by side (-args
// -parity -parity.shard=k/n), so none of them nears the test time cap.
// Shard 1 is the world shard: worldTest alone, every one of its questions
// (it loads a world of its own, the longest test of the package, and a
// share of it in every shard loaded that world in every shard). Shards 2
// to n split the rest: every (n-1)-th other top-level test of the package,
// by name, and every (n-1)-th statement of namedTest, which runs in each
// of them over its part of the statements (shardTests, caseInShard). Each
// shard writes what it compared to -parity.ran; paritygather judges the
// shards together whether every named statement ran and compared rows,
// which no shard alone can. TestTheShardsPartitionThePackage proves that
// the shards together run every test once.
var (
	shardFlag = flag.String("parity.shard", "", "k/n: run the k-th of n shards of the package's tests (1 the world shard)")
	ranPath   = flag.String("parity.ran", "", "write the statements this run compared, as JSON, to this file")
)

// worldTest runs alone in shard 1; namedTest in each of the other shards,
// over its part of the statements its parity cases name.
const (
	worldTest = "TestResolveTheWorldOverTheStatements"
	namedTest = "TestNamedStatementsAnswerAsTheViews"
)

// shardK and shardN are the shard this run is, 1 of 1 when unsharded.
var shardK, shardN = 1, 1

// errShard is a -parity.shard the run cannot honour.
var errShard = errors.New("-parity.shard wants k/n with 1 <= k <= n and n >= 2, and no -run beside it")

// setShard reads -parity.shard and narrows -test.run to the shard's tests,
// found in the package's test files in dir.
func setShard(dir string) error {
	if *shardFlag == "" {
		return nil
	}
	ks, ns, ok := strings.Cut(*shardFlag, "/")
	k, kerr := strconv.Atoi(ks)
	n, nerr := strconv.Atoi(ns)
	if !ok || kerr != nil || nerr != nil || n < 2 || k < 1 || k > n || flag.Lookup("test.run").Value.String() != "" {
		return fmt.Errorf("%w: %q", errShard, *shardFlag)
	}
	names, err := topLevelTests(dir)
	if err != nil {
		return err
	}
	shardK, shardN = k, n
	return flag.Set("test.run", "^("+strings.Join(shardTests(names, k, n), "|")+")$")
}

// shardTests are the top-level tests of names shard k of n runs: worldTest
// alone in shard 1; namedTest and every (n-1)-th other test in the others.
func shardTests(names []string, k, n int) []string {
	if k == 1 {
		return []string{worldTest}
	}
	var run []string
	i := 0
	for _, name := range names {
		switch name {
		case worldTest:
		case namedTest:
			run = append(run, name)
		default:
			if i%(n-1) == k-2 {
				run = append(run, name)
			}
			i++
		}
	}
	return run
}

// caseInShard reports whether shard k of n compares namedTest's i-th
// statement: every one unsharded, every (n-1)-th in shards 2 to n.
func caseInShard(i, k, n int) bool { return n == 1 || k > 1 && i%(n-1) == k-2 }

// inShard reports whether namedTest's i-th statement is this run's.
func inShard(i int) bool { return caseInShard(i, shardK, shardN) }

// topLevelTests are the names, sorted, of the Test functions of the test
// files in dir that an integration build compiles.
func topLevelTests(dir string) ([]string, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
	if err != nil {
		return nil, err
	}
	var out []string
	fset := token.NewFileSet()
	for _, f := range files {
		file, err := parser.ParseFile(fset, f, nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		if !built(file) {
			continue
		}
		for _, d := range file.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && isTest(fn) {
				out = append(out, fn.Name.Name)
			}
		}
	}
	slices.Sort(out)
	return out, nil
}

// built reports whether an integration build compiles file.
func built(file *ast.File) bool {
	for _, g := range file.Comments {
		if g.Pos() >= file.Package {
			break
		}
		for _, c := range g.List {
			if !constraint.IsGoBuild(c.Text) {
				continue
			}
			x, err := constraint.Parse(c.Text)
			if err != nil {
				return false
			}
			return x.Eval(func(tag string) bool { return tag == "integration" || tag == runtime.GOOS || tag == runtime.GOARCH })
		}
	}
	return true
}

// isTest reports whether fn is a test function: TestXxx(t *testing.T).
func isTest(fn *ast.FuncDecl) bool {
	name, ok := strings.CutPrefix(fn.Name.Name, "Test")
	if !ok || name == "Main" || (name != "" && strings.ToUpper(name[:1]) != name[:1]) {
		return false
	}
	p := fn.Type.Params.List
	if len(p) != 1 {
		return false
	}
	star, ok := p[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	s, ok := star.X.(*ast.SelectorExpr)
	return ok && s.Sel.Name == "T"
}

// ranStatement is one named statement's line of a -parity.ran file.
type ranStatement struct {
	Name string `json:"name"`
	Runs int    `json:"runs"`
	Rows int    `json:"rows"`
	// Accept is why the full set accepts the statement unrun ("unrun") or
	// with no row compared ("norows"), with the reason; empty when it
	// accepts neither.
	Accept string `json:"accept,omitempty"`
}

// writeRan writes, when -parity.ran names a file, each named statement's
// runs and rows compared and what the full set accepts of it.
func writeRan(runs, rows map[string]int, reads []string, accept func(string) string) error {
	if *ranPath == "" {
		return nil
	}
	out := struct {
		Shard      string         `json:"shard"`
		Statements []ranStatement `json:"statements"`
	}{Shard: fmt.Sprintf("%d/%d", shardK, shardN)}
	for _, name := range reads {
		out.Statements = append(out.Statements, ranStatement{Name: name, Runs: runs[name], Rows: rows[name], Accept: accept(name)})
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(*ranPath, append(b, '\n'), 0o600)
}

// partitionFindings lists where n shards (tests, cases) fail to run every
// unit of the package exactly once: each top-level test of names but
// namedTest, and each of namedTest's ncases statements.
func partitionFindings(names []string, ncases, n int, tests func([]string, int, int) []string, cases func(int, int, int) bool) []string {
	seen := map[string][]int{}
	for k := 1; k <= n; k++ {
		for _, name := range tests(names, k, n) {
			if name != namedTest {
				seen[name] = append(seen[name], k)
				continue
			}
			for i := range ncases {
				if cases(i, k, n) {
					u := fmt.Sprintf("%s/%d", namedTest, i)
					seen[u] = append(seen[u], k)
				}
			}
		}
	}
	var units []string
	for _, name := range names {
		if name != namedTest {
			units = append(units, name)
		}
	}
	for i := range ncases {
		units = append(units, fmt.Sprintf("%s/%d", namedTest, i))
	}
	var out []string
	for _, u := range units {
		if len(seen[u]) != 1 {
			out = append(out, fmt.Sprintf("%s runs in shards %v of %d", u, seen[u], n))
		}
		delete(seen, u)
	}
	for u := range seen {
		out = append(out, fmt.Sprintf("%s runs in a shard and is no test of the package", u))
	}
	slices.Sort(out)
	return out
}

// TestTheShardsPartitionThePackage proves that the parity shards, as the
// local script counts them (its default n, which ci.yml's matrix and the
// Makefile count alike: TestTheParityShardsAreCountedAlike), run every test
// of the package once: the world test alone in shard 1, which the script
// names, every other test in one shard, and each statement of namedTest in
// one shard.
func TestTheShardsPartitionThePackage(t *testing.T) {
	b, err := os.ReadFile("../../../scripts/parity-shards.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(b)
	m := regexp.MustCompile(`(?m)^n=\$\{2:-([0-9]+)\}$`).FindStringSubmatch(script)
	if m == nil {
		t.Fatal("parity-shards.sh states no default shard count")
	}
	n, _ := strconv.Atoi(m[1])
	if !strings.Contains(script, "\nworld="+worldTest+"\n") {
		t.Errorf("parity-shards.sh does not name %s as its world shard", worldTest)
	}
	names, err := topLevelTests(".")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(names, worldTest) || !slices.Contains(names, namedTest) || !slices.Contains(names, "TestTheShardsPartitionThePackage") {
		t.Fatalf("the package's tests were not all found: %d names", len(names))
	}
	for _, sn := range []int{n, 2, 7} {
		for _, f := range partitionFindings(names, len(namedCases), sn, shardTests, caseInShard) {
			t.Errorf("%d shards: %s", sn, f)
		}
	}
	if got := shardTests(names, 1, n); !slices.Equal(got, []string{worldTest}) {
		t.Errorf("shard 1 runs %v, not the world test alone", got)
	}
	// each kind of fault is reported: a test dropped, a test run twice, a
	// statement run in two shards, a statement run in none
	planted := map[string][2]any{
		"dropped": {func(ns []string, k, n int) []string {
			return slices.DeleteFunc(shardTests(ns, k, n), func(s string) bool { return s == names[len(names)-1] })
		}, caseInShard},
		"twice":      {func(ns []string, k, n int) []string { return append(shardTests(ns, k, n), names[0]) }, caseInShard},
		"case twice": {shardTests, func(i, k, n int) bool { return caseInShard(i, k, n) || i == 0 && k == n }},
		"case none":  {shardTests, func(i, k, n int) bool { return i != 0 && caseInShard(i, k, n) }},
		"world shared": {func(ns []string, k, n int) []string {
			return append(shardTests(ns, k, n), worldTest)
		}, caseInShard},
	}
	for name, p := range planted {
		if len(partitionFindings(names, max(len(namedCases), 1), n, p[0].(func([]string, int, int) []string), p[1].(func(int, int, int) bool))) == 0 {
			t.Errorf("a planted %s fault was not reported", name)
		}
	}
	if len(partitionFindings(append(slices.Clone(names), "TestNotRun"), len(namedCases), n,
		func(_ []string, k, n int) []string { return shardTests(names, k, n) }, caseInShard)) == 0 {
		t.Error("a test no shard runs was not reported")
	}
}
