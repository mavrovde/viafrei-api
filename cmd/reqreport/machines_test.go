package main

import (
	"bytes"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// machine is a planted runner: how many times longer than a sound one it takes
// for each measurement in turn, the last for all that follow.
type machine []float64

func (m *machine) factor() float64 {
	f := (*m)[0]
	if len(*m) > 1 {
		*m = (*m)[1:]
	}
	return f
}

// The rule of the time bound from end to end, as the jobs of ci.yml run it: the
// tests on one machine, those past the bound twice more on it, those still past
// it three times on a second, and the verdict. The code is planted by what it
// takes on a sound machine and by what a process does once, in the first test it
// runs, the machines by how slow they are. Slow code is a
// finding wherever it runs, and a slow machine alone is none.
func TestSlowCodeIsAFindingAndASlowMachineIsNone(t *testing.T) {
	req.Covers(t, "TST-012")
	before := goTest
	t.Cleanup(func() { goTest = before })
	many := map[string]float64{}
	for i := range 40 {
		many[fmt.Sprintf("TestRoom%02d", i)] = 1.2
	}
	sound, slow := machine{1}, machine{1.8}
	for name, c := range map[string]struct {
		code          map[string]float64 // seconds on a sound machine
		first, second machine
		finding       string // empty: the report passes
		note          bool   // the report names a test the first machine alone found slow
		again, there  int    // processes of go test on the first and on the second machine
		once          float64
	}{
		"quick code":                           {map[string]float64{"TestA": 1.2}, sound, sound, "", false, 0, 0, 0},
		"slow code":                            {map[string]float64{"TestA": 2.1}, sound, sound, "TestA took 2.1s, over the 2s bound (TST-012), the median of 3; on a second machine 2.1s, the median of 3", false, 2, 3, 0},
		"slow code among quick code":           {map[string]float64{"TestA": 1.2, "TestB": 2.1}, slow, sound, "TestB took 3.78s", true, 2, 3, 0},
		"slow code and a slow machine":         {map[string]float64{"TestA": 2.1}, slow, sound, "TestA took 3.78s", false, 2, 3, 0},
		"a slow moment":                        {map[string]float64{"TestA": 1.2}, machine{1.8, 1}, slow, "", false, 2, 0, 0},
		"a slow machine":                       {map[string]float64{"TestA": 1.2}, slow, sound, "", true, 2, 3, 0},
		"a slow machine, all tests past it":    {many, slow, sound, "", true, 2, 3, 0},
		"a slow machine, then a slow moment":   {map[string]float64{"TestA": 1.2}, slow, machine{1.8, 1}, "", true, 2, 3, 0},
		"a slow second machine, quick code":    {map[string]float64{"TestA": 1.2}, sound, slow, "", false, 0, 0, 0},
		"two slow machines are not told apart": {map[string]float64{"TestA": 1.2}, slow, slow, "TestA took 2.16s, over the 2s bound (TST-012), the median of 3; on a second machine 2.16s", false, 2, 3, 0},
		"slow code, each machine quick once":   {map[string]float64{"TestA": 2.1}, machine{1, 0.5, 1}, machine{0.5, 1}, "TestA took 2.1s", false, 2, 3, 0},
		"slow once in each process":            {map[string]float64{"TestA": 0.1}, sound, sound, "TestA took 3.1s, over the 2s bound (TST-012), the median of 3; on a second machine 3.1s, the median of 3", false, 2, 3, 3},
		"quick code, a little once":            {map[string]float64{"TestA": 0.1}, slow, sound, "", true, 2, 3, 1.5},
		"slow once, shared by three tests":     {map[string]float64{"TestA": 1.2, "TestB": 1.2, "TestC": 1.2}, slow, sound, "TestA took", true, 2, 3, 1.5},
	} {
		dir := t.TempDir()
		path := func(name string) string { return filepath.Join(dir, name) }
		// process is one run of go test: each test asked for, count times. What a
		// process does once is in the first test's first time; which test is the
		// first moves on from process to process unless the order is held.
		processes := 0
		process := func(m *machine, names string, count int, held bool, out io.Writer) {
			var tests []string
			for _, test := range slices.Sorted(maps.Keys(c.code)) {
				if regexp.MustCompile(names).MatchString(test) {
					tests = append(tests, test)
				}
			}
			if !held {
				first := processes % len(tests)
				tests = slices.Concat(tests[first:], tests[:first])
			}
			processes++
			once := c.once
			for range count {
				f := m.factor()
				for _, test := range tests {
					fmt.Fprintf(out, `{"Action":"output","Package":"m/p","Test":%q,"Output":"    a_test.go:9: REQ-ID: AAA-001\n"}`+"\n", test)
					fmt.Fprintf(out, `{"Action":"pass","Package":"m/p","Test":%q,"Elapsed":%.2f}`+"\n", test, (c.code[test]+once)*f)
					once = 0
				}
			}
		}
		write := func(name, body string) {
			if err := os.WriteFile(path(name), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		runs := 0
		on := func(m *machine) {
			goTest = func(args []string, out, _ io.Writer) error {
				runs++
				var times int
				if _, err := fmt.Sscanf(args[2], "-count=%d", &times); err != nil {
					t.Fatal(args, err)
				}
				process(m, args[slices.Index(args, "-run")+1], times, slices.Contains(args, "-shuffle=off"), out)
				return nil
			}
		}
		do := func(want int, args ...string) string {
			var out bytes.Buffer
			if code := run(args, &out, &out); code != want {
				t.Errorf("%s: %s exits %d, want %d: %s", name, args[0], code, want, out.String())
			}
			return out.String()
		}
		first, second := slices.Clone(c.first), slices.Clone(c.second)
		var results bytes.Buffer
		process(&first, "", 1, false, &results)
		write("unit.json", results.String())
		write("cat.tsv", "AAA-001\tMUST\tUnit\tComponent\tP\n")
		write("scope.txt", "AAA-001\n")
		on(&first)
		do(0, "again", "-results", path("unit.json"), "-o", path("again.json"), "--", "-race")
		here := runs
		on(&second)
		do(0, "again", "-results", path("unit.json"), "-first", path("again.json"), "-o", path("elsewhere.json"), "--", "-race")
		if here != c.again || runs-here != c.there {
			t.Errorf("%s: %d runs on the first machine and %d on the second, want %d and %d", name, here, runs-here, c.again, c.there)
		}
		want := 0
		if c.finding != "" {
			want = 1
		}
		out := do(want, "check", "-catalogue", path("cat.tsv"), "-scope", path("scope.txt"), "-results", "unit="+path("unit.json"),
			"-again", "unit="+path("again.json"), "-elsewhere", "unit="+path("elsewhere.json"))
		if !strings.Contains(out, c.finding) || strings.Count(out, "FAIL:") != want || strings.Contains(out, "on the first machine alone") != c.note {
			t.Errorf("%s: %s", name, out)
		}
	}
}
