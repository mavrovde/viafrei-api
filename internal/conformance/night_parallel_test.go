package conformance_test

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// nightJobsAtOnce is the most runners the four night workflows hold together:
// the account has 20 for all its repositories, whose nights follow one another
// (docs/nights.md).
const nightJobsAtOnce = 20

type parallelJob struct {
	Needs    any    `yaml:"needs"`
	Uses     string `yaml:"uses"`
	Strategy *struct {
		MaxParallel int            `yaml:"max-parallel"`
		Matrix      map[string]any `yaml:"matrix"`
	} `yaml:"strategy"`
}

// jobsAtOnce is the most jobs of the workflow that run side by side: a matrix
// as many as its max-parallel, a called workflow its own, and of all sets of
// jobs none of which waits for another the largest.
func jobsAtOnce(files map[string][]byte, name string) (int, error) {
	var w struct {
		Jobs map[string]parallelJob `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(files[name], &w); err != nil {
		return 0, fmt.Errorf("%s: %w", name, err)
	}
	if len(w.Jobs) == 0 || len(w.Jobs) > 16 {
		return 0, fmt.Errorf("%s has %d jobs", name, len(w.Jobs))
	}
	own := map[string]int{}
	for id, j := range w.Jobs {
		n := 1
		switch {
		case j.Uses != "":
			var err error
			if n, err = jobsAtOnce(files, strings.TrimPrefix(j.Uses, "./.github/workflows/")); err != nil {
				return 0, err
			}
		case j.Strategy != nil && j.Strategy.Matrix != nil:
			if n = j.Strategy.MaxParallel; n == 0 {
				return 0, fmt.Errorf("%s: the matrix of %s names no max-parallel", name, id)
			}
		}
		own[id] = n
	}
	var waits func(a, b string) bool // a waits for b
	waits = func(a, b string) bool {
		return slices.ContainsFunc(needs(w.Jobs[a].Needs), func(n string) bool { return n == b || waits(n, b) })
	}
	ids := slices.Sorted(maps.Keys(own))
	most := 0
	for set := range 1 << len(ids) {
		var in []string
		n := 0
		for i, id := range ids {
			if set&(1<<i) != 0 {
				in, n = append(in, id), n+own[id]
			}
		}
		if n > most && !slices.ContainsFunc(in, func(a string) bool {
			return slices.ContainsFunc(in, func(b string) bool { return waits(a, b) })
		}) {
			most = n
		}
	}
	return most, nil
}

// nightAtOnce is the sum over the night workflows, which start at one time.
func nightAtOnce(files map[string][]byte) (int, error) {
	total := 0
	for name := range nights {
		n, err := jobsAtOnce(files, name)
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

func TestTheNightHoldsTwentyJobsAtMost(t *testing.T) {
	req.Covers(t, "TST-002")
	files := readWorkflows(t)
	if n, err := nightAtOnce(files); err != nil || n != nightJobsAtOnce {
		t.Fatalf("the nights run %d jobs at once, not %d: %v", n, nightJobsAtOnce, err)
	}
	for planted, p := range map[string][3]string{
		"more mutation shards": {"mutation.yml", "max-parallel: 8", "max-parallel: 9"},
		"a matrix without one": {"checks-nightly.yml", "      max-parallel: 3\n", ""},
		"another job":          {"fuzz-nightly.yml", "\njobs:\n", "\njobs:\n  extra:\n    runs-on: ubuntu-24.04\n"},
	} {
		bad := maps.Clone(files)
		bad[p[0]] = []byte(strings.Replace(string(files[p[0]]), p[1], p[2], 1))
		if string(bad[p[0]]) == string(files[p[0]]) {
			t.Fatalf("%s: the plant changed nothing", planted)
		}
		if n, err := nightAtOnce(bad); err == nil && n == nightJobsAtOnce {
			t.Errorf("%s: planted and not reported", planted)
		}
	}
}
