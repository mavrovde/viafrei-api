package conformance_test

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// mutationShardFindings holds mutation.yml to the sharded run: as many shards
// as the plan counts, at most eight at a time, each mutating its shard of
// that count, fail-fast off, and a gate that runs unless cancelled, needs the
// plan and the shards, passes only when each succeeded, and gathers every report
// of the whole scope: a repeat adds those it kept from the red night. The shards
// of the units are proved disjoint, complete,
// none empty and within the budget by internal/testkit/mutgate/shard_test.go.
func mutationShardFindings(wf string) []string {
	var out []string
	for _, want := range []struct{ text, finding string }{
		{"\n    strategy:\n      fail-fast: false\n      max-parallel: 8\n      matrix:\n        shard: ${{ fromJSON(needs.plan.outputs.shards) }}\n", "the matrix is not the plan's shards, eight at a time, with fail-fast off"},
		{"          SHARD: ${{ matrix.shard }}/${{ needs.plan.outputs.count }}\n", "a shard does not mutate its shard of the plan's count"},
		{"scripts/mutation.sh shard \"$SHARD\" mutation-shard\n", "a shard does not mutate its units"},
		{"\n    needs: [plan, shards]\n    if: ${{ !cancelled() }}\n", "the gate does not wait for the shards, or does not run when one failed"},
		{"          NEEDED: plan=${{ needs.plan.result }} shards=${{ needs.shards.result }}\n        run: |\n          " + strings.ReplaceAll(strings.TrimSuffix(neededGuard, "\n"), "\n", "\n          ") + "\n", "the gate does not stop on a shard that did not succeed"},
		{"if [[ -d mutation-plan/kept ]]; then cp -R mutation-plan/kept mutation-shards/kept; fi\n", "the gate of a repeat does not judge the reports it kept"},
		{"          since=$(scripts/night.sh since mutation)\n          echo \"commit=$since\" >> \"$GITHUB_OUTPUT\"\n", "the packages that changed are not judged by themselves"},
		{"          SINCE: ${{ needs.plan.outputs.since }}\n", "the gate does not know since when the packages changed"},
		{"    name: \"Mutation testing: mutation\"\n", "the gate does not carry the name of its part"},
		{"\n          scripts/mutation.sh gather mutation-shards mutation-report.md \"$SINCE\"\n", "the gate does not gather the shards' reports"},
		{"\n          base=(full)\n          if [[ -n $REPEAT ]]; then\n", "a night does not mutate every package"},
		{"              base=(\"$FROM\" reports)\n", "a repeat does not start from the red night and its reports"},
	} {
		if !strings.Contains(wf, want.text) {
			out = append(out, want.finding)
		}
	}
	if strings.Contains(wf, "continue-on-error") {
		out = append(out, "a mutation job may fail without failing the run")
	}
	if strings.Contains(wf, "scripts/mutation.sh full") {
		out = append(out, "a job runs the whole full set serially")
	}
	if strings.Count(wf, "if [[ -f mutation-plan/only.txt ]]; then export MUTATION_ONLY=mutation-plan/only.txt; fi") != 1 {
		out = append(out, "the shards alone do not read the plan's list")
	}
	return out
}

func TestTheMutationRunIsShardsAndAGate(t *testing.T) {
	req.Covers(t, "TST-002")
	b, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "mutation.yml"))
	if err != nil {
		t.Fatal(err)
	}
	wf := string(b)
	if f := mutationShardFindings(wf); len(f) > 0 {
		t.Fatalf("mutation.yml: %v", f)
	}
	for planted, want := range map[string][2]string{
		"four shards":               {"${{ fromJSON(needs.plan.outputs.shards) }}", "[1, 2, 3, 4]"},
		"all at once":               {"      max-parallel: 8\n", ""},
		"a repeat that forgets":     {"cp -R mutation-plan/kept", "true"},
		"a repeat of nothing":       {"base=(\"$FROM\" reports)", "base=(HEAD reports)"},
		"a gate of its own":         {"export MUTATION_ONLY=mutation-plan/only.txt", "true"},
		"fail-fast":                 {"      fail-fast: false\n", "      fail-fast: true\n"},
		"a shard of 4":              {"/${{ needs.plan.outputs.count }}", "/4"},
		"a gate on success":         {"    if: ${{ !cancelled() }}\n", "    if: success()\n"},
		"a lenient fan-in":          {" shards=${{ needs.shards.result }}", ""},
		"a change not judged alone": {"since=$(scripts/night.sh since mutation)", "since="},
		"no gather":                 {"scripts/mutation.sh gather mutation-shards", "scripts/mutation.sh full"},
		"an optional shard":         {"    timeout-minutes: 25\n    strategy:", "    timeout-minutes: 25\n    continue-on-error: true\n    strategy:"},
		"no wait for shards":        {"    needs: [plan, shards]\n", "    needs: plan\n"},
	} {
		bad := strings.Replace(wf, want[0], want[1], 1)
		if bad == wf {
			t.Fatalf("%s: the planted text is not in mutation.yml", planted)
		}
		if len(mutationShardFindings(bad)) == 0 {
			t.Errorf("%s: planted and not reported", planted)
		}
	}
}

