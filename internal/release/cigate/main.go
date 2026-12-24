// Command cigate decides whether a commit may be tagged or published: every
// required CI check run on that commit must have completed with conclusion
// success. A check that is missing, still queued or running, or concluded
// anything else is a refusal, so nothing is released from a commit CI has not
// passed (REL-015).
//
//	gh api --paginate --slurp "repos/OWNER/REPO/actions/runs?head_sha=SHA&per_page=100" > runs.json
//	gh api --paginate --slurp "repos/OWNER/REPO/commits/SHA/check-runs?per_page=100" |
//	    go run ./internal/release/cigate -sha SHA -repo OWNER/REPO \
//	        -workflow .github/workflows/ci.yml -workflow-runs runs.json \
//	        -require "CI passed"
//
// stdin holds the GitHub check-runs answer, -workflow-runs the workflow-runs
// answer for the same sha: each one page object, or the array of pages that
// gh api --paginate --slurp prints.
//
// Only a check run that GitHub Actions created (app slug github-actions) in
// the check suite of a trusted run counts: a run of -workflow on this sha,
// started by a push (event push) to main or a hotfix/* branch of -repo itself,
// or, with -tree DIR, a pull-request run of the head whose tree is the very
// tree of the commit (tree.go): the same tree is tested once. Any app or
// workflow that holds checks: write can create a check run with any name and
// conclusion, and a pull-request run executes the workflow file of the pull
// request's merge, which its author controls (for the same tree it is main's
// own); so a same-named run from anywhere else is never evidence. When a name
// ran more than once (a re-run), any run still in progress refuses and
// otherwise the newest completed run decides.
//
// With -compare DIR it prints the two commits of the comparison the proof
// needs, PARENT...HEAD, from the first two answers in DIR, and nothing else.
//
// Exit 0 when every required check passed, 1 on a refusal, 2 on a usage error
// or an answer that cannot be read (never a pass).
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

// actionsApp is the slug of the GitHub App behind every check run a workflow
// job creates.
const actionsApp = "github-actions"

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

type checkRun struct {
	Name        string     `json:"name"`
	HeadSHA     string     `json:"head_sha"`
	Status      string     `json:"status"`
	Conclusion  string     `json:"conclusion"`
	CompletedAt *time.Time `json:"completed_at"`
	App         struct {
		Slug string `json:"slug"`
	} `json:"app"`
	CheckSuite struct {
		ID int64 `json:"id"`
	} `json:"check_suite"`
}

type workflowRun struct {
	CheckSuiteID   int64  `json:"check_suite_id"`
	Path           string `json:"path"`
	HeadSHA        string `json:"head_sha"`
	Event          string `json:"event"`
	HeadBranch     string `json:"head_branch"`
	HeadRepository struct {
		FullName string `json:"full_name"`
	} `json:"head_repository"`
}

// trust names the workflow runs whose check suites may carry the checks.
type trust struct {
	sha, repo, workflow string
	sameTree            bool // sha is the head whose tree the commit has
}

// accepts: a run of the workflow on the sha, started by a push to main or a
// hotfix/* branch of the repository itself; of the head with the commit's own
// tree, its pull-request run.
func (t trust) accepts(r workflowRun) bool {
	if r.Path != t.workflow || r.HeadSHA != t.sha || r.HeadRepository.FullName != t.repo {
		return false
	}
	if t.sameTree {
		return r.Event == "pull_request"
	}
	return r.Event == "push" && (r.HeadBranch == "main" || strings.HasPrefix(r.HeadBranch, "hotfix/"))
}

// page is one page of a GitHub listing: check runs or workflow runs.
type page struct {
	TotalCount   *int          `json:"total_count"`
	CheckRuns    []checkRun    `json:"check_runs"`
	WorkflowRuns []workflowRun `json:"workflow_runs"`
}

type names []string

func (n *names) String() string     { return strings.Join(*n, ", ") }
func (n *names) Set(v string) error { *n = append(*n, v); return nil }

var fullSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("cigate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	sha := fs.String("sha", "", "the full commit sha the check runs must belong to")
	repo := fs.String("repo", "", "the repository (owner/name) whose pushes may carry the checks")
	workflow := fs.String("workflow", "", "the workflow file whose runs may carry the checks (.github/workflows/ci.yml)")
	runsFile := fs.String("workflow-runs", "", "file holding the workflow-runs answer for -sha")
	tree := fs.String("tree", "", "directory holding the proof that a pull request's head has the commit's tree; its run then carries the checks")
	compare := fs.String("compare", "", "print PARENT...HEAD of the pull request the commit merged, from the answers in this directory, and exit")
	var required names
	fs.Var(&required, "require", "a check run name that must have passed (repeatable)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *compare != "" && fullSHA.MatchString(*sha) && strings.Contains(*repo, "/") {
		return printComparison(*compare, *sha, *repo, stdout, stderr)
	}
	if !fullSHA.MatchString(*sha) || !strings.Contains(*repo, "/") || *workflow == "" || *runsFile == "" || len(required) == 0 || fs.NArg() != 0 {
		fmt.Fprintln(stderr, "cigate: -sha <40 hex>, -repo OWNER/NAME, -workflow PATH, -workflow-runs FILE and at least one -require NAME are required")
		return 2
	}
	by := trust{sha: *sha, repo: *repo, workflow: *workflow}
	if *tree != "" {
		head, err := sameTree(*tree, *sha, *repo)
		if err != nil {
			fmt.Fprintf(stderr, "REFUSED %s: %v\n", (*sha)[:12], err)
			return 1
		}
		by.sha, by.sameTree = head, true
	}
	suites, err := readSuites(*runsFile, by)
	if err != nil {
		fmt.Fprintln(stderr, "cigate:", err)
		return 2
	}
	pages, err := readPages(stdin, "check runs", func(p page) int { return len(p.CheckRuns) })
	if err != nil {
		fmt.Fprintln(stderr, "cigate:", err)
		return 2
	}
	var checks []checkRun
	for _, p := range pages {
		checks = append(checks, p.CheckRuns...)
	}
	refusals := judge(checks, suites, by.sha, *workflow, required)
	if len(refusals) > 0 {
		for _, r := range refusals {
			fmt.Fprintf(stderr, "REFUSED %s: %s\n", (*sha)[:12], r)
		}
		return 1
	}
	fmt.Fprintf(stdout, "cigate: %s passed %s in %s\n", (*sha)[:12], required.String(), *workflow)
	if by.sameTree {
		fmt.Fprintf(stdout, "cigate: the run is the pull request's, whose head %s has the same tree\n", by.sha[:12])
	}
	return 0
}

// printComparison prints PARENT...HEAD for the proof in dir.
func printComparison(dir, sha, repo string, stdout, stderr io.Writer) int {
	parent, head, err := parentAndHead(dir, sha, repo)
	if err != nil {
		fmt.Fprintf(stderr, "cigate: %s has no tested tree of a pull request: %v\n", sha[:12], err)
		return 1
	}
	fmt.Fprintf(stdout, "%s...%s\n", parent, head)
	return 0
}

// readSuites returns the check suites of the runs t accepts.
func readSuites(path string, t trust) (map[int64]bool, error) {
	data, err := os.ReadFile(path) // #nosec G304 -- a path the caller names
	if err != nil {
		return nil, fmt.Errorf("reading the workflow runs: %w", err)
	}
	pages, err := readPages(bytes.NewReader(data), "workflow runs", func(p page) int { return len(p.WorkflowRuns) })
	if err != nil {
		return nil, err
	}
	suites := map[int64]bool{}
	for _, p := range pages {
		for _, r := range p.WorkflowRuns {
			if t.accepts(r) {
				suites[r.CheckSuiteID] = true
			}
		}
	}
	return suites, nil
}

// readPages accepts one page or an array of pages and refuses a truncated
// listing: fewer items (counted by count) than the answer's own total_count.
func readPages(r io.Reader, what string, count func(page) int) ([]page, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("reading the %s: %w", what, err)
	}
	var pages []page
	if err := json.Unmarshal(data, &pages); err != nil {
		var one page
		if err := json.Unmarshal(data, &one); err != nil {
			return nil, fmt.Errorf("the %s answer is not JSON: %w", what, err)
		}
		pages = []page{one}
	}
	if len(pages) == 0 || pages[0].TotalCount == nil {
		return nil, fmt.Errorf("the %s answer carries no total_count; it is not a %s listing", what, what)
	}
	n := 0
	for _, p := range pages {
		n += count(p)
	}
	if n < *pages[0].TotalCount {
		return nil, fmt.Errorf("the listing holds %d of %d %s; a truncated listing is not evidence", n, *pages[0].TotalCount, what)
	}
	return pages, nil
}

func judge(checks []checkRun, suites map[int64]bool, sha, workflow string, required []string) []string {
	var refusals []string
	for _, name := range required {
		var mine []checkRun
		foreign := 0
		for _, c := range checks {
			if c.Name != name || c.HeadSHA != sha {
				continue
			}
			if c.App.Slug == actionsApp && suites[c.CheckSuite.ID] {
				mine = append(mine, c)
			} else {
				foreign++
			}
		}
		if r := verdict(name, mine, foreign, workflow); r != "" {
			refusals = append(refusals, r)
		}
	}
	return refusals
}

// verdict judges the trusted runs of one required name; "" is a pass.
func verdict(name string, mine []checkRun, foreign int, workflow string) string {
	if len(mine) == 0 && foreign > 0 {
		return fmt.Sprintf("%q has not run in %s on this commit; %d same-named run(s) from another app, workflow or event are not evidence", name, workflow, foreign)
	}
	if len(mine) == 0 {
		return fmt.Sprintf("%q has not run on this commit", name)
	}
	if slices.ContainsFunc(mine, func(r checkRun) bool { return r.Status != "completed" || r.CompletedAt == nil }) {
		return fmt.Sprintf("%q is still %s; wait for it to complete", name, pending(mine))
	}
	newest := slices.MaxFunc(mine, func(a, b checkRun) int { return a.CompletedAt.Compare(*b.CompletedAt) })
	if newest.Conclusion != "success" {
		return fmt.Sprintf("%q concluded %q", name, newest.Conclusion)
	}
	return ""
}

func pending(runs []checkRun) string {
	for _, r := range runs {
		if r.Status != "completed" {
			return r.Status
		}
	}
	return "without a completion time"
}
