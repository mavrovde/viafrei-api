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

type ciStep struct {
	Env             map[string]string `yaml:"env"`
	Name            string            `yaml:"name"`
	Run             string            `yaml:"run"`
	ContinueOnError any               `yaml:"continue-on-error"`
}

type ciJob struct {
	Needs           any      `yaml:"needs"`
	ContinueOnError any      `yaml:"continue-on-error"`
	Steps           []ciStep `yaml:"steps"`
}

type ciJobs struct {
	Jobs map[string]ciJob `yaml:"jobs"`
}

// orTrue matches a command whose failure is discarded: "|| true" or "|| :".
var orTrue = regexp.MustCompile(`\|\|\s*(true|:)(\s|;|$)`)

func needs(v any) []string {
	switch n := v.(type) {
	case string:
		return []string{n}
	case []any:
		out := make([]string, len(n))
		for i, s := range n {
			out[i] = fmt.Sprint(s)
		}
		return out
	}
	return nil
}

// coverageGateFindings: the 100 % rule (TST-001) is wired so it cannot be
// weakened unnoticed. The test jobs (unit, integration with perf) measure every package with -coverpkg, the coverage job merges them with the
// boot smoke at -min 100 through the named exclusion file, and SonarCloud
// waits for that merged profile. None of the jobs may swallow a failure:
// no continue-on-error on the job or a step, and no "|| true" in a step that
// runs.
func coverageGateFindings(src []byte) []string {
	var w ciJobs
	if err := yaml.Unmarshal(src, &w); err != nil {
		return []string{"ci.yml does not parse: " + err.Error()}
	}
	out := measureFindings(w)
	for _, job := range []string{"test-shard", "integration-shard", "coverage"} {
		out = append(out, swallowFindings(job, w.Jobs[job])...)
	}
	out = append(out, needsFindings(w)...)
	slices.Sort(out)
	return out
}

// runOf joins the run scripts of a job's steps.
func runOf(j ciJob) string {
	var b strings.Builder
	for _, s := range j.Steps {
		b.WriteString(s.Run + "\n")
	}
	return b.String()
}

// measureFindings: both test jobs measure every package, and the coverage
// job merges their profiles with the boot smoke at -min 100.
func measureFindings(w ciJobs) []string {
	var out []string
	for job, profile := range map[string]string{"test-shard": "coverage-unit.out", "integration-shard": "coverage-integration.out"} {
		if r := runOf(w.Jobs[job]); !strings.Contains(r, "-coverpkg=./... -coverprofile="+profile) {
			out = append(out, "job "+job+" does not measure every package into "+profile)
		}
	}
	// The other integration packages run one at a time (-p 1): TST-012
	// judges each test's own wall time, which four packages sharing the
	// runner's cores made a measure of the neighbours (0.64 s and 2.17 s
	// for one test on two runs, 2026-11-26).
	// Each package has 25 minutes, under the job's 30: the store package
	// alone takes about 8, close to go's default of 10 on a loaded runner.
	if r := runOf(w.Jobs["integration-shard"]); !strings.Contains(r, `go test -race -p 1 -count=1 -timeout 25m -tags integration -covermode=atomic -coverpkg=./... -coverprofile=coverage-integration.out -json "${pkgs[@]}"`) {
		out = append(out, "job integration-shard does not run its packages one at a time, each within 25m")
	}
	if r := runOf(w.Jobs["test-shard"]); !strings.Contains(r, `go test -race -p 1 -shuffle=on -count=1 -covermode=atomic -coverpkg=./... -coverprofile=coverage-unit.out -json "${pkgs[@]}"`) {
		out = append(out, "job test-shard does not run its packages one at a time")
	}
	// internal/perf times the queries: it runs alone (-p 1), after the
	// other integration packages, into a profile of its own.
	if r := runOf(w.Jobs["integration-shard"]); !strings.Contains(r, "-p 1 -count=1 -tags integration -covermode=atomic -coverpkg=./... -coverprofile=coverage-perf.out -json ./internal/perf") {
		out = append(out, "job integration-shard does not run internal/perf alone into coverage-perf.out")
	}
	// The parity of the named statements with the frozen views adds no covered
	// statement and runs before a release (parityGateFindings).
	gate := runOf(w.Jobs["coverage"])
	for _, want := range []string{
		// What is past its bound on the machine that ran it is measured on this
		// one, with the same flags, and judged on both (TST-012).
		"go run ./cmd/reqreport again -results test-unit.json -first test-unit-again.json -o test-unit-elsewhere.json -- -race -p 1 -shuffle=on -covermode=atomic -coverpkg=./...\n",
		"go run ./cmd/reqreport again -results test-integration.json -first test-integration-again.json -o test-integration-elsewhere.json -- -race -p 1 -timeout 25m -tags integration -covermode=atomic -coverpkg=./...\n",
		"-elsewhere unit=test-unit-elsewhere.json -elsewhere integration=test-integration-elsewhere.json",
		"scripts/boot-coverage.sh coverage-boot.out",
		"covergate -min 100 -exclusions test/coverage-exclusions.txt -o coverage.out",
		"parts/test-unit-part-*/coverage-unit.out parts/test-integration-part-*/coverage-integration.out parts/test-integration-part-6/coverage-perf.out coverage-boot.out",
		`go list ./... | go run ./internal/testkit/shardplan -alone "" -plan test/unit-shards.tsv -o test-unit.json parts/test-unit-part-*/test-unit.json`,
		"scripts/integration-packages.sh | go run ./internal/testkit/shardplan -plan test/integration-shards.tsv -o test-integration.json parts/test-integration-part-*/test-integration.json",
		"go run ./cmd/reqreport check -scope",
	} {
		if !strings.Contains(gate, want) {
			out = append(out, "job coverage does not run "+want)
		}
	}
	return out
}