// nights are the night workflows, with the jobs of each beside the question and
// the report: every heavy test of this repository is in one of them (owner,
// 31 December 2026).
var nights = map[string][]string{
	"mutation-nightly.yml": {"mutation"},
	"fuzz-nightly.yml":     {"plan", "native", "gather", "schema"},
	"load-nightly.yml":     {"load", "gather", "judged"},
	"checks-nightly.yml":   {"parity-shard", "parity", "zap"},
}

// judging are the steps of the nights that judge the code: one of them red is a
// finding, which stops a release. Every other step has a name that
// scripts/night.sh knows as no finding (stepFindings).
var judging = map[string][]string{
	"mutation-nightly.yml": nil,
	"mutation.yml":         {"The units of the shard", "Mutation testing"},
	"fuzz-nightly.yml":     {"The job's fuzz target", "One report over every target", "Long run against the compose stack, every answer within 2.05 s"},
	"load-nightly.yml":     {"The shard's scenarios on a test stack of its own", "Merge the shards and compare", "What was missed on the first machine, on this one"},
	"checks-nightly.yml":   {"go test -tags integration (store parity against the frozen views)", "Every named statement ran and compared rows, over the shards", "The scan"},
}

// heavy are the commands of a heavy test. No workflow but a night's, or one a
// night calls, may run one.
var heavy = []string{"scripts/mutation.sh", "scripts/fuzz.sh", "scripts/load-test.sh", "scripts/zap-scan.sh", "make compose-test", "scripts/compose-smoke.sh", "-args -parity"}

