package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// The rule of a share from end to end, as the jobs load and judged of
// load-nightly.yml run it: the scenario on one machine with -elsewhere, what it names on
// a second without. The server is planted by the share it keeps, the machine by
// what it takes of that. A server that drops fails on both machines, and a
// machine alone fails nothing; what is no share is judged on the first.
func TestAShareIsMissedOnTwoMachinesOrKept(t *testing.T) {
	req.Covers(t, "TST-007", "NFR-CAP-003")
	var kept float64
	var broken bool
	saved := catalogue
	t.Cleanup(func() { catalogue = saved })
	catalogue = []scenario{{name: "planted", run: func(ctx context.Context, _ *runner, o *outcome) {
		o.results = append(o.results, result{status: http.StatusOK})
		o.addShare("a share of the peak", kept >= flat, "%.2f of the peak", kept)
		o.add("an answer", !broken, "one")
		_ = sleep(ctx, 300*time.Millisecond) // the storage sampler reads through a forked docker
	}}}
	const sound, slow = 1.0, 0.85
	for name, tc := range map[string]struct {
		server, first, second float64
		broken                bool
		codes                 [2]int // of the first and of the second machine; -1: not run
	}{
		"a server that keeps its share":      {0.9, sound, sound, false, [2]int{0, -1}},
		"a server that drops":                {0.7, sound, sound, false, [2]int{0, 1}},
		"a server that drops a little":       {0.79, sound, sound, false, [2]int{0, 1}},
		"a slow machine":                     {0.9, slow, sound, false, [2]int{0, 0}},
		"two slow machines":                  {0.9, slow, slow, false, [2]int{0, 1}},
		"a wrong answer":                     {0.9, sound, sound, true, [2]int{1, -1}},
		"a wrong answer beside a lost share": {0.7, sound, sound, true, [2]int{1, -1}},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCLI(t, healthyAPI)
			elsewhere := filepath.Join(c.dir, "elsewhere.txt")
			kept, broken = tc.server*tc.first, tc.broken
			code, out, errs := c.run(c.args("-scenarios", "planted", "-elsewhere", elsewhere)...)
			if code != tc.codes[0] {
				t.Errorf("the first machine exits %d, want %d\n%s%s", code, tc.codes[0], out, errs)
			}
			b, err := os.ReadFile(elsewhere)
			if err != nil {
				t.Fatal(err)
			}
			left := string(b)
			if (left == "planted") != (tc.codes[1] >= 0) || strings.Contains(out, "left to a second machine: planted") != (left != "") {
				t.Errorf("left to the second machine: %q\n%s", left, out)
			}
			report, err := os.ReadFile(c.report)
			if err != nil || strings.Contains(string(report), "judged on a second machine: planted") != (left != "") {
				t.Errorf("%v\n%s", err, report)
			}
			if left == "" {
				return
			}
			kept = tc.server * tc.second
			if code, out, errs := c.run(c.args("-scenarios", left, "-shard")...); code != tc.codes[1] {
				t.Errorf("the second machine exits %d, want %d\n%s%s", code, tc.codes[1], out, errs)
			}
		})
	}
	c := newCLI(t, healthyAPI)
	if code, _, _ := c.run(c.args("-scenarios", "planted", "-elsewhere", filepath.Join(c.dir, "none", "x"))...); code != 2 {
		t.Errorf("a file that cannot be written: exit %d", code)
	}
}
