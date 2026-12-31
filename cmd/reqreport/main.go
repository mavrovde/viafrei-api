// Command reqreport maps test results to the requirement catalogue
// (TEST-001, TEST-002, TST-011).
//
//	reqreport catalogue -wiki DIR > test/requirements/catalogue.tsv
//	reqreport check -scope test/requirements/scope/0.2.0.txt \
//	    -results unit=test-unit.json -results integration=test-integration.json \
//	    -again unit=test-unit-again.json -elsewhere unit=test-unit-elsewhere.json \
//	    -report requirement-report.md -completion completion-report.md
//	reqreport again -results test-unit.json -o test-unit-again.json -- -race
//	reqreport again -results test-unit.json -first test-unit-again.json -o test-unit-elsewhere.json -- -race
//
// again runs each passed test past its time bound twice more, with the given
// `go test` flags, in the job that measured it: check judges the median, so a
// slow moment of a shared machine is no finding and a slow test is. With
// -first, what that job measured again, it is run in another job, on another
// machine, and measures three times what is still past its bound: check judges
// the lower of the two machines' medians, so a slow machine alone is no finding.
//
// Each measurement is a process of its own, as the run that found the test slow
// was: what a process does once (a sync.Once, a package's variable, a cache) is
// paid in each, where -count would pay it in the first and call the rest quick.
// The tests of a run keep one order (-shuffle=off), so what they share is paid
// by the same one each time and not by each in turn.
//
// check exits 1 on a finding (an in-scope requirement without a passing test,
// an unknown ID on a test, a failed or over-long test) and 2 when it cannot
// read its inputs; it never passes over an empty input. A test that took more
// than 80 % of its time bound is named as a warning.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/mavrovde/viafrei-api/internal/reqreport"
	"github.com/mavrovde/viafrei-api/internal/testkit/pace"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: reqreport catalogue|again|check [flags]")
		return 2
	}
	switch args[0] {
	case "catalogue":
		return catalogue(args[1:], stdout, stderr)
	case "again":
		return again(args[1:], stdout, stderr)
	case "check":
		return check(args[1:], stdout, stderr)
	}
	fmt.Fprintf(stderr, "unknown command %q; known: catalogue, again, check\n", args[0])
	return 2
}