// parityGateFindings: the parity of the named statements with the frozen views
// is a set of its own (-parity), run before a release in shards side by side;
// the parity job judges the shards together. Neither may swallow a failure.
func parityGateFindings(src []byte) []string {
	var w ciJobs
	if err := yaml.Unmarshal(src, &w); err != nil {
		return []string{"release-checks.yml does not parse: " + err.Error()}
	}
	var out []string
	if r := runOf(w.Jobs["parity-shard"]); !strings.Contains(r, "./internal/adapters/store -args -parity -parity.shard=") || !strings.Contains(r, "-parity.ran=") {
		out = append(out, "job parity-shard does not run a shard of the store's parity")
	}
	if r := runOf(w.Jobs["parity"]); !strings.Contains(r, "go run ./internal/testkit/paritygather ") {
		out = append(out, "job parity does not judge the shards together")
	}
	for _, job := range []string{"parity-shard", "parity"} {
		out = append(out, swallowFindings(job, w.Jobs[job])...)
	}
	return out
}

func TestTheParityRunsBeforeARelease(t *testing.T) {
	req.Covers(t, "TST-001")
	src := string(readWorkflows(t)["release-checks.yml"])
	for _, f := range parityGateFindings([]byte(src)) {
		t.Error(f)
	}
	for want, plant := range map[string][2]string{
		"job parity-shard does not run a shard":   {"./internal/adapters/store -args -parity", "./internal/adapters/store"},
		"job parity does not judge the shards":    {"go run ./internal/testkit/paritygather ", "true "},
		"job parity-shard sets continue-on-error": {"  parity-shard:\n", "  parity-shard:\n    continue-on-error: true\n"},
		"job parity sets continue-on-error":       {"  parity:\n", "  parity:\n    continue-on-error: true\n"},
		"swallows a failure with || true":         {"| tee test-parity.json | go run ./internal/testkit/gotestsum-lite", "| tee test-parity.json | go run ./internal/testkit/gotestsum-lite || true"},
		"release-checks.yml does not parse":       {"jobs:\n", "jobs: ["},
	} {
		bad := strings.Replace(src, plant[0], plant[1], 1)
		if bad == src {
			t.Fatalf("plant for %q changed nothing", want)
		}
		if got := strings.Join(parityGateFindings([]byte(bad)), "; "); !strings.Contains(got, want) {
			t.Errorf("planted %q, the rule said %q", want, got)
		}
	}
}

