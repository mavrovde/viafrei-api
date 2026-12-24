package conformance_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// mutationShardFindings holds mutation.yml to the sharded run: as many shards
// as the plan counts, at most fourteen at a time, each mutating its shard of
// that count, fail-fast off, and a gate that runs unless cancelled, needs the
// plan and the shards, passes only a plan that succeeded with every shard
// green (or a plan of none, whose shards are skipped), and gathers every report
// over the plan's own list. A patch release mutates what changed since the last
// tag, X.Y.0 everything. The shards of the units are proved disjoint, complete,
// none empty and within the budget by internal/testkit/mutgate/shard_test.go.
func mutationShardFindings(wf string) []string {
	var out []string
	for _, want := range []struct{ text, finding string }{
		{"\n    strategy:\n      fail-fast: false\n      max-parallel: 14\n      matrix:\n        shard: ${{ fromJSON(needs.plan.outputs.shards) }}\n", "the matrix is not the plan's shards, fourteen at a time, with fail-fast off"},
		{"          SHARD: ${{ matrix.shard }}/${{ needs.plan.outputs.count }}\n", "a shard does not mutate its shard of the plan's count"},
		{"scripts/mutation.sh shard \"$SHARD\" mutation-shard\n", "a shard does not mutate its units"},
		{"\n    needs: [plan, shards]\n    if: ${{ !cancelled() }}\n", "the gate does not wait for the shards, or does not run when one failed"},
		{"          case \"$PLAN $COUNT $SHARDS\" in\n            \"success 0 skipped\") ;;\n            \"success \"[1-9]*\" success\") ;;\n            *) echo ", "the gate does not stop on a shard that did not succeed"},
		{"\n          scripts/mutation.sh gather mutation-shards mutation-report.md\n", "the gate does not gather the shards' reports"},
		{"\n          base=full\n          if [[ $GITHUB_EVENT_NAME == pull_request && $(tr -d '[:space:]' < version.txt) != *.0 ]]; then\n            base=$(git describe --tags --abbrev=0 --match 'v[0-9]*' HEAD)\n          fi\n", "the run is not the full one for X.Y.0 and by hand, else since the last release"},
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
		"four shards":        {"${{ fromJSON(needs.plan.outputs.shards) }}", "[1, 2, 3, 4]"},
		"all at once":        {"      max-parallel: 14\n", ""},
		"a patch in full":    {"!= *.0 ]]", "== *.0 ]]"},
		"a gate of its own":  {"export MUTATION_ONLY=mutation-plan/only.txt", "true"},
		"fail-fast":          {"      fail-fast: false\n", "      fail-fast: true\n"},
		"a shard of 4":       {"/${{ needs.plan.outputs.count }}", "/4"},
		"a gate on success":  {"    if: ${{ !cancelled() }}\n", "    if: success()\n"},
		"a lenient fan-in":   {"\"success \"[1-9]*\" success\")", "\"success \"[1-9]*)"},
		"no gather":          {"scripts/mutation.sh gather mutation-shards", "scripts/mutation.sh full"},
		"an optional shard":  {"    timeout-minutes: 30\n    strategy:", "    timeout-minutes: 30\n    continue-on-error: true\n    strategy:"},
		"no wait for shards": {"    needs: [plan, shards]\n", "    needs: plan\n"},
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
