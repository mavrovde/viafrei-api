package conformance_test

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// mutationShardFindings holds mutation.yml to the sharded run: as many shards
// as the plan counts, at most ten at a time in a release and eight at night, each mutating its shard of
// that count, fail-fast off, and a gate that runs unless cancelled, needs the
// plan and the shards, passes only a plan that succeeded with every shard
// green (or a plan of none, whose shards are skipped), and gathers every report
// over the plan's own list. A release mutates what changed since the last tag,
// and mutation-nightly.yml everything once a night. The shards of the units are proved disjoint, complete,
// none empty and within the budget by internal/testkit/mutgate/shard_test.go.
func mutationShardFindings(wf string) []string {
	var out []string
	for _, want := range []struct{ text, finding string }{
		{"\n    strategy:\n      fail-fast: false\n      max-parallel: ${{ github.event_name == 'pull_request' && 10 || 8 }}\n      matrix:\n        shard: ${{ fromJSON(needs.plan.outputs.shards) }}\n", "the matrix is not the plan's shards, ten at a time in a release and eight at night, with fail-fast off"},
		{"          SHARD: ${{ matrix.shard }}/${{ needs.plan.outputs.count }}\n", "a shard does not mutate its shard of the plan's count"},
		{"scripts/mutation.sh shard \"$SHARD\" mutation-shard\n", "a shard does not mutate its units"},
		{"\n    needs: [plan, shards]\n    if: ${{ !cancelled() }}\n", "the gate does not wait for the shards, or does not run when one failed"},
		{"          case \"$PLAN $COUNT $SHARDS\" in\n            \"success 0 skipped\") ;;\n            \"success \"[1-9]*\" success\") ;;\n            *) echo ", "the gate does not stop on a shard that did not succeed"},
		{"\n          scripts/mutation.sh gather mutation-shards mutation-report.md\n", "the gate does not gather the shards' reports"},
		{"\n          base=full own=()\n          if [[ $GITHUB_EVENT_NAME == pull_request ]]; then\n            base=$(git describe --tags --abbrev=0 --match 'v[0-9]*' HEAD)\n            if [[ $(tr -d '[:space:]' < version.txt) == *.0 ]]; then own=(own); fi\n          fi\n", "the run is not since the last release on a pull request, and the full one else"},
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
	if strings.Count(wf, "if [[ -f mutation-plan/only.txt ]]; then export MUTATION_ONLY=mutation-plan/only.txt; fi") != 2 {
		out = append(out, "the shards and the gate do not read the plan's list")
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
		"four shards":                    {"${{ fromJSON(needs.plan.outputs.shards) }}", "[1, 2, 3, 4]"},
		"all at once":                    {"      max-parallel: ${{ github.event_name == 'pull_request' && 10 || 8 }}\n", ""},
		"a patch without its dependants": {"== *.0 ]]", "!= *.0 ]]"},
		"a gate of its own":              {"export MUTATION_ONLY=mutation-plan/only.txt", "true"},
		"fail-fast":                      {"      fail-fast: false\n", "      fail-fast: true\n"},
		"a shard of 4":                   {"/${{ needs.plan.outputs.count }}", "/4"},
		"a gate on success":              {"    if: ${{ !cancelled() }}\n", "    if: success()\n"},
		"a lenient fan-in":               {"\"success \"[1-9]*\" success\")", "\"success \"[1-9]*)"},
		"no gather":                      {"scripts/mutation.sh gather mutation-shards", "scripts/mutation.sh full"},
		"an optional shard":              {"    timeout-minutes: 15\n    strategy:", "    timeout-minutes: 15\n    continue-on-error: true\n    strategy:"},
		"no wait for shards":             {"    needs: [plan, shards]\n", "    needs: plan\n"},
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

// nightFindings holds every mutant to one run a night: mutation-nightly.yml by
// one schedule, not at a full hour, and by hand, left out when the commit passed
// already, its red reported by the one job that may write issues; and no other
// workflow starts it, runs on a schedule, or waits for it.
func nightFindings(files map[string][]byte) []string {
	var out []string
	night := string(files["mutation-nightly.yml"])
	for _, want := range []struct{ text, finding string }{
		{"\non:\n  schedule:\n    - cron: \"17 4 * 1-3,11,12 *\" # UTC, November to March\n    - cron: \"17 3 * 4-10 *\" # UTC, April to October\n  workflow_dispatch:\n\npermissions:\n  contents: read\n", "it does not run once a night and by hand alone"},
		{"        run: scripts/mutation-night.sh needed | tee -a \"$GITHUB_OUTPUT\"\n", "it does not ask whether main has changed"},
		{"\n    if: needs.question.outputs.run == 'true'\n    permissions:\n      contents: read\n    uses: ./.github/workflows/mutation.yml\n", "it does not run the shards when it must"},
		{"\n    if: ${{ always() && github.ref == 'refs/heads/main' && (needs.question.result != 'success' || (needs.question.outputs.run == 'true' && needs.mutation.result != 'success')) }}\n", "a red night is not reported"},
		{"        run: scripts/mutation-night.sh report\n", "a red night opens no issue"},
	} {
		if !strings.Contains(night, want.text) {
			out = append(out, "mutation-nightly.yml: "+want.finding)
		}
	}
	if strings.Count(night, ": write") != 1 || !strings.Contains(night, "\n      issues: write ") {
		out = append(out, "mutation-nightly.yml: more than the report may write")
	}
	// A release is refused while the issue of a red night is open, or when no
	// recent night ended (it reads the runs): before its tag, and again before its image.
	for name, before := range map[string]string{"release-checks.yml": "\n        run: scripts/mutation-night.sh clear\n", "release.yml": "\n        run: scripts/mutation-night.sh clear\n"} {
		job := map[string]string{"release-checks.yml": "\n  passed:\n", "release.yml": "\n  publish:\n"}[name]
		_, body, _ := strings.Cut(string(files[name]), job)
		if clear, build := strings.Index(body, before), strings.Index(body, "docker/build-push-action@"); clear < 0 || (build >= 0 && build < clear) || !strings.Contains(body[:clear], "\n      issues: read") || !strings.Contains(body[:clear], "\n      actions: read") {
			out = append(out, name+" does not refuse a release over a red night")
		}
	}
	for name, b := range files {
		wf := string(b)
		if name != "mutation-nightly.yml" && strings.Contains(wf, "\n  schedule:\n") {
			out = append(out, name+" runs on a schedule")
		}
		if strings.Contains(wf, "gh workflow run mutation") && name != "mutation-nightly.yml" {
			out = append(out, name+" starts the run of every mutant")
		}
	}
	if strings.Contains(string(files["mutation.yml"]), "\n  workflow_dispatch:") {
		out = append(out, "mutation.yml runs by itself")
	}
	return out
}

func TestEveryMutantIsJudgedOnceANight(t *testing.T) {
	req.Covers(t, "TST-002")
	files := readWorkflows(t)
	if f := nightFindings(files); len(f) > 0 {
		t.Fatal(f)
	}
	for _, p := range [][3]string{
		{"mutation-nightly.yml", "17 3 * 4-10 *", "0 3 * 4-10 *"},
		{"mutation-nightly.yml", "mutation-night.sh needed", "mutation-night.sh other"},
		{"mutation-nightly.yml", "outputs.run == 'true'\n", "outputs.run != ''\n"},
		{"mutation-nightly.yml", "always() && github.ref", "success() && github.ref"},
		{"mutation-nightly.yml", "always() && github.ref", "!cancelled() && github.ref"}, // a cancelled night tells nobody
		{"mutation-nightly.yml", "mutation-night.sh report", "mutation-night.sh needed"},
		{"mutation-nightly.yml", "      actions: read # the jobs", "      actions: write # the jobs"},
		{"mutation.yml", "on:\n  workflow_call:\n", "on:\n  workflow_call:\n  workflow_dispatch:\n"},
		{"release.yml", "mutation-night.sh clear", "mutation-night.sh needed"},
		{"release-checks.yml", "mutation-night.sh clear", "mutation-night.sh needed"},
		{"release.yml", "      issues: read", "      issues: none"},
		{"release-checks.yml", "      actions: read", "      actions: none"},
		{"release.yml", "\non:\n", "\non:\n  schedule:\n    - cron: \"1 1 * * *\"\n"},
		{"release.yml", "\n  docs:\n", "\n  full:\n    steps:\n      - run: gh workflow run mutation-nightly.yml\n\n  docs:\n"},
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