// shareFindings: a load run that leaves a missed share to a second machine
// (LOADRUN_ELSEWHERE) is followed by the job that judges it there: it waits for
// the run, reads the file that names the scenarios, runs them, and leaves
// nothing to a third.
func shareFindings(src []byte) []string {
	var w ciJobs
	if err := yaml.Unmarshal(src, &w); err != nil {
		return []string{"ci.yml does not parse: " + err.Error()}
	}
	var out []string
	leaves := func(j ciJob) bool {
		return strings.Contains(runOf(j), "LOADRUN_ELSEWHERE") || slices.ContainsFunc(j.Steps, func(s ciStep) bool { return s.Env["LOADRUN_ELSEWHERE"] != "" })
	}
	if !leaves(w.Jobs["load"]) {
		out = append(out, "job load judges a share on its own machine alone")
	}
	judged := w.Jobs["load-judged"]
	if !slices.Contains(needs(judged.Needs), "load") {
		out = append(out, "job load-judged does not need load")
	}
	if r := runOf(judged); !strings.Contains(r, "missed=$(cat first/load-elsewhere.txt)") || !strings.Contains(r, `LOADRUN_SCENARIOS="$missed" scripts/load-test.sh pr load-judged.md`+"\n") {
		out = append(out, "job load-judged does not run what the job load left to it")
	}
	if leaves(judged) {
		out = append(out, "job load-judged leaves a share to another machine")
	}
	return append(append(out, swallowFindings("load", w.Jobs["load"])...), swallowFindings("load-judged", judged)...)
}

func TestAShareLeftToASecondMachineIsJudgedThere(t *testing.T) {
	req.Covers(t, "TST-007")
	src := string(readWorkflows(t)["ci.yml"])
	for _, f := range shareFindings([]byte(src)) {
		t.Error(f)
	}
	const run = `LOADRUN_SCENARIOS="$missed" scripts/load-test.sh pr load-judged.md`
	for want, plant := range map[string][2]string{
		"judges a share on its own machine alone":   {"LOADRUN_ELSEWHERE: load-elsewhere.txt", "OTHER: load-elsewhere.txt"},
		"load-judged does not need load":            {"    needs: load\n", "    needs: lint\n"},
		"does not run what the job load left":       {run, "true"},
		"does not run what the job load left to it": {"missed=$(cat first/load-elsewhere.txt)", "missed="},
		"load-judged leaves a share":                {run, "LOADRUN_ELSEWHERE=x " + run},
		"job load-judged sets continue-on-error":    {"  load-judged:\n", "  load-judged:\n    continue-on-error: true\n"},
		"job load sets continue-on-error":           {"  load:\n", "  load:\n    continue-on-error: true\n"},
		"ci.yml does not parse":                     {"jobs:\n", "jobs: ["},
	} {
		bad := strings.Replace(src, plant[0], plant[1], 1)
		if bad == src {
			t.Fatalf("plant for %q changed nothing", want)
		}
		if got := strings.Join(shareFindings([]byte(bad)), "; "); !strings.Contains(got, want) {
			t.Errorf("planted %q, the rule said %q", want, got)
		}
	}
}

// set: a continue-on-error value that is present and not false.
func set(v any) bool { return v != nil && fmt.Sprint(v) != "false" }

// swallowFindings: a job that may not swallow a failure, neither by
// continue-on-error on the job or a step nor by || true in a step.
func swallowFindings(job string, j ciJob) []string {
	var out []string
	if set(j.ContinueOnError) {
		out = append(out, "job "+job+" sets continue-on-error")
	}
	for i, s := range j.Steps {
		if set(s.ContinueOnError) {
			out = append(out, fmt.Sprintf("job %s step %d (%s) sets continue-on-error", job, i+1, s.Name))
		}
		if orTrue.MatchString(s.Run) {
			out = append(out, fmt.Sprintf("job %s step %d (%s) swallows a failure with || true", job, i+1, s.Name))
		}
	}
	return out
}

// needsFindings: the coverage job waits for both test jobs, Sonar for the
// merged profile and for the docs-portal job, whose LCOV of the
// accessibility runner it reads.
func needsFindings(w ciJobs) []string {
	var out []string
	for job, want := range map[string][]string{"coverage": {"test-shard", "integration-shard"}, "sonar": {"coverage", "docs-portal"}} {
		for _, n := range want {
			if !slices.Contains(needs(w.Jobs[job].Needs), n) {
				out = append(out, "job "+job+" does not need "+n)
			}
		}
	}
	return out
}

