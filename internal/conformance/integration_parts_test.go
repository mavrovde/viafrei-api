package conformance_test

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// partJobFindings: ci.yml runs each part of the plan and no other, the
// integration job waits for them and holds their results against the plan
// (that it fails when one did not pass: TestNoRequiredCheckCanBeSkipped), and
// the two runs outside the parts each have a part to follow whose results
// that job fetches.
func partJobFindings(ci []byte, plan string) []string {
	var w struct {
		Jobs map[string]struct {
			Needs    any `yaml:"needs"`
			Strategy struct {
				Matrix map[string][]int `yaml:"matrix"`
			} `yaml:"strategy"`
			Steps []struct {
				If  string `yaml:"if"`
				Run string `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(ci, &w); err != nil {
		return []string{"ci.yml does not parse: " + err.Error()}
	}
	var out []string
	var parts []int
	for _, m := range regexp.MustCompile(`(?m)^([0-9]+)\t`).FindAllStringSubmatch(plan, -1) {
		k := 0
		_, _ = fmt.Sscan(m[1], &k)
		parts = append(parts, k)
	}
	slices.Sort(parts)
	parts = slices.Compact(parts)
	shard, judge := w.Jobs["integration-shard"], w.Jobs["integration"]
	if got := shard.Strategy.Matrix["part"]; !slices.Equal(got, parts) {
		out = append(out, fmt.Sprintf("ci.yml runs parts %v, the plan has %v", got, parts))
	}
	if !strings.Contains(string(ci), fmt.Sprintf("part ${{ matrix.part }} of %d)", len(parts))) {
		out = append(out, "the parts' job name counts them wrong")
	}
	if !slices.Contains(needs(judge.Needs), "integration-shard") {
		out = append(out, "job integration does not wait for the parts")
	}
	var judged strings.Builder
	for _, s := range judge.Steps {
		judged.WriteString(s.Run)
	}
	for _, want := range []string{
		"go run ./internal/testkit/shardplan -plan test/integration-shards.tsv -o test-integration.json integration-parts/test-integration-part-*/test-integration.json",
		"-o coverage-integration.out integration-parts/test-integration-part-*/coverage-integration.out",
	} {
		if !strings.Contains(judged.String(), want) {
			out = append(out, "job integration does not run "+want)
		}
	}
	for _, result := range []string{"test-perf.json", "test-examples-tz.json"} {
		followed := false
		for _, s := range shard.Steps {
			for _, k := range parts {
				followed = followed || strings.Contains(s.Run, "tee "+result+" ") && s.If == fmt.Sprintf("matrix.part == %d", k) &&
					strings.Contains(judged.String(), fmt.Sprintf("mv integration-parts/test-integration-part-%d/%s ", k, result))
			}
		}
		if !followed {
			out = append(out, result+" is written after no part, or fetched from another")
		}
	}
	return out
}

func TestThePartsAreRunAndJudgedTogether(t *testing.T) {
	req.Covers(t, "TST-011", "TST-012")
	ci, plan := string(readWorkflows(t)["ci.yml"]), readText(t, "test", "integration-shards.tsv")
	if f := partJobFindings([]byte(ci), plan); len(f) > 0 {
		t.Fatal(strings.Join(f, "; "))
	}
	for want, plant := range map[string][2]string{
		"ci.yml runs parts [1 2 3], the plan has [1 2 3 4]": {"part: [1, 2, 3, 4]", "part: [1, 2, 3]"},
		"counts them wrong":           {"part ${{ matrix.part }} of 4)", "part ${{ matrix.part }} of 3)"},
		"does not wait for the parts": {"needs: [integration-shard]", "needs: [test]"},
		"job integration does not run go run ./internal/testkit/shardplan":        {"-o test-integration.json", "-o other.json"},
		"job integration does not run -o coverage-integration.out":                {"-o coverage-integration.out", "-o other.out"},
		"test-perf.json is written after no part, or fetched from another":        {"if: matrix.part == 3", "if: matrix.part == 5"},
		"test-examples-tz.json is written after no part, or fetched from another": {"mv integration-parts/test-integration-part-4/", "mv integration-parts/test-integration-part-1/"},
		"ci.yml does not parse": {"jobs:\n", "jobs: ["},
	} {
		bad := strings.Replace(ci, plant[0], plant[1], 1)
		if bad == ci {
			t.Fatalf("plant for %q changed nothing", want)
		}
		if got := strings.Join(partJobFindings([]byte(bad), plan), "; "); !strings.Contains(got, want) {
			t.Errorf("planted %q, the rule said %q", want, got)
		}
	}
}
