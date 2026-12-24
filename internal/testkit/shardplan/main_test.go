package main

import (
	"bytes"
	"errors"
	"go/build"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

const (
	tree   = module + "a\n" + module + "b\n" + module + "c\n" + module + perf + "\n"
	plan   = "# a comment\n1\t600\ta\n2\t9\tb\n2\t1\tc\n"
	passA  = `{"Action":"start","Package":"` + module + `a"}` + "\n" + `{"Action":"pass","Package":"` + module + `a","Test":"TestX","Elapsed":1}` + "\n" + `{"Action":"pass","Package":"` + module + `a","Elapsed":600}` + "\n"
	passBC = `{"Action":"pass","Package":"` + module + `b","Elapsed":8.6}` + "\n" + `{"Action":"skip","Package":"` + module + `c","Elapsed":0}` + "\n"
)

func file(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func call(stdin string, args ...string) (code int, stdout, stderr string) {
	var out, errb bytes.Buffer
	code = run(args, strings.NewReader(stdin), &out, &errb)
	return code, out.String(), errb.String()
}

func TestAPartIsPrinted(t *testing.T) {
	p := file(t, plan)
	if code, out, errs := call(tree, "-plan", p, "-part", "2"); code != 0 || out != module+"b\n"+module+"c\n" {
		t.Fatalf("exit %d, %q, %s", code, out, errs)
	}
	if code, out, errs := call(tree, "-plan", p, "-part", "3"); code != 1 || out != "" || !strings.Contains(errs, "no part 3 of 2") {
		t.Errorf("a part that is not there: exit %d, %q, %s", code, out, errs)
	}
}

const root = "../../.."

// treePackages are the module's packages the way go list names them: every
// directory with a Go file it compiles, leaving out testdata and names that
// begin with a dot or an underscore; with tagged, only those with a file that
// the integration tag alone compiles, as scripts/integration-packages.sh does.
func treePackages(t *testing.T, tagged bool) []string {
	t.Helper()
	plain, ctx := build.Default, build.Default
	ctx.BuildTags = []string{"integration"}
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			dir, name := filepath.Split(p)
			if strings.HasSuffix(name, ".go") {
				if ok, err := ctx.MatchFile(dir, name); err != nil {
					return err
				} else if untagged, err := plain.MatchFile(dir, name); err != nil {
					return err
				} else if tagged && ok && !untagged || !tagged && untagged {
					rel, _ := filepath.Rel(root, dir)
					out = append(out, filepath.ToSlash(rel))
				}
			}
			return nil
		}
		if n := d.Name(); p != root && (n == "testdata" || n == "node_modules" || strings.HasPrefix(n, ".") || strings.HasPrefix(n, "_")) {
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func TestEveryPackageIsInThePlan(t *testing.T) {
	req.Covers(t, "TST-011", "TST-012")
	for _, c := range []struct {
		file, alone string
		tagged      bool
		least       int
	}{
		{"unit-shards.tsv", "", false, 50},
		{"integration-shards.tsv", perf, true, 8},
	} {
		tree := treePackages(t, c.tagged)
		if len(tree) < c.least || !slices.Contains(tree, "internal/adapters/store") || !slices.Contains(tree, perf) {
			t.Fatalf("%s: %d packages read; the walk read the wrong tree", c.file, len(tree))
		}
		src, err := os.ReadFile(filepath.Join(root, "test", c.file))
		if err != nil {
			t.Fatal(err)
		}
		_, found := read(string(src), tree, c.alone)
		for _, f := range found {
			t.Error("test/" + c.file + ": " + f)
		}
		if _, found := read(string(src), append(tree, "internal/new"), c.alone); len(found) != 1 || !strings.HasPrefix(found[0], "internal/new is in no part") {
			t.Errorf("%s: a new package: %q", c.file, found)
		}
	}
}

// The script behind the integration plan names the packages the walk
// finds, so a package with a first integration test cannot stay out of CI.
func TestTheScriptNamesTheIntegrationPackages(t *testing.T) {
	req.Covers(t, "TST-011")
	b, err := os.ReadFile(filepath.Join(root, "scripts", "integration-packages.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `go list -f "$files" ./... | sort >"$work/plain"`) ||
		!strings.Contains(string(b), `go list -tags integration -f "$files" ./... | sort >"$work/tagged"`) {
		t.Error("scripts/integration-packages.sh does not compare the files with and without the integration tag")
	}
}

// A package split over two parts is printed behind its filter and finishes
// once in each.
func TestASplitPackage(t *testing.T) {
	p := file(t, "1\t300\ta\t-run=^Test[A-K]\n2\t300\ta\t-skip=^Test[A-K]\n3\t9\tb\n3\t1\tc\n")
	for part, want := range map[string]string{"1": "-run=^Test[A-K]\n" + module + "a\n", "2": "-skip=^Test[A-K]\n" + module + "a\n"} {
		if code, out, errs := call(tree, "-plan", p, "-part", part); code != 0 || out != want {
			t.Errorf("part %s: exit %d, %q, %s", part, code, out, errs)
		}
	}
	out := filepath.Join(t.TempDir(), "all.json")
	if code, _, errs := call(tree, "-plan", p, "-o", out, file(t, passA), file(t, passA), file(t, passBC)); code != 0 {
		t.Errorf("exit %d, %s", code, errs)
	}
	if code, _, errs := call(tree, "-plan", p, "-o", out, file(t, passA), file(t, ""), file(t, passBC)); code != 1 || !strings.Contains(errs, "part 2: a finished 0 times") {
		t.Errorf("a half that did not run: exit %d, %s", code, errs)
	}
}

// A package may be split over more than two parts: each -run= names its own
// tests and the last part skips all of theirs.
func TestAPackageSplitInThree(t *testing.T) {
	p := file(t, "1\t1\ta\t-run=^TestA\n2\t1\ta\t-run=^TestB\n3\t1\ta\t-skip=^TestA|^TestB\n4\t9\tb\n4\t1\tc\n4\t1\t"+perf+"\n")
	if code, out, errs := call(tree, "-alone", "", "-plan", p, "-part", "3"); code != 0 || out != "-skip=^TestA|^TestB\n"+module+"a\n" {
		t.Errorf("exit %d, %q, %s", code, out, errs)
	}
}

// Every way a plan and the tree can disagree stops the part before a test
// runs, so no package is left out unseen.
func TestAPlanThatIsNotTheTreeIsRefused(t *testing.T) {
	for name, c := range map[string]struct{ plan, tree, want string }{
		"in no part":     {plan, tree + module + "new\n", "new is in no part"},
		"twice":          {plan + "1\t1\tb\n", tree, "b is in the plan as"},
		"half a package": {strings.Replace(plan, "\ta\n", "\ta\t-run=^TestA\n", 1), tree, "a is in the plan as"},
		"other halves":   {"1\t1\ta\t-run=^TestA\n2\t1\ta\t-skip=^TestB\n3\t1\tb\n3\t1\tc\n", tree, "a is in the plan as"},
		"three halves":   {"1\t1\ta\t-run=^TestA\n2\t1\ta\t-skip=^TestA\n3\t1\ta\t-skip=^TestA\n4\t1\tb\n4\t1\tc\n", tree, "a is in the plan as"},
		"no regexp":      {"1\t1\ta\t-run=[\n2\t1\ta\t-skip=[\n3\t1\tb\n3\t1\tc\n", tree, "a is in the plan as"},
		"subtests split": {"1\t1\ta\t-run=A/b\n2\t1\ta\t-skip=A/b\n3\t1\tb\n3\t1\tc\n", tree, "a is in the plan as"},
		"three, not all": {"1\t1\ta\t-run=^TestA\n2\t1\ta\t-run=^TestB\n3\t1\ta\t-skip=^TestA\n4\t1\tb\n4\t1\tc\n", tree, "a is in the plan as"},
		"no filter once": {"1\t1\ta\t-run=^TestA\n2\t1\ta\t-skip=^TestA\n3\t1\ta\n4\t1\tb\n4\t1\tc\n", tree, "a is in the plan as"},
		"not alone":      {"1\t1\ta\t-run=^TestA\n2\t1\ta\t-skip=^TestA\n2\t1\tb\n2\t1\tc\n", tree, "a is split and is not alone in part 2"},
		"gone":           {plan + "2\t1\told\n", tree, "old is in the plan and is no package"},
		"perf in a part": {plan + "2\t1\t" + perf + "\n", tree, perf + " is in the plan and is no package"},
		"two fields":     {plan + "2\tb\n", tree, "line 5 is not part, seconds, package"},
		"no part number": {plan + "x\t1\tb\n", tree, `part "x"`},
		"part zero":      {plan + "0\t1\tb\n", tree, `part "0"`},
		"a part skipped": {plan + "4\t1\tb\n", tree, `part "4"`},
		"no seconds":     {plan + "2\tlong\tb\n", tree, `seconds "long"`},
		"negative time":  {plan + "2\t-1\tb\n", tree, `seconds "-1"`},
		"an empty tree":  {plan, module + perf + "\n", "no package read from go list"},
	} {
		if code, out, errs := call(c.tree, "-plan", file(t, c.plan), "-part", "1"); code != 1 || out != "" || !strings.Contains(errs, c.want) {
			t.Errorf("%s: exit %d, %q, %s", name, code, out, errs)
		}
	}
}

func TestThePartsAreJoined(t *testing.T) {
	out := filepath.Join(t.TempDir(), "all.json")
	code, printed, errs := call(tree, "-plan", file(t, plan), "-o", out, file(t, passA), file(t, passBC))
	if code != 0 || !strings.Contains(printed, "part 1: 1 packages, 600 s") || !strings.Contains(printed, "part 2: 2 packages, 9 s") {
		t.Fatalf("exit %d, %q, %s", code, printed, errs)
	}
	if b, err := os.ReadFile(out); err != nil || string(b) != passA+passBC {
		t.Errorf("joined %q, %v", b, err)
	}
}

// A package that did not finish once, in its own part, is a failure, and
// nothing is written for the report to read.
func TestAPackageThatDidNotFinishOnce(t *testing.T) {
	for want, bc := range map[string]string{
		"part 2: c finished 0 times":         strings.Split(passBC, "\n")[0] + "\n",
		"part 2: b finished 2 times":         passBC + strings.Split(passBC, "\n")[0] + "\n",
		"part 2: b failed":                   strings.Replace(passBC, `"pass"`, `"fail"`, 1),
		"part 2: a ran and is not of this":   passBC + passA,
		"part 2: a line is not test JSON":    passBC + "panic\n",
		"part 2: b finished 0 times, not on": "",
	} {
		out := filepath.Join(t.TempDir(), "all.json")
		code, _, errs := call(tree, "-plan", file(t, plan), "-o", out, file(t, passA), file(t, bc))
		if _, err := os.Stat(out); code != 1 || !strings.Contains(errs, want) || err == nil {
			t.Errorf("%s: exit %d, %s, written: %v", want, code, errs, err == nil)
		}
	}
	if code, _, errs := call(tree, "-plan", file(t, plan), "-o", "x", file(t, passA)); code != 1 || !strings.Contains(errs, "1 results for 2 parts") {
		t.Errorf("a part without results: exit %d, %s", code, errs)
	}
}

func TestUsageAndUnreadableFiles(t *testing.T) {
	p, a, bc := file(t, plan), file(t, passA), file(t, passBC)
	none := filepath.Join(t.TempDir(), "none", "f")
	for name, args := range map[string][]string{
		"nothing":        nil,
		"unknown flag":   {"-x"},
		"no plan":        {"-part", "1"},
		"neither form":   {"-plan", p},
		"both forms":     {"-plan", p, "-part", "1", "-o", "x"},
		"part and file":  {"-plan", p, "-part", "1", a},
		"no results":     {"-plan", p, "-o", "x"},
		"plan not there": {"-plan", none, "-part", "1"},
		"no result file": {"-plan", p, "-o", "x", a, none},
		"out not there":  {"-plan", p, "-o", none, a, bc},
	} {
		if code, _, errs := call(tree, args...); code != 2 || errs == "" {
			t.Errorf("%s: exit %d, %q", name, code, errs)
		}
	}
	var out, errb bytes.Buffer
	if code := run([]string{"-plan", p, "-part", "1"}, iotest.ErrReader(errors.New("closed")), &out, &errb); code != 2 || !strings.Contains(errb.String(), "closed") {
		t.Errorf("an unreadable list: exit %d, %s", code, errb.String())
	}
}