func TestCoverageGateIsWired(t *testing.T) {
	req.Covers(t, "TST-001")
	ci := readWorkflows(t)["ci.yml"]
	if ci == nil {
		t.Fatal("ci.yml not read")
	}
	if f := coverageGateFindings(ci); len(f) > 0 {
		t.Fatal(strings.Join(f, "; "))
	}
	for want, plant := range map[string][2]string{
		"job coverage does not run covergate -min 100":           {"covergate -min 100", "covergate -min 95"},
		"job integration-shard does not measure every":           {"-coverpkg=./... -coverprofile=coverage-integration.out", "-coverprofile=coverage-integration.out"},
		"does not run internal/perf alone":                       {"-race -p 1 -count=1 -tags integration -covermode=atomic -coverpkg=./... -coverprofile=coverage-perf.out", "-race -count=1 -tags integration -covermode=atomic -coverpkg=./... -coverprofile=coverage-perf.out"},
		"job test-shard does not run its packages one at a time": {"go test -race -p 1 -shuffle=on", "go test -race -shuffle=on"},
		"does not run its packages one at a time":                {"-race -p 1 -count=1 -timeout 25m -tags integration -covermode=atomic -coverpkg=./... -coverprofile=coverage-integration.out", "-race -count=1 -timeout 25m -tags integration -covermode=atomic -coverpkg=./... -coverprofile=coverage-integration.out"},
		"one at a time, each within 25m":                         {"-p 1 -count=1 -timeout 25m -tags integration -covermode=atomic -coverpkg=./... -coverprofile=coverage-integration.out", "-p 1 -count=1 -tags integration -covermode=atomic -coverpkg=./... -coverprofile=coverage-integration.out"},
		"job coverage does not run scripts/boot":                 {"scripts/boot-coverage.sh coverage-boot.out", "true"},
		"job sonar does not need coverage":                       {"needs: [coverage, docs-portal]", "needs: [docs-portal]"},
		"job sonar does not need docs-portal":                    {"needs: [coverage, docs-portal]", "needs: [coverage]"},
		"ci.yml does not parse":                                  {"jobs:\n", "jobs: ["},
		"job coverage sets continue-on-error":                    {"    name: Coverage gate (100 % per package)\n", "    name: Coverage gate (100 % per package)\n    continue-on-error: true\n"},
		"(Merge and gate) sets continue-on-error":                {"      - name: Merge and gate\n", "      - name: Merge and gate\n        continue-on-error: ${{ true }}\n"},
		"(Merge and gate) swallows a failure":                    {"coverage-perf.out coverage-boot.out |", "coverage-perf.out coverage-boot.out || true |"},
		"swallows a failure with || true":                        {"-coverprofile=coverage-integration.out", "-coverprofile=coverage-integration.out || :"},
		"job integration-shard sets continue-on-error":           {"  integration-shard:\n", "  integration-shard:\n    continue-on-error: true\n"},
		"job coverage does not need integration-shard":           {"needs: [test-shard, integration-shard]", "needs: [test-shard]"},
		"job coverage does not run go run ./cmd/reqreport check": {"go run ./cmd/reqreport check", "echo"},
		"again -results test-unit.json -first":                   {"-first test-unit-again.json ", ""},
		"again -results test-integration.json -first":            {"-first test-integration-again.json ", ""},
		"job coverage does not run -elsewhere":                   {"-elsewhere unit=test-unit-elsewhere.json ", ""},
		"job coverage does not run go list":                      {`-alone "" -plan test/unit-shards.tsv -o`, `-plan test/unit-shards.tsv -o`},
	} {
		bad := strings.Replace(string(ci), plant[0], plant[1], 1)
		if bad == string(ci) {
			t.Fatalf("plant for %q changed nothing", want)
		}
		if got := strings.Join(coverageGateFindings([]byte(bad)), "; "); !strings.Contains(got, want) {
			t.Errorf("planted %q, the rule said %q", want, got)
		}
	}
	explicit := strings.Replace(string(ci), "      - name: Merge and gate\n", "      - name: Merge and gate\n        continue-on-error: false\n", 1)
	if f := coverageGateFindings([]byte(explicit)); explicit == string(ci) || len(f) > 0 {
		t.Errorf("continue-on-error: false swallows nothing, yet the rule said %q", f)
	}
	if got := needs(map[string]any{}); got != nil {
		t.Errorf("needs of a map = %v, want nil", got)
	}
}
