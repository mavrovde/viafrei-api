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

// proposalGuard is the guard of ci.yml's last job, which takes one of two proofs:
// each job passed and release was skipped, or, on a release proposal the job
// change proved (RELEASE), release passed and each other was skipped.
const proposalGuard = `failed=0
for n in $NEEDED; do
  want=success
  case "$RELEASE ${n%%=*}" in
    "true change" | "true release") ;;
    "true "* | *" release") want=skipped ;;
  esac
  if [ "${n#*=}" != "$want" ]; then
    echo "::error::this check cannot pass: the job ${n%%=*} it needs ended as ${n#*=}, not $want"
    failed=1
  fi
done
exit "$failed"
`

// proven is the RELEASE a proposalGuard reads, and the name of the one check
// that may carry it.
const (
	proven        = "${{ needs.change.outputs.release }}"
	proposalCheck = "CI passed"
)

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
		guard := neededGuard
		if name == proposalCheck {
			guard = proposalGuard
		}
		if len(j.Steps) == 0 || j.Steps[0].Run != guard || (name == proposalCheck && j.Steps[0].Env["RELEASE"] != proven) || j.Steps[0].Env["NEEDED"] != strings.Join(results, " ") ||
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
		"CI passed: does not first fail on each job it needs":                    {"ci.yml", " image=${{ needs.image.result }}", ""},
		"CI passed: does not first fail on each job it needs that did not":       {"ci.yml", "          RELEASE: ${{ needs.change.outputs.release }}\n", "          RELEASE: \"true\"\n"},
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

// CI's last job takes one of two proofs and nothing between them: whatever the
// proposal's job did, a job that was skipped without the proof fails it.
func TestTheLastJobTakesOneOfTwoProofs(t *testing.T) {
	req.Covers(t, "TST-017", "REL-015")
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		release, needed string
		errors          int
	}{
		"the whole CI":                            {"false", "change=success release=skipped lint=success sonar=success", 0},
		"the whole CI of a push":                  {"", "change=success release=skipped lint=success sonar=success", 0},
		"one job failed":                          {"", "change=success release=skipped lint=failure sonar=success", 1},
		"one job skipped without the proof":       {"false", "change=success release=skipped lint=skipped sonar=success", 1},
		"the question failed, everything skipped": {"", "change=failure release=skipped lint=skipped sonar=skipped", 3},
		"a proposal":                              {"true", "change=success release=success lint=skipped sonar=skipped", 0},
		"a proposal whose job failed":             {"true", "change=success release=failure lint=skipped sonar=skipped", 1},
		"a proposal whose job was skipped":        {"true", "change=success release=skipped lint=skipped sonar=skipped", 1},
		"a proposal whose question was cancelled": {"true", "change=cancelled release=success lint=skipped sonar=skipped", 1},
		"a proposal beside a job that failed":     {"true", "change=success release=success lint=failure sonar=skipped", 1},
	} {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		cmd := exec.CommandContext(ctx, bash, "--noprofile", "--norc", "-e", "-c", proposalGuard) // #nosec G204 -- this file's own script
		cmd.Env = []string{"RELEASE=" + c.release, "NEEDED=" + c.needed}
		out, err := cmd.CombinedOutput()
		cancel()
		if (err == nil) != (c.errors == 0) || strings.Count(string(out), "::error::") != c.errors {
			t.Errorf("%s: %v, %s", name, err, out)
		}
	}
	// Every job but the question and the proposal's own is left out by the proof
	// and by nothing else, and the proof is the script's.
	src := string(readWorkflows(t)["ci.yml"])
	var w checkWorkflow
	if err := yaml.Unmarshal([]byte(src), &w); err != nil {
		t.Fatal(err)
	}
	for id, j := range w.Jobs {
		want := []string{"needs.change.outputs.release != 'true'", "always() && needs.change.outputs.release != 'true'"}
		switch id {
		case "change":
			want = []string{""}
		case "release":
			want = []string{"needs.change.outputs.release == 'true'"}
		case "passed":
			want = []string{"always()"}
		}
		if !slices.Contains(want, j.If) || (id != "change" && !slices.Contains(needs(j.Needs), "change")) {
			t.Errorf("ci.yml: the job %s runs if %q, needs %v", id, j.If, needs(j.Needs))
		}
	}
	if strings.Count(src, "scripts/release-proposal.sh prove HEAD^1 HEAD | tee -a \"$GITHUB_OUTPUT\"") != 1 || strings.Contains(src, "release=true") {
		t.Error("ci.yml calls a pull request a release proposal without scripts/release-proposal.sh")
	}
}