// nightFindings holds every heavy test to one run a night: each night workflow
// runs by one schedule, not at a full hour, and by hand, whole or the failed
// parts of a red run; it asks scripts/night.sh what to run, and its last job, which
// needs every other, tells that script how each ended. No other workflow runs a
// heavy test, starts a night or runs on a schedule, and none runs on a pull
// request.
func nightFindings(files map[string][]byte) []string {
	var out []string
	for name, jobs := range nights {
		night := string(files[name])
		short := strings.TrimSuffix(name, ".yml")
		var w gatedWorkflow
		if err := yaml.Unmarshal(files[name], &w); err != nil {
			out = append(out, name+" does not parse")
			continue
		}
		ids := slices.Sorted(maps.Keys(w.Jobs))
		if want := slices.Sorted(slices.Values(append([]string{"question", "report"}, jobs...))); !slices.Equal(ids, want) {
			out = append(out, fmt.Sprintf("%s has the jobs %v, not %v", name, ids, want))
		}
		results := "question=${{ needs.question.result }}"
		for _, j := range jobs {
			results += " " + j + "=${{ needs." + j + ".result }}"
		}
		for _, want := range []struct{ text, finding string }{
			{"\non:\n  schedule:\n    - cron: \"17 4 * 1-3,11,12 *\" # UTC, November to March\n    - cron: \"17 3 * 4-10 *\" # UTC, April to October\n  workflow_dispatch:\n    inputs:\n      repeat:\n", "it does not run once a night and by hand alone"},
			{"${{ inputs.repeat && format(', repeats run {0}', inputs.repeat) || '' }}\n", "the title of a repeat does not name the run it repeats"},
			{"\nconcurrency:\n  group: " + short + "\n  cancel-in-progress: false\n", "a repeat does not wait for the run it repeats"},
			{" scripts/night.sh plan ", "it does not ask what to run"},
			{"\n    needs: [question, " + strings.Join(jobs, ", ") + "]\n    if: ${{ always() && github.ref == 'refs/heads/main' }}\n", "the report does not wait for every job, or does not run after a red one"},
			{"          RESULTS: " + results + "\n", "the report does not know how each job ended"},
			{"          RUN: ${{ needs.question.outputs.run }}\n", "the report does not know whether the night ran"},
			{"        run: scripts/night.sh report", "a red night opens no issue"},
		} {
			if !strings.Contains(night, want.text) {
				out = append(out, name+": "+want.finding)
			}
		}
		for id, j := range w.Jobs {
			for scope, grant := range j.Permissions {
				its := id == "report" && (scope == "issues" || scope == "actions") || id == "zap" && scope == "security-events"
				if grant == "write" && !its {
					out = append(out, name+": the job "+id+" may write "+scope)
				}
			}
		}
	}
	// a scan that could not be made is no finding, and says so under the one name night.sh knows
	if !strings.Contains(string(files["checks-nightly.yml"]), "        id: scan\n        run: scripts/night.sh try scripts/zap-scan.sh\n") || !strings.Contains(string(files["checks-nightly.yml"]), "      - name: The check could be made\n        env:\n          UNCHECKED: ${{ steps.scan.outputs.unchecked }}\n        run: test -z \"$UNCHECKED\"\n") {
		out = append(out, "checks-nightly.yml: a scan that could not be made is lost or a finding")
	}
	broken, err := noFinding()
	if err != nil {
		return append(out, err.Error())
	}
	for name, judges := range judging {
		out = append(out, stepFindings(name, files[name], judges, broken)...)
	}
	for name, b := range files {
		wf := string(b)
		if _, night := nights[name]; night {
			continue
		}
		if strings.Contains(wf, "\n  schedule:\n") {
			out = append(out, name+" runs on a schedule")
		}
		for line := range strings.SplitSeq(wf, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "#") {
				continue
			}
			for n := range nights {
				if strings.Contains(line, n) {
					out = append(out, name+" starts or calls "+n)
				}
			}
			for _, h := range heavy {
				if strings.Contains(line, h) && name != "mutation.yml" {
					out = append(out, name+" runs a heavy test: "+h)
				}
			}
			if strings.Contains(line, "workflows/mutation.yml") {
				out = append(out, name+" runs the mutants")
			}
		}
	}
	if !strings.Contains(string(files["mutation.yml"]), "\non:\n  workflow_call:\n    inputs:\n") || strings.Contains(string(files["mutation.yml"]), "\n  workflow_dispatch:") || strings.Contains(string(files["mutation.yml"]), "\n  pull_request:") {
		out = append(out, "mutation.yml runs by itself")
	}
	return out
}

// noFinding is the pattern of the step names that scripts/night.sh takes for no
// finding when they fail (BROKEN), read from the script itself.
func noFinding() (*regexp.Regexp, error) {
	b, err := os.ReadFile(filepath.Join(root, "scripts", "night.sh"))
	if err != nil {
		return nil, err
	}
	report := regexp.MustCompile(`(?m)^REPORT_STEP='(.+)'$`).FindSubmatch(b)
	broken := regexp.MustCompile(`(?m)^BROKEN="(.+)"$`).FindSubmatch(b)
	if report == nil || broken == nil {
		return nil, fmt.Errorf("scripts/night.sh does not say which steps are no finding")
	}
	return regexp.Compile(strings.NewReplacer("$REPORT_STEP", string(report[1]), `\$`, "$").Replace(string(broken[1])))
}

