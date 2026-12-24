// Command shardplan splits a set of tests into parts that run side by side and
// judges the parts together. A plan names every package in one part, by its
// measured time: test/unit-shards.tsv the unit and handler tests (ci.yml, job
// test-shard), test/integration-shards.tsv the packages that hold integration
// tests (job integration-shard). The packages themselves come on stdin, from
// go list or scripts/integration-packages.sh, so the plan is always held
// against the tree and never against itself.
//
// A package too long for one part is split over several: each but one runs it
// with a -run=REGEXP of its own, the last with -skip= those REGEXPs joined by
// "|", so no test is left out, one added later neither. The filter is an
// argument of the whole go test, so a split package is alone in its parts.
//
//	go list ./... | shardplan -alone "" -plan FILE -part K
//	go list ./... | shardplan -alone "" -plan FILE -o OUT RESULT.json ...
//
// The first form prints the go test arguments of part K: its packages, a
// split one behind its filter. The second reads each part's
// `go test -json` output, part 1 first, prints what each took, and writes them
// joined to OUT, the one file the requirement report reads.
//
// The package -alone names is in no part and runs by itself: internal/perf in
// the integration tests, whose budgets time the queries.
//
// Exit 0 when the plan holds every package once and, in the second form, each
// one finished once in each of its parts; 1 when not; 2 on a usage error or an
// unreadable file.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

const (
	// prog prefixes every message this command prints.
	prog   = "shardplan"
	module = "github.com/mavrovde/viafrei-api/"
	// perf is the package that runs by itself, outside every part, unless
	// -alone names another or none.
	perf = "internal/perf"
)

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(prog, flag.ContinueOnError)
	fs.SetOutput(stderr)
	planPath := fs.String("plan", "", "the plan: part, seconds, package and any filter a line, tab-separated")
	part := fs.Int("part", 0, "print the go test arguments of this part")
	alone := fs.String("alone", perf, "the package that is in no part, empty for none")
	joined := fs.String("o", "", "write the parts' results, joined, to this file")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *planPath == "" || (*part > 0) == (*joined != "") || (*part > 0) != (fs.NArg() == 0) {
		fmt.Fprintln(stderr, prog+": wants -plan FILE and either -part K or -o OUT with every part's results")
		return 2
	}
	src, err := os.ReadFile(filepath.Clean(*planPath)) // #nosec G304 -- a path the caller names
	if err != nil {
		fmt.Fprintln(stderr, prog+":", err)
		return 2
	}
	tree, err := io.ReadAll(stdin)
	if err != nil {
		fmt.Fprintln(stderr, prog+":", err)
		return 2
	}
	plan, found := read(string(src), strings.Fields(string(tree)), *alone)
	if len(found) > 0 {
		return report(stderr, found)
	}
	if *part > 0 {
		return printPart(plan, *part, stdout, stderr)
	}
	return gather(plan, fs.Args(), *joined, stdout, stderr)
}

// report prints what is wrong and returns the exit code for it.
func report(stderr io.Writer, found []string) int {
	for _, f := range found {
		fmt.Fprintln(stderr, prog+":", f)
	}
	return 1
}

// line is one line of the plan: a package and, when it is split, its filter.
type line struct{ pkg, filter string }

// read reads the plan and holds it against the tree's packages: every one but
// alone stands in one part, or split over several, and no line names a
// package that is gone. The parts are 1 to n, none empty.
func read(src string, tree []string, alone string) (plan [][]line, found []string) {
	want := map[string]bool{}
	for _, p := range tree {
		if p = strings.TrimPrefix(p, module); p != alone {
			want[p] = true
		}
	}
	if len(want) == 0 {
		return nil, []string{"no package read from go list"}
	}
	seen := map[string][]string{}
	for i, l := range strings.Split(src, "\n") {
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		f := strings.Split(l, "\t")
		if len(f) == 3 {
			f = append(f, "")
		}
		if len(f) != 4 {
			found = append(found, fmt.Sprintf("line %d is not part, seconds, package and any filter", i+1))
			continue
		}
		k, kerr := strconv.Atoi(f[0])
		secs, serr := strconv.Atoi(f[1])
		if kerr != nil || serr != nil || secs < 0 || k < 1 || k > len(plan)+1 {
			found = append(found, fmt.Sprintf("line %d: part %q or seconds %q cannot be (parts count up from 1)", i+1, f[0], f[1]))
			continue
		}
		if k > len(plan) {
			plan = append(plan, nil)
		}
		if !want[f[2]] {
			found = append(found, f[2]+" is in the plan and is no package to run in a part")
			continue
		}
		seen[f[2]] = append(seen[f[2]], f[3])
		plan[k-1] = append(plan[k-1], line{f[2], f[3]})
	}
	for p := range want {
		if len(seen[p]) == 0 {
			found = append(found, p+" is in no part: add it to the lighter one")
		} else if !whole(seen[p]) {
			found = append(found, fmt.Sprintf("%s is in the plan as %q: want one line, or a -run= a part and one last -skip= of the same tests joined by |", p, seen[p]))
		}
	}
	for i, part := range plan {
		for _, l := range part {
			if l.filter != "" && len(part) > 1 {
				found = append(found, fmt.Sprintf("%s is split and is not alone in part %d", l.pkg, i+1))
			}
		}
	}
	slices.Sort(found)
	return plan, found
}

