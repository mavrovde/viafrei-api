package conformance_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// releaseJobsAtOnce is the most runners the checks of one release hold.
const releaseJobsAtOnce = 14

type parallelJob struct {
	Needs    any    `yaml:"needs"`
	Uses     string `yaml:"uses"`
	Strategy *struct {
		MaxParallel int            `yaml:"max-parallel"`
		Matrix      map[string]any `yaml:"matrix"`
	} `yaml:"strategy"`
}

// jobsAtOnce is the most jobs of the workflow that run side by side: a matrix
// as many as its max-parallel, a called workflow its own, and a job that waits
// for others only what it needs beyond the runners they gave back.
func jobsAtOnce(files map[string][]byte, name string) (int, error) {
	var w struct {
		Jobs map[string]parallelJob `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(files[name], &w); err != nil {
		return 0, fmt.Errorf("%s: %w", name, err)
	}
	if len(w.Jobs) == 0 {
		return 0, fmt.Errorf("%s has no job", name)
	}
	own := map[string]int{}
	for id, j := range w.Jobs {
		n := 1
		switch {
		case j.Uses != "":
			called := strings.TrimPrefix(j.Uses, "./.github/workflows/")
			var err error
			if n, err = jobsAtOnce(files, called); err != nil {
				return 0, err
			}
		case j.Strategy != nil && j.Strategy.Matrix != nil:
			if n = j.Strategy.MaxParallel; n == 0 {
				return 0, fmt.Errorf("%s: the matrix of %s has no max-parallel", name, id)
			}
		}
		own[id] = n
	}
	total := 0
	for id, j := range w.Jobs {
		n := own[id]
		for _, before := range needs(j.Needs) {
			n -= own[before]
		}
		total += max(0, n)
	}
	return total, nil
}

func TestTheReleaseChecksRunFourteenJobsAtOnce(t *testing.T) {
	req.Covers(t, "TST-002")
	files := readWorkflows(t)
	if n, err := jobsAtOnce(files, "release-checks.yml"); err != nil || n != releaseJobsAtOnce {
		t.Fatalf("the release checks run %d jobs at once, not %d: %v", n, releaseJobsAtOnce, err)
	}
	for planted, p := range map[string][3]string{
		"more mutation shards":    {"mutation.yml", "max-parallel: 10", "max-parallel: 11"},
		"a matrix without one":    {"release-checks.yml", "      max-parallel: 2\n", ""},
		"DAST beside the fuzzing": {"release-checks.yml", "    needs: fuzz #", "    #"},
		"another job":             {"release-checks.yml", "\njobs:\n", "\njobs:\n  extra:\n    runs-on: ubuntu-24.04\n"},
	} {
		bad := map[string][]byte{}
		for k, v := range files {
			bad[k] = slices.Clone(v)
		}
		bad[p[0]] = []byte(strings.Replace(string(bad[p[0]]), p[1], p[2], 1))
		if string(bad[p[0]]) == string(files[p[0]]) {
			t.Fatalf("%s: the plant changed nothing", planted)
		}
		if n, err := jobsAtOnce(bad, "release-checks.yml"); err == nil && n == releaseJobsAtOnce {
			t.Errorf("%s: planted and not reported", planted)
		}
	}
}
