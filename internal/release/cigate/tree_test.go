package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

const (
	headSHA   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	parentSHA = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	treeSHA   = "cccccccccccccccccccccccccccccccccccccccc"
	mine      = `[{"merged_at":"2026-12-24T10:00:00Z","merge_commit_sha":"` + sha + `","head":{"sha":"` + headSHA + `","repo":{"full_name":"` + repo + `"}}}]`
)

// proof is a complete proof that headSHA has the tree of sha.
func proof() map[string]string {
	return map[string]string{
		commitFile:    `{"sha":"` + sha + `","commit":{"tree":{"sha":"` + treeSHA + `"}},"parents":[{"sha":"` + parentSHA + `"}]}`,
		pullsFile:     mine,
		headFile:      `{"sha":"` + headSHA + `","commit":{"tree":{"sha":"` + treeSHA + `"}},"parents":[]}`,
		headPullsFile: mine,
		compareFile:   `{"merge_base_commit":{"sha":"` + parentSHA + `"},"behind_by":0}`,
	}
}

func proofDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// treeGate asks the gate for sha by the proof, with the head's runs and checks.
func treeGate(t *testing.T, files map[string]string, event, conclusion string) (int, string, string) {
	t.Helper()
	var out, errs bytes.Buffer
	checks := strings.ReplaceAll(listing(1, cr("CI passed", "completed", conclusion, "02")), sha, headSHA)
	code := run([]string{
		"-sha", sha, "-repo", repo, "-workflow", ci, "-tree", proofDir(t, files), "-require", "CI passed",
		"-workflow-runs", file(t, runsAnswer(wr(7, ci, headSHA, event, "feat/x", repo))),
	}, strings.NewReader(checks), &out, &errs)
	return code, out.String(), errs.String()
}

// A commit is passed by the run of the pull request whose head has its very
// tree, when that run is green, and by no other run.
func TestTheSameTreeIsTestedOnce(t *testing.T) {
	req.Covers(t, "REL-015")
	if code, out, errs := treeGate(t, proof(), "pull_request", "success"); code != 0 || !strings.Contains(out, "whose head aaaaaaaaaaaa has the same tree") {
		t.Fatalf("exit %d, %q %q", code, out, errs)
	}
	for _, c := range []struct{ event, conclusion, want string }{
		{"pull_request", "failure", `"CI passed" concluded "failure"`},
		{"pull_request", "skipped", `"CI passed" concluded "skipped"`},
		{"pull_request", "cancelled", `"CI passed" concluded "cancelled"`},
		{"push", "success", "not evidence"},
		{"workflow_dispatch", "success", "not evidence"},
	} {
		if code, _, errs := treeGate(t, proof(), c.event, c.conclusion); code != 1 || !strings.Contains(errs, c.want) {
			t.Errorf("%s, %s: exit %d, %q", c.event, c.conclusion, code, errs)
		}
	}
	other := strings.Repeat("d", 40)
	for name, c := range map[string]struct{ file, from, to, want string }{
		"another tree":                     {headFile, treeSHA, other, "its tree is not the tree"},
		"another head answered":            {headFile, headSHA, other, "its tree is not the tree"},
		"no tree":                          {headFile, treeSHA, "", "its tree is not the tree"},
		"main moved on before the merge":   {compareFile, `"behind_by":0`, `"behind_by":2`, "does not hold the main"},
		"no comparison":                    {compareFile, `,"behind_by":0`, ``, "does not hold the main"},
		"another base compared":            {compareFile, parentSHA, other, "does not hold the main"},
		"a second pull request":            {headPullsFile, "}}}]", `}}},{"head":{"sha":"` + headSHA + `"}}]`, "2 pull requests have the head"},
		"a direct push":                    {pullsFile, mine, "[]", "the merge commit of no pull request"},
		"another commit of a pull request": {pullsFile, `"merge_commit_sha":"` + sha, `"merge_commit_sha":"` + other, "the merge commit of no pull request"},
		"not merged":                       {pullsFile, `"2026-12-24T10:00:00Z"`, "null", "the merge commit of no pull request"},
		"a fork's":                         {pullsFile, repo, "fork/api", "the merge commit of no pull request"},
		"a deleted fork's":                 {pullsFile, `{"full_name":"` + repo + `"}`, "null", "the merge commit of no pull request"},
		"a merge commit":                   {commitFile, `"parents":[`, `"parents":[{"sha":"x"},`, "has 2 parents"},
		"an answer that is none":           {compareFile, "{", "<html>", "not GitHub's answer"},
	} {
		files := proof()
		files[c.file] = strings.Replace(files[c.file], c.from, c.to, 1)
		if files[c.file] == proof()[c.file] {
			t.Fatalf("%s: the plant changed nothing", name)
		}
		if code, _, errs := treeGate(t, files, "pull_request", "success"); code != 1 || !strings.Contains(errs, c.want) {
			t.Errorf("%s: exit %d, %q", name, code, errs)
		}
	}
	missing := proof()
	delete(missing, pullsFile)
	if code, _, errs := treeGate(t, missing, "pull_request", "success"); code != 1 || !strings.Contains(errs, pullsFile) {
		t.Errorf("no answer: exit %d, %q", code, errs)
	}
}

// -compare names the comparison the proof needs, from its first two answers.
func TestTheComparisonOfAProof(t *testing.T) {
	req.Covers(t, "REL-015")
	ask := func(files map[string]string) (int, string, string) {
		var out, errs bytes.Buffer
		code := run([]string{"-sha", sha, "-repo", repo, "-compare", proofDir(t, files)}, strings.NewReader(""), &out, &errs)
		return code, out.String(), errs.String()
	}
	if code, out, errs := ask(proof()); code != 0 || out != parentSHA+"..."+headSHA+"\n" {
		t.Errorf("exit %d, %q %q", code, out, errs)
	}
	files := proof()
	files[pullsFile] = "[]"
	if code, out, errs := ask(files); code != 1 || out != "" || !strings.Contains(errs, "no tested tree of a pull request") {
		t.Errorf("a direct push: exit %d, %q %q", code, out, errs)
	}
}