// whole reports whether a package's filters, one a line of the plan, run each
// of its tests: one line without a filter, or one -run= a part and one -skip=
// of all of them joined by "|". A test is so left out by none; one that two
// -run= name would run twice, which costs time and hides nothing. A regexp with
// a slash also filters subtests, which the two flags do not split alike, so it
// is refused.
func whole(filters []string) bool {
	if len(filters) == 1 {
		return filters[0] == ""
	}
	var runs []string
	skip := ""
	for _, f := range filters {
		if run, ok := strings.CutPrefix(f, "-run="); ok && run != "" && !strings.Contains(run, "/") {
			runs = append(runs, run)
			continue
		}
		s, ok := strings.CutPrefix(f, "-skip=")
		if !ok || skip != "" {
			return false
		}
		skip = s
	}
	_, err := regexp.Compile(skip)
	return len(runs) > 0 && skip == strings.Join(runs, "|") && err == nil
}

func printPart(plan [][]line, part int, stdout, stderr io.Writer) int {
	if part > len(plan) {
		return report(stderr, []string{fmt.Sprintf("no part %d of %d", part, len(plan))})
	}
	for _, l := range plan[part-1] {
		if l.filter != "" {
			fmt.Fprintln(stdout, l.filter)
		}
		fmt.Fprintln(stdout, module+l.pkg)
	}
	return 0
}

// event is what this command reads of a `go test -json` line.
type event struct {
	Action  string  `json:"Action"`
	Package string  `json:"Package"`
	Test    string  `json:"Test"`
	Elapsed float64 `json:"Elapsed"`
}

// gather checks that each package finished once in each of its parts, and joins
// the results.
func gather(plan [][]line, paths []string, out string, stdout, stderr io.Writer) int {
	if len(paths) != len(plan) {
		return report(stderr, []string{fmt.Sprintf("%d results for %d parts", len(paths), len(plan))})
	}
	var all bytes.Buffer
	var found []string
	for i, path := range paths {
		b, err := os.ReadFile(filepath.Clean(path)) // #nosec G304 G703 -- a path the caller names
		if err != nil {
			fmt.Fprintln(stderr, prog+":", err)
			return 2
		}
		all.Write(b)
		secs, bad := finished(b, plan[i])
		for _, f := range bad {
			found = append(found, fmt.Sprintf("part %d: %s", i+1, f))
		}
		fmt.Fprintf(stdout, "%s: part %d: %d packages, %.0f s in their tests\n", prog, i+1, len(plan[i]), secs)
	}
	if len(found) > 0 {
		return report(stderr, found)
	}
	if err := os.WriteFile(filepath.Clean(out), all.Bytes(), 0o600); err != nil { // #nosec G703 -- a path the caller names
		fmt.Fprintln(stderr, prog+":", err)
		return 2
	}
	return 0
}

// finished holds one part's results against its packages and returns the
// seconds they took.
func finished(results []byte, packages []line) (secs float64, found []string) {
	ended := map[string]int{}
	sc := bufio.NewScanner(bytes.NewReader(results))
	sc.Buffer(nil, len(results)+1)
	for sc.Scan() {
		var e event
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			found = append(found, "a line is not test JSON")
			continue
		}
		if e.Test != "" {
			continue
		}
		p := strings.TrimPrefix(e.Package, module)
		switch e.Action {
		case "fail":
			found = append(found, p+" failed")
			ended[p]++
		case "pass", "skip":
			ended[p]++
			secs += e.Elapsed
		}
	}
	for _, l := range packages {
		if ended[l.pkg] != 1 {
			found = append(found, fmt.Sprintf("%s finished %d times, not once", l.pkg, ended[l.pkg]))
		}
		delete(ended, l.pkg)
	}
	for p := range ended {
		found = append(found, p+" ran and is not of this part")
	}
	slices.Sort(found)
	return secs, found
}