func catalogue(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("catalogue", flag.ContinueOnError)
	fs.SetOutput(stderr)
	wiki := fs.String("wiki", "", "path of a checkout of the wiki")
	if err := fs.Parse(args); err != nil || *wiki == "" {
		fmt.Fprintln(stderr, "catalogue needs -wiki DIR")
		return 2
	}
	reqs, err := reqreport.FromWiki(*wiki)
	if err == nil {
		err = reqreport.WriteCatalogue(stdout, reqs)
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	return 0
}

// goTest runs `go` with args, its standard output to out; tests replace it.
var goTest = func(args []string, out, stderr io.Writer) error {
	// by its full path: LookPath refuses a go that only a relative PATH entry finds
	bin, err := exec.LookPath("go")
	if err != nil {
		return err
	}
	c := exec.Command(bin, args...) // #nosec G204 -- the go command, the tests the caller's own run named
	c.Stdout, c.Stderr = out, stderr
	return c.Run()
}

func again(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("again", flag.ContinueOnError)
	fs.SetOutput(stderr)
	results := fs.String("results", "", "the `go test -json` output to measure again from")
	first := fs.String("first", "", "what `reqreport again` wrote on the machine of -results; this one is another, and measures what is past its bound there")
	to := fs.String("o", "", "write the new measurements (go test -json) here; empty when none was needed")
	if err := fs.Parse(args); err != nil || *results == "" || *to == "" {
		fmt.Fprintln(stderr, "again needs -results FILE and -o FILE, then -- and the flags of go test")
		return 2
	}
	tests, err := readResults("again", *results)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	times := pace.Measures - 1
	if *first != "" {
		more, err := readAll("-again", []string{"again=" + *first})
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		tests, times = reqreport.Remeasured(tests, more), pace.Measures
	}
	out, err := os.Create(*to)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	runs, left := reqreport.Again(tests)
	n := 0
	for _, r := range runs {
		n += len(r.Tests)
		fmt.Fprintf(stdout, "past its bound, measured again: %s %s\n", r.Package, strings.Join(r.Tests, ", "))
		cmd := slices.Concat([]string{"test", "-json", "-count=1"}, fs.Args(), []string{"-shuffle=off"}, r.Args())
		for range times {
			var exit *exec.ExitError
			// A test that fails now is in the output, and check says so.
			if err := goTest(cmd, out, stderr); err != nil && !errors.As(err, &exit) {
				fmt.Fprintln(stderr, errors.Join(err, out.Close()))
				return 2
			}
		}
	}
	if err := out.Close(); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if left > 0 {
		fmt.Fprintf(stdout, "reqreport: %d tests are past their bounds, too many to measure again: each is judged by the time it has\n", left)
	}
	fmt.Fprintf(stdout, "reqreport: %d of %d tests measured again\n", n, len(tests))
	return 0
}

// readResults reads one file of `go test -json` output.
func readResults(level, path string) ([]reqreport.TestResult, error) {
	f, err := openNamed(path)
	if err != nil {
		return nil, err
	}
	ts, err := reqreport.ReadResults(level, f)
	return ts, errors.Join(err, f.Close())
}

type resultFlags []string

func (r *resultFlags) String() string     { return strings.Join(*r, ",") }
func (r *resultFlags) Set(v string) error { *r = append(*r, v); return nil }

func check(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cat := fs.String("catalogue", "test/requirements/catalogue.tsv", "the requirement catalogue")
	scope := fs.String("scope", "", "the milestone's in-scope list")
	report := fs.String("report", "", "write the requirement report (Markdown) here")
	completion := fs.String("completion", "", "write the draft test completion report (Markdown) here")
	version := fs.String("version", "unreleased", "the release the report is for")
	commit := fs.String("commit", "unknown", "commit the results belong to")
	var results, measured, second resultFlags
	fs.Var(&results, "results", "LEVEL=FILE of `go test -json` output; repeat per level")
	fs.Var(&measured, "again", "LEVEL=FILE of what `reqreport again` measured; repeat per level, an empty file when nothing was")
	fs.Var(&second, "elsewhere", "LEVEL=FILE of what `reqreport again -first` measured on another machine; repeat per level, an empty file when nothing was")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	r, err := load(*cat, *scope, results, measured, second)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	m := reqreport.Meta{Version: *version, Scope: *scope, Commit: *commit, Generated: time.Now().UTC().Format(time.RFC3339)}
	if err := writeTo(*report, r, m, reqreport.WriteRequirementReport); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if err := writeTo(*completion, r, m, reqreport.WriteCompletionDraft); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	for _, n := range r.Notes {
		fmt.Fprintln(stdout, "past its bound on the first machine alone:", n)
	}
	for _, n := range r.Near {
		fmt.Fprintln(stdout, "::warning::close to its time bound:", n)
	}
	for _, f := range r.Findings {
		fmt.Fprintln(stdout, "FAIL:", f)
	}
	fmt.Fprintln(stdout, r.Summary())
	if r.Failed() {
		return 1
	}
	return 0
}

func load(catPath, scopePath string, results, measured, second []string) (*reqreport.Report, error) {
	if scopePath == "" || len(results) == 0 {
		return nil, errors.New("check needs -scope and at least one -results LEVEL=FILE")
	}
	f, err := openNamed(catPath)
	if err != nil {
		return nil, err
	}
	cat, err := reqreport.ReadCatalogue(f)
	_ = f.Close()
	if err != nil {
		return nil, err
	}
	s, err := openNamed(scopePath)
	if err != nil {
		return nil, err
	}
	scope, err := reqreport.ReadScope(s)
	_ = s.Close()
	if err != nil {
		return nil, err
	}
	tests, err := readAll("-results", results)
	if err != nil {
		return nil, err
	}
	more, err := readAll("-again", measured)
	if err != nil {
		return nil, err
	}
	other, err := readAll("-elsewhere", second)
	if err != nil {
		return nil, err
	}
	return reqreport.Check(cat, scope, len(results), reqreport.Elsewhere(reqreport.Remeasured(tests, more), other)), nil
}

// readAll reads the files of a flag's LEVEL=FILE values. An empty file is an
// error, but one of -again or -elsewhere, where it says that nothing was
// measured again.
func readAll(name string, specs []string) ([]reqreport.TestResult, error) {
	var tests []reqreport.TestResult
	for _, spec := range specs {
		level, path, ok := strings.Cut(spec, "=")
		if !ok || level == "" || path == "" {
			return nil, fmt.Errorf("%s %q is not LEVEL=FILE", name, spec)
		}
		if i, err := os.Stat(path); err == nil && i.Size() == 0 && name != "-results" {
			continue
		}
		ts, err := readResults(level, path)
		if err != nil {
			return nil, err
		}
		tests = append(tests, ts...)
	}
	return tests, nil
}

// openNamed opens a file the caller names on the command line.
func openNamed(path string) (*os.File, error) {
	return os.Open(path) // #nosec G304 -- a path the caller names on the command line
}

func writeTo(path string, r *reqreport.Report, m reqreport.Meta, write func(io.Writer, *reqreport.Report, reqreport.Meta) error) error {
	if path == "" {
		return nil
	}
	f, err := os.Create(path) // #nosec G304 -- a path the caller names on the command line
	if err != nil {
		return err
	}
	return errors.Join(write(f, r, m), f.Close())
}
