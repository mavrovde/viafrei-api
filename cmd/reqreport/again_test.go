package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// again runs what ran past its bound with the caller's flags, writes what it
// measured, and check judges the median; nothing past the bound leaves an
// empty file, which check takes.
func TestAgainMeasuresWhatRanPastItsBound(t *testing.T) {
	req.Covers(t, "TST-012")
	before := goTest
	t.Cleanup(func() { goTest = before })
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	pass := func(took string) string {
		return `{"Action":"pass","Package":"m/p","Test":"TestA","Elapsed":` + took + "}\n"
	}
	cat, scope := write("cat.tsv", "AAA-001\tMUST\tUnit\tComponent\tP\n"), write("scope.txt", "AAA-001\n")
	claim := `{"Action":"output","Package":"m/p","Test":"TestA","Output":"    a_test.go:9: REQ-ID: AAA-001\n"}` + "\n"
	slow, fast := write("slow.json", claim+pass("2.4")), write("fast.json", claim+pass("0.2"))
	to := filepath.Join(dir, "again.json")
	var asked []string
	measures := func(body string, fails error) {
		goTest = func(args []string, out, _ io.Writer) error {
			asked = args
			_, err := io.WriteString(out, body)
			return errors.Join(err, fails)
		}
	}
	do := func(args ...string) (int, string) {
		var out, errs bytes.Buffer
		return run(args, &out, &errs), out.String() + errs.String()
	}
	judge := func(results string) (int, string) {
		return do("check", "-catalogue", cat, "-scope", scope, "-results", "unit="+results, "-again", "unit="+to)
	}
	for name, c := range map[string]struct {
		body string
		want int
		out  string
	}{
		"a slow moment": {pass("0.2") + pass("0.3"), 0, ": ok"},
		"a slow test":   {pass("2.3") + pass("2.2"), 1, "took 2.3s, over the 2s bound"},
	} {
		// go test exits 1 when a test fails; the report reads that from its output.
		measures(c.body, &exec.ExitError{})
		if code, out := do("again", "-results", slow, "-o", to, "--", "-race", "-p", "1"); code != 0 || !strings.Contains(out, "1 of 1 tests measured again") {
			t.Fatalf("%s: %d %s", name, code, out)
		}
		if got := strings.Join(asked, " "); got != "test -json -count=1 -race -p 1 -shuffle=off -run ^TestA$ m/p" {
			t.Errorf("%s: go %s", name, got)
		}
		if code, out := judge(slow); code != c.want || !strings.Contains(out, c.out) {
			t.Errorf("%s: %d %s", name, code, out)
		}
	}
	if code, out := do("again", "-results", fast, "-o", to); code != 0 || !strings.Contains(out, "0 of 1 tests measured again") {
		t.Fatalf("nothing past the bound: %d %s", code, out)
	}
	if code, out := judge(fast); code != 0 {
		t.Errorf("an empty file of again: %d %s", code, out)
	}
	goTest = func(_ []string, out, _ io.Writer) error { _ = out.(io.Closer).Close(); return nil }
	if code, out := do("again", "-results", slow, "-o", to); code != 2 {
		t.Errorf("an output that was not kept: %d %s", code, out)
	}
	write("again.json", "")
	// More than can be measured again in the job: said, and judged as it is.
	if code, out := do("again", "-results", write("slowest.json", pass("121")), "-o", to); code != 0 || !strings.Contains(out, "1 tests are past their bounds, too many") {
		t.Errorf("too many: %d %s", code, out)
	}
	measures("", errors.New("no go here"))
	for name, args := range map[string][]string{
		"an unknown flag":  {"again", "-x"},
		"no results":       {"again", "-o", to},
		"no output":        {"again", "-results", slow},
		"results gone":     {"again", "-results", filepath.Join(dir, "none.json"), "-o", to},
		"output refused":   {"again", "-results", slow, "-o", filepath.Join(dir, "none", "x")},
		"go gone":          {"again", "-results", slow, "-o", to},
		"again unread":     {"check", "-catalogue", cat, "-scope", scope, "-results", "unit=" + fast, "-again", "unit=" + filepath.Join(dir, "none.json")},
		"first unread":     {"again", "-results", slow, "-first", filepath.Join(dir, "none.json"), "-o", to},
		"elsewhere unread": {"check", "-catalogue", cat, "-scope", scope, "-results", "unit=" + fast, "-elsewhere", "unit=" + filepath.Join(dir, "none.json")},
		"again unnamed":    {"check", "-catalogue", cat, "-scope", scope, "-results", "unit=" + fast, "-again", "unit"},
	} {
		if code, out := do(args...); code != 2 {
			t.Errorf("%s: %d %s", name, code, out)
		}
	}
}

// The runs are go's own.
func TestGoTestRunsGo(t *testing.T) {
	req.Covers(t, "TST-012")
	var out bytes.Buffer
	if err := goTest([]string{"env", "GOHOSTOS"}, &out, io.Discard); err != nil || strings.TrimSpace(out.String()) != runtime.GOOS {
		t.Errorf("%q %v", out.String(), err)
	}
}

// Without a go command nothing is run and nothing is measured again.
func TestNoGoCommandIsAnError(t *testing.T) {
	req.Covers(t, "TST-012")
	t.Setenv("PATH", "")
	if err := goTest([]string{"env"}, io.Discard, io.Discard); err == nil {
		t.Error("a go that is not there was run")
	}
}
