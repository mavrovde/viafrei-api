package conformance_test

import (
	"context"
	"os/exec"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

type checkStep struct {
	If              string            `yaml:"if"`
	Run             string            `yaml:"run"`
	Env             map[string]string `yaml:"env"`
	ContinueOnError any               `yaml:"continue-on-error"`
}

type checkJob struct {
	Name            string      `yaml:"name"`
	Needs           any         `yaml:"needs"`
	If              string      `yaml:"if"`
	ContinueOnError any         `yaml:"continue-on-error"`
	Steps           []checkStep `yaml:"steps"`
}

type checkWorkflow struct {
	On   any                 `yaml:"on"`
	Jobs map[string]checkJob `yaml:"jobs"`
}

// onlyPullRequests is the one condition besides always() a required check may
// carry: branch protection judges pull requests, where it is always true.
const onlyPullRequests = "github.event_name == 'pull_request'"

// neededGuard is the first step of a required check that needs other jobs: it
// names each that did not pass and fails. NEEDED is "job=result" a job.
const neededGuard = `failed=0
for n in $NEEDED; do
  if [ "${n#*=}" != success ]; then
    echo "::error::this check cannot pass: the job ${n%%=*} it needs ended as ${n#*=}"
    failed=1
  fi
done
exit "$failed"
`

// requiredChecks are the names test/required-checks.tsv lists as jobs of a
// workflow.
func requiredChecks(src string) []string {
	var out []string
	for _, line := range strings.Split(src, "\n") {
		if name, by, _ := strings.Cut(line, "\t"); by == "workflow" && !strings.HasPrefix(line, "#") {
			out = append(out, name)
		}
	}
	return out
}

// protectedBases are the branches whose pull requests need the required checks.
// The filter names them: without it a pull request to another branch is tested
// against that one, and keeps the green check when its base becomes main.
var protectedBases = map[string]any{"branches": []any{"main", "hotfix/**"}}

// runsOnPullRequests reports whether on starts the workflow for every pull
// request to a protected base and for no other: a paths filter, or another
// branches filter, would leave some without the check.
func runsOnPullRequests(on any) bool {
	m, ok := on.(map[string]any)
	if !ok {
		return false
	}
	v, ok := m["pull_request"]
	return ok && reflect.DeepEqual(v, protectedBases)
}

// skippableFindings lists each required check a pull request could see
// skipped, which GitHub counts as passed: no job of that name, a condition
// that can be false, or a needed job whose failure or cancellation skips it.
// One that needs other jobs always runs and first fails on any that did not
// pass.
func skippableFindings(files map[string][]byte, required []string) []string {
	var out []string
	jobs := map[string][]checkJob{}
	for file, src := range files {
		var w checkWorkflow
		if err := yaml.Unmarshal(src, &w); err != nil {
			return []string{file + " does not parse: " + err.Error()}
		}
		if !runsOnPullRequests(w.On) {
			continue
		}
		for _, j := range w.Jobs {
			jobs[j.Name] = append(jobs[j.Name], j)
		}
	}
	for _, name := range required {
		if len(jobs[name]) != 1 {
			out = append(out, name+": not the name of one job every pull request runs")
			continue
		}
		j := jobs[name][0]
		if set(j.ContinueOnError) {
			out = append(out, name+": sets continue-on-error")
		}
		need := needs(j.Needs)
		if len(need) == 0 {
			if j.If != "" && j.If != "always()" && j.If != onlyPullRequests {
				out = append(out, name+": is skipped unless "+j.If)
			}
			continue
		}
		if j.If != "always()" {
			out = append(out, name+": is skipped when a job it needs does not pass")
		}
		results := make([]string, len(need))
		for i, n := range need {
			results[i] = n + "=${{ needs." + n + ".result }}"
		}
		if len(j.Steps) == 0 || j.Steps[0].Run != neededGuard || j.Steps[0].Env["NEEDED"] != strings.Join(results, " ") ||
			j.Steps[0].If != "" || set(j.Steps[0].ContinueOnError) {
			out = append(out, name+": does not first fail on each job it needs that did not pass")
		}
	}
	slices.Sort(out)
	return out
}

func TestNoRequiredCheckCanBeSkipped(t *testing.T) {
	req.Covers(t, "TST-017")
	required := requiredChecks(readText(t, "test", "required-checks.tsv"))
	if len(required) < 5 {
		t.Fatalf("%d required checks read", len(required))
	}
	files := readWorkflows(t)
	for _, f := range skippableFindings(files, required) {
		t.Error(f)
	}
	for want, plant := range map[string][3]string{
		"CI passed: is skipped when a job it needs does not pass":                {"ci.yml", "sonar]\n    # A check others rely on always runs and fails when a job it needs did not\n    # pass: GitHub counts a skipped required check as passed\n    # (TestNoRequiredCheckCanBeSkipped).\n    if: always()\n", "sonar]\n"},
		"CodeQL (Go): is skipped when a job it needs":                            {"security.yml", "    name: CodeQL (Go)\n", "    name: CodeQL (Go)\n    needs: gitleaks\n"},
		"CodeQL (Go): does not first fail on each job it needs":                  {"security.yml", "    name: CodeQL (Go)\n", "    name: CodeQL (Go)\n    needs: gitleaks\n    if: always()\n"},
		"CI passed: does not first fail on each job it needs":                    {"ci.yml", " compose=${{ needs.compose.result }}", ""},
		"CodeQL (Go): is skipped unless github.actor":                            {"security.yml", "    name: CodeQL (Go)\n", "    name: CodeQL (Go)\n    if: github.actor == 'x'\n"},
		"CodeQL (Go): sets continue-on-error":                                    {"security.yml", "    name: CodeQL (Go)\n", "    name: CodeQL (Go)\n    continue-on-error: true\n"},
		"CodeQL (Go): not the name of one job every pull request runs (renamed)": {"security.yml", "    name: CodeQL (Go)\n", "    name: CodeQL\n"},
		"CodeQL (Go): not the name of one job every pull request runs":           {"security.yml", "    branches: [main, \"hotfix/**\"]\n", "    branches: [main, \"hotfix/**\"]\n    paths: [internal/**]\n"},
		"CI passed: not the name of one job every pull request runs (any base)":  {"ci.yml", "    branches: [main, \"hotfix/**\"]\n", ""},
		"CI passed: not the name of one job every pull request runs (main only)": {"ci.yml", "[main, \"hotfix/**\"]", "[main]"},
		"Dependency licences: not the name of one job every pull request runs":   {"security.yml", "on:\n  pull_request:\n", "on: push\nwas:\n  pull_request:\n"},
		"ci.yml does not parse":                                                  {"ci.yml", "jobs:\n", "jobs: ["},
	} {
		src := string(files[plant[0]])
		bad := strings.Replace(src, plant[1], plant[2], 1)
		if bad == src {
			t.Fatalf("plant for %q changed nothing", want)
		}
		planted := map[string][]byte{}
		for k, v := range files {
			planted[k] = v
		}
		planted[plant[0]] = []byte(bad)
		if got := strings.Join(skippableFindings(planted, required), "; "); !strings.Contains(got, regexp.MustCompile(` \((renamed|any base|main only)\)$`).ReplaceAllString(want, "")) {
			t.Errorf("planted %q, the rule said %q", want, got)
		}
	}
}

// The guard passes only when every needed job did, and names each that did
// not: failed, cancelled or itself skipped.
func TestTheNeededGuardFailsOnAJobThatDidNotPass(t *testing.T) {
	req.Covers(t, "TST-017")
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatal(err)
	}
	for needed, want := range map[string][]string{
		"test=success parity=success":                       nil,
		"test=success parity=skipped":                       {"parity it needs ended as skipped"},
		"test=failure integration=cancelled parity=success": {"test it needs ended as failure", "integration it needs ended as cancelled"},
		"test=": {"test it needs ended as "},
	} {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		cmd := exec.CommandContext(ctx, bash, "--noprofile", "--norc", "-e", "-c", neededGuard) // #nosec G204 -- this file's own script
		cmd.Env = []string{"NEEDED=" + needed}
		out, err := cmd.CombinedOutput()
		cancel()
		if (err == nil) != (want == nil) || strings.Count(string(out), "::error::") != len(want) {
			t.Errorf("%s: %v, %s", needed, err, out)
		}
		for _, w := range want {
			if !strings.Contains(string(out), w) {
				t.Errorf("%s: no %q in %s", needed, w, out)
			}
		}
	}
}
