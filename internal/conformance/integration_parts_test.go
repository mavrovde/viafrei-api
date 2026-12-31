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

// partJobFindings: ci.yml runs each part of the two plans and no other, the
// coverage job waits for them and holds their results against the plans (it
// and the last job fail when one did not pass: lastJobFindings), and the two
// runs outside the integration parts each follow a part of the plan.
func partJobFindings(ci []byte, unit, integration string) []string {
	var w struct {
		Jobs map[string]struct {
			Name     string `yaml:"name"`
			Needs    any    `yaml:"needs"`
			Strategy struct {
				Matrix map[string][]int `yaml:"matrix"`
			} `yaml:"strategy"`
			Steps []partStep `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(ci, &w); err != nil {
		return []string{"ci.yml does not parse: " + err.Error()}
	}
	var out []string
	judge := w.Jobs["coverage"]
	for job, plan := range map[string]string{"test-shard": unit, "integration-shard": integration} {
		parts := planParts(plan)
		if got := w.Jobs[job].Strategy.Matrix["part"]; !slices.Equal(got, parts) {
			out = append(out, fmt.Sprintf("job %s runs parts %v, the plan has %v", job, got, parts))
		}
		if !strings.Contains(w.Jobs[job].Name, fmt.Sprintf("part ${{ matrix.part }} of %d)", len(parts))) {
			out = append(out, "the name of job "+job+" counts its parts wrong")
		}
		if !slices.Contains(needs(judge.Needs), job) {
			out = append(out, "job coverage does not wait for "+job)
		}
	}
	last := len(planParts(integration))
	afterAPart := regexp.MustCompile(fmt.Sprintf(`^matrix\.part == [1-%d]$`, last))
	for _, result := range []string{"test-perf.json", "test-examples-tz.json"} {
		if !slices.ContainsFunc(w.Jobs["integration-shard"].Steps, func(s partStep) bool {
			return strings.Contains(s.Run, "tee "+result+" ") && afterAPart.MatchString(s.If)
		}) {
			out = append(out, result+" is written after no part")
		}
	}
	slices.Sort(out)
	return out
}

type partStep struct {
	If  string `yaml:"if"`
	Run string `yaml:"run"`
}

// planParts are the parts a plan names.
func planParts(plan string) []int {
	var parts []int
	for _, m := range regexp.MustCompile(`(?m)^([0-9]+)\t`).FindAllStringSubmatch(plan, -1) {
		k := 0
		_, _ = fmt.Sscan(m[1], &k)
		parts = append(parts, k)
	}
	slices.Sort(parts)
	return slices.Compact(parts)
}

func TestThePartsAreRunAndJudgedTogether(t *testing.T) {
	req.Covers(t, "TST-011", "TST-012")
	ci, unit, plan := string(readWorkflows(t)["ci.yml"]), readText(t, "test", "unit-shards.tsv"), readText(t, "test", "integration-shards.tsv")
	if f := partJobFindings([]byte(ci), unit, plan); len(f) > 0 {
		t.Fatal(strings.Join(f, "; "))
	}
	for want, plant := range map[string][2]string{
		"job integration-shard runs parts [1 2 3 4 5], the plan has [1 2 3 4 5 6]": {"part: [1, 2, 3, 4, 5, 6]", "part: [1, 2, 3, 4, 5]"},
		"job test-shard runs parts [1 2], the plan has [1 2 3]":                    {"part: [1, 2, 3]\n", "part: [1, 2]\n"},
		"job integration-shard counts its parts wrong":                             {"part ${{ matrix.part }} of 6)", "part ${{ matrix.part }} of 5)"},
		"job coverage does not wait for integration-shard":                         {"needs: [change, test-shard, integration-shard]", "needs: [change, test-shard]"},
		"test-perf.json is written after no part":                                  {"tee test-perf.json", "tee other.json"},
		"test-examples-tz.json is written after no part":                           {"if: matrix.part == 5", "if: matrix.part == 7"},
		"ci.yml does not parse":                                                    {"jobs:\n", "jobs: ["},
	} {
		bad := strings.Replace(ci, plant[0], plant[1], 1)
		if bad == ci {
			t.Fatalf("plant for %q changed nothing", want)
		}
		if got := strings.Join(partJobFindings([]byte(bad), unit, plan), "; "); !strings.Contains(got, want) {
			t.Errorf("planted %q, the rule said %q", want, got)
		}
	}
}
