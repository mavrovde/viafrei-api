package conformance_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

const (
	tagObject = "1111111111111111111111111111111111111111"
	tagCommit = "2222222222222222222222222222222222222222"
)

// commitJobCases: what release.yml's commit job resolves, against a stub gh
// that answers the two API reads. An annotated tag is dereferenced to its
// commit; anything that is not a commit in the end is refused.
var commitJobCases = []struct {
	name, tag, ref, deref string
	want                  int
	sha                   string
}{
	{"an annotated tag", "v1.2.3", "tag " + tagObject, "commit " + tagCommit, 0, tagCommit},
	{"a lightweight tag", "v1.2.3", "commit " + tagCommit, "", 0, tagCommit},
	{"an rc tag", "v1.2.3-rc.1", "tag " + tagObject, "commit " + tagCommit, 1, ""},
	{"a tag of a tree", "v1.2.3", "tag " + tagObject, "tree " + tagCommit, 1, ""},
	{"a tag that does not resolve", "v1.2.3", "", "", 1, ""},
	{"not a release tag", "v1.2", "commit " + tagCommit, "", 1, ""},
}

func bashExit(err error) (int, error) {
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0, nil
	case errors.As(err, &exit):
		return exit.ExitCode(), nil
	}
	return -1, err
}

// runCommitJob runs the commit job's step against a stub gh and returns its
// exit status and the sha it wrote to GITHUB_OUTPUT.
func runCommitJob(run, tag, ref, deref string) (int, string, error) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		return -1, "", err
	}
	dir, err := os.MkdirTemp("", "commit-job")
	if err != nil {
		return -1, "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	stub := "#!/bin/sh\ncase \"$*\" in\n  *git/ref/tags/*) [ -n \"$STUB_REF\" ] && echo \"$STUB_REF\" ;;\n  *git/tags/*) [ -n \"$STUB_TAG\" ] && echo \"$STUB_TAG\" ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(stub), 0o700); err != nil { // #nosec G306 -- an executable stub in a private temp dir
		return -1, "", err
	}
	out := filepath.Join(dir, "output")
	cmd := exec.Command(bash, "--noprofile", "--norc", "-eo", "pipefail", "-c", run) // #nosec G204 -- the workflow's own step
	cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "TAG=" + tag, "GH_REPO=o/r", "GITHUB_OUTPUT=" + out, "STUB_REF=" + ref, "STUB_TAG=" + deref}
	code, err := bashExit(cmd.Run())
	b, _ := os.ReadFile(out) // #nosec G304 -- the temp file this function made
	return code, strings.TrimPrefix(strings.TrimSpace(string(b)), "sha="), err
}

// The commit job names the commit a release tag points at, and refuses what is
// no commit or no confirmed release.
func TestTheTaggedCommitIsResolved(t *testing.T) {
	req.Covers(t, "REL-015")
	var w ciJobs
	if err := yaml.Unmarshal(readWorkflows(t)["release.yml"], &w); err != nil {
		t.Fatal(err)
	}
	steps := w.Jobs["commit"].Steps
	if len(steps) != 1 {
		t.Fatalf("release.yml's commit job has %d steps", len(steps))
	}
	for _, c := range commitJobCases {
		if code, sha, err := runCommitJob(steps[0].Run, c.tag, c.ref, c.deref); err != nil || code != c.want || sha != c.sha {
			t.Errorf("%s: exit %d, sha %q, %v; want %d, %q", c.name, code, sha, err, c.want, c.sha)
		}
	}
	if got := needs(w.Jobs["publish"].Needs); !slices.Equal(got, []string{"commit"}) {
		t.Errorf("release.yml's publish needs %v, not the resolved commit", got)
	}
}

// mainPassed runs the last step of main.yml with the results of its jobs.
func mainPassed(run, tree, tested, ci string) (int, error) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		return -1, err
	}
	cmd := exec.Command(bash, "--noprofile", "--norc", "-eo", "pipefail", "-c", run) // #nosec G204 -- the workflow's own step
	cmd.Env = []string{"TREE=" + tree, "TESTED=" + tested, "CI=" + ci}
	return bashExit(cmd.Run())
}

// A push to main is green only with one of two proofs: the pull request's run
// of the same tree, which skips the run here, or a green run here. Whatever the
// question answered, a tree without a proof is tested.
func TestAPushIsTestedUnlessItsPullRequestWas(t *testing.T) {
	req.Covers(t, "REL-015")
	src := readWorkflows(t)["main.yml"]
	var w checkWorkflow
	if err := yaml.Unmarshal(src, &w); err != nil {
		t.Fatal(err)
	}
	if w.Jobs["passed"].If != "always()" || !slices.Equal(needs(w.Jobs["passed"].Needs), []string{"tree", "ci"}) || len(w.Jobs["passed"].Steps) != 1 {
		t.Fatal("main.yml's last job can be skipped or does not wait for tree and ci")
	}
	step := w.Jobs["passed"].Steps[0]
	for name, value := range map[string]string{"TREE": "tree.result", "TESTED": "tree.outputs.tested", "CI": "ci.result"} {
		if step.Env[name] != "${{ needs."+value+" }}" {
			t.Errorf("main.yml's last job reads %s from %q", name, step.Env[name])
		}
	}
	for _, tested := range []string{"true", "false", ""} {
		if got := runs(w.Jobs["ci"].If, map[string]any{"needs.tree.result": "success", "needs.tree.outputs.tested": tested}); got != (tested != "true") {
			t.Errorf("with tested=%q CI runs=%v", tested, got)
		}
		for _, tree := range []string{"success", "failure", "cancelled", "skipped"} {
			for _, ci := range []string{"success", "failure", "cancelled", "skipped"} {
				want := 1
				if tree == "success" && (tested == "true" && ci == "skipped" || tested == "false" && ci == "success") {
					want = 0
				}
				if code, err := mainPassed(step.Run, tree, tested, ci); err != nil || code != want {
					t.Errorf("tree %s, tested %q, ci %s: exit %d, %v; want %d", tree, tested, ci, code, err, want)
				}
			}
		}
	}
	// The question is ci-gate.sh's, and only its yes skips the run.
	if !strings.Contains(string(src), `if scripts/ci-gate.sh ci "$GITHUB_SHA"; then
            echo "tested=true"`) || strings.Count(string(src), "tested=true") != 1 {
		t.Error("main.yml calls a tree tested without scripts/ci-gate.sh")
	}
}