// stepFindings: each step of a night is one of those that judge, or has a name
// by which its failure is no finding. GitHub calls an action without a name
// "Run <action>", which is none; a command without a name is called "Run <its
// first line>", and scripts/night.sh would read "Run scripts/x.sh" as an action
// that broke, so every command needs a name.
func stepFindings(name string, src []byte, judges []string, broken *regexp.Regexp) []string {
	var w struct {
		Jobs map[string]struct {
			Steps []struct {
				Name string `yaml:"name"`
				Run  string `yaml:"run"`
				Uses string `yaml:"uses"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(src, &w); err != nil {
		return []string{name + " does not parse"}
	}
	var out []string
	judged := map[string]bool{}
	for id, j := range w.Jobs {
		for i, s := range j.Steps {
			called := s.Name
			if called == "" {
				called = "Run " + s.Uses
			}
			switch {
			case s.Run != "" && s.Name == "":
				out = append(out, fmt.Sprintf("%s: step %d of the job %s is a command without a name", name, i+1, id))
			case s.Run != "" && slices.Contains(judges, s.Name):
				judged[s.Name] = true
			case !broken.MatchString(called):
				out = append(out, fmt.Sprintf("%s: the step %q of the job %s neither judges nor says that it does not", name, called, id))
			}
		}
	}
	for _, s := range judges {
		if !judged[s] {
			out = append(out, fmt.Sprintf("%s: no step %q judges", name, s))
		}
	}
	return out
}

func TestEveryHeavyTestRunsOnceANight(t *testing.T) {
	req.Covers(t, "TST-002", "TST-007", "TST-016")
	files := readWorkflows(t)
	if f := nightFindings(files); len(f) > 0 {
		t.Fatal(strings.Join(f, "\n"))
	}
	for _, p := range [][3]string{
		{"mutation-nightly.yml", "17 3 * 4-10 *", "0 3 * 4-10 *"},
		{"fuzz-nightly.yml", "  schedule:\n    - cron: \"17 4 * 1-3,11,12 *\" # UTC, November to March\n", ""},
		{"load-nightly.yml", "night.sh plan", "night.sh clear"},
		{"checks-nightly.yml", "night.sh try ", ""},
		{"checks-nightly.yml", "The check could be made", "The check"},
		{"load-nightly.yml", "    needs: [question, load, gather, judged]\n", "    needs: [question, load, gather]\n"},
		{"checks-nightly.yml", " zap=${{ needs.zap.result }}", ""},
		{"checks-nightly.yml", "always() && github.ref", "success() && github.ref"},
		{"checks-nightly.yml", "always() && github.ref", "!cancelled() && github.ref"}, // a cancelled night tells nobody
		{"fuzz-nightly.yml", "night.sh report", "night.sh clear"},
		{"fuzz-nightly.yml", "', repeats run {0}'", "', again {0}'"},
		{"fuzz-nightly.yml", "  cancel-in-progress: false", "  cancel-in-progress: true"},
		{"fuzz-nightly.yml", "\njobs:\n", "\njobs:\n  extra:\n    runs-on: ubuntu-24.04\n"},
		{"mutation-nightly.yml", "      actions: read # the earlier", "      actions: write # the earlier"},
		{"mutation-nightly.yml", "\njobs:\n", "\njobs: [\n"},
		{"checks-nightly.yml", "      - name: The scan\n        id: scan\n        run:", "      - run:"},
		{"mutation.yml", "      - name: Mutation testing\n        env:", "      - env:"},
		{"mutation.yml", "name: Prepare the plan, every", "name: The plan, every"},                                                       // a plan that reads as a finding
		{"fuzz-nightly.yml", "name: Prepare the targets", "name: The targets"},                                                           // the same
		{"load-nightly.yml", "      - uses: actions/upload-artifact", "      - name: The report\n        uses: actions/upload-artifact"}, // a named upload
		{"mutation.yml", "name: The units of the shard", "name: Prepare the units of the shard"},                                         // a finding that is none
		{"ci.yml", "make compose-ready ", "make compose-test "},
		{"mutation.yml", "  workflow_call:\n", "  workflow_dispatch:\n  workflow_call:\n"},
		{"release.yml", "\non:\n", "\non:\n  schedule:\n    - cron: \"1 1 * * *\"\n"},
		{"release.yml", "\n  docs:\n", "\n  full:\n    steps:\n      - run: gh workflow run mutation-nightly.yml\n\n  docs:\n"},
		{"ci.yml", "\n  image:\n", "\n  load:\n    steps:\n      - run: scripts/load-test.sh pr r.md\n\n  image:\n"},
		{"ci.yml", "\n  image:\n", "\n  mutants:\n    uses: ./.github/workflows/mutation.yml\n\n  image:\n"},
	} {
		bad := maps.Clone(files)
		bad[p[0]] = []byte(strings.Replace(string(files[p[0]]), p[1], p[2], 1))
		if string(bad[p[0]]) == string(files[p[0]]) {
			t.Fatalf("the plant %q changed nothing", p[1])
		}
		if len(nightFindings(bad)) == 0 {
			t.Errorf("%q planted and not reported", p[2])
		}
	}
}
