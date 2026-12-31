package conformance_test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

type gatedStep struct {
	Uses string            `yaml:"uses"`
	Run  string            `yaml:"run"`
	With map[string]string `yaml:"with"`
}

type gatedJob struct {
	Name        string            `yaml:"name"`
	Uses        string            `yaml:"uses"`
	If          string            `yaml:"if"`
	Needs       any               `yaml:"needs"`
	Permissions map[string]string `yaml:"permissions"`
	Steps       []gatedStep       `yaml:"steps"`
}

type gatedWorkflow struct {
	On   map[string]any      `yaml:"on"`
	Jobs map[string]gatedJob `yaml:"jobs"`
}

// lastJobs are the jobs a commit must have passed before a tag or an image
// exists for it (REL-015), by the workflow each closes: the tests, the coverage
// gate, the image checks, the vulnerability scan and the linters (ci.yml). The
// gate script names each, and each needs every other job of its workflow. What
// takes long runs at night, and the same step asks for it (gateSteps).
var lastJobs = map[string]string{
	"ci.yml": "CI passed",
}

// gateSteps is what a publishing job runs first: CI passed on the commit, and
// no night of its checkout found a fault that is still open (scripts/night.sh clear).
const gateSteps = "scripts/ci-gate.sh \"$SHA\"\nscripts/night.sh clear\n"

// gateRule: in workflow file, job runs scripts/ci-gate.sh and asks for the
// nights before the first
// step that matches publishes (a tag push, an image push, a signature).
type gateRule struct{ file, job, publishes string }

var gateRules = []gateRule{
	{"release-please.yml", "tag", "git push origin"},
	{"release.yml", "publish", "docker/build-push-action"},
	{"release.yml", "publish", "cosign sign"},
}

// gateGrants: the jobs that run the gate can read check runs, workflow runs
// and pull requests.
var gateGrants = [][2]string{
	{"main.yml", "tree"},
	{"release-please.yml", "tag"},
	{"release.yml", "publish"},
}

// The conditions a workflow_run job must carry: CI succeeded, and the run
// came from this repository, not a fork's branch named main.
const (
	ciSucceeded = "github.event.workflow_run.conclusion == 'success'"
	sameRepo    = "github.event.workflow_run.head_repository.full_name == github.repository"
)

// The strings the shell rules look for.
const (
	onMain        = `git merge-base --is-ancestor "$TAG^{commit}" origin/main`
	hotfixRules   = `gh api "repos/$GH_REPO/rules/branches/$on"`
	hotfixNeeds   = `for rule in pull_request non_fast_forward; do`
	hotfixReviews = `(( reviews >= 1 )) || {`
	reviewCount   = `select(.type == "pull_request") | .parameters.required_approving_review_count // 0] | max // 0`
	gateRepo      = `-repo "$GH_REPO"`
	minorGuard    = `if [[ $HIGHEST_IN_MINOR == true ]]; then echo "$IMAGE:$MINOR"; fi`
	confirmedTag  = `[[ $TAG =~ ^v([0-9]+)\.([0-9]+)\.([0-9]+)$ ]] || {`
	versionFile   = `[[ $(tr -d '[:space:]' < version.txt) == "${TAG#v}" ]] || {`
	releaseCommit = `[[ $(git rev-list -1 "$TAG" -- version.txt) == "$(git rev-parse "$TAG^{commit}")" ]] || {`
	releaseTags   = "v[0-9]+.[0-9]+.[0-9]+"
	builtinToken  = "token: ${{ secrets.GITHUB_TOKEN }}"
	approveScript = "approve-release-runs.sh"
	approveStep   = `scripts/approve-release-runs.sh "$branch"`
	approveRun    = `gh api -X POST "repos/$GH_REPO/actions/runs/$id/approve"`
	approveWait   = "${APPROVE_WAIT_S:-600}"
	dispatchRun   = `gh workflow run release.yml --ref main -f tag="$TAG"`
	pullRequestIf = "always() && needs.release.result == 'success' && (needs.tag.result == 'success' || needs.tag.result == 'skipped')"
	approveIf     = "always() && needs.pull-request.result == 'success' && needs.pull-request.outputs.pr != ''"
	rpAction      = "googleapis/release-please-action@"
	publishedRef  = `gh api "repos/$GH_REPO/releases/tags/$TAG"`
	imageExists   = `docker buildx imagetools inspect "$IMAGE:$VERSION"`
	notesOnce     = `if grep -q '^## Container image$' /tmp/notes.md; then`
)

// releaseGateFindings (REL-015): nothing is tagged or pushed for a commit CI
// has not passed, and nothing is built from code this repository's main did
// not hold. Every publishing job runs scripts/ci-gate.sh before it
// publishes, the gate requires the last job of ci.yml, which needs every other
// job of it, and a green night of every night workflow, the
// release pull request follows a successful CI run of this repository
// instead of a bare push and never checks out a ref the event names, a
// release tag must lie on main or a ruleset-protected hotfix branch before it
// is signed, and :X.Y moves only for the newest patch of its minor. An image
// exists for a confirmed release only: release.yml is the one workflow that
// pushes or signs one, it starts on a vX.Y.Z tag alone, and before it builds
// it refuses a tag with a suffix and a tag that differs from version.txt.
// release-please.yml runs on the built-in GITHUB_TOKEN alone, holds no
// publishing grant, dispatches release.yml for the tag it pushed, opens the
// next release pull request only after that, and approves its CI and
// Security runs.
func releaseGateFindings(files map[string][]byte, gateScript string) []string {
	parsed := map[string]gatedWorkflow{}
	for name, src := range files {
		if !strings.HasSuffix(name, ".yml") {
			continue
		}
		var w gatedWorkflow
		if err := yaml.Unmarshal(src, &w); err != nil {
			return []string{name + " does not parse: " + err.Error()}
		}
		parsed[name] = w
	}
	out := gateScriptFindings(parsed, gateScript)
	out = append(out, lastJobFindings(parsed)...)
	out = append(out, ciPushFindings(parsed["main.yml"])...)
	out = append(out, gateOrderFindings(parsed)...)
	out = append(out, gateGrantFindings(parsed)...)
	out = append(out, workflowRunFindings("release-please.yml", parsed["release-please.yml"])...)
	out = append(out, shellRuleFindings(files)...)
	out = append(out, releasePleaseFindings(files, parsed["release-please.yml"])...)
	out = append(out, confirmedReleaseFindings(files, parsed["release.yml"])...)
	slices.Sort(out)
	return out
}

// gateScriptFindings: the gate requires the last job of each workflow, and for
// a tree tested on main the same job under the name main.yml's call gives it.
func gateScriptFindings(parsed map[string]gatedWorkflow, gateScript string) []string {
	var out []string
	if !strings.Contains(gateScript, gateRepo) {
		out = append(out, "ci-gate.sh does not name the repository whose pushes may carry the checks")
	}
	for file, name := range lastJobs {
		if !strings.Contains(gateScript, `workflow=.github/workflows/`+file+` require="`+name+`"`) {
			out = append(out, "ci-gate.sh does not require "+name+" of "+file)
		}
	}
	call := parsed["main.yml"].Jobs["ci"]
	if call.Uses != "./.github/workflows/ci.yml" || !strings.Contains(gateScript, `-require "`+call.Name+` / `+lastJobs["ci.yml"]+`"`) || !strings.Contains(gateScript, "-workflow .github/workflows/main.yml") {
		out = append(out, "ci-gate.sh does not require the last job of ci.yml as main.yml calls it")
	}
	return out
}

// lastJobFindings: the last job of a workflow needs every other job of it, so
// one that failed, was cancelled or was skipped fails it (the guard it starts
// with, TestNoRequiredCheckCanBeSkipped), and a job added later cannot be
// forgotten.
func lastJobFindings(parsed map[string]gatedWorkflow) []string {
	var out []string
	for file, name := range lastJobs {
		found := false
		for id, j := range parsed[file].Jobs {
			if j.Name != name {
				continue
			}
			found = true
			for other := range parsed[file].Jobs {
				if other != id && !slices.Contains(needs(j.Needs), other) {
					out = append(out, file+": "+name+" does not need the job "+other)
				}
			}
			if j.If != "always()" || len(j.Steps) == 0 || j.Steps[0].Run != proposalGuard {
				out = append(out, file+": "+name+" can pass or be skipped although a job it needs did not pass")
			}
		}
		if !found {
			out = append(out, file+" has no job "+name)
		}
	}
	return out
}

// ciPushFindings: main.yml runs on pushes to named branches and never on a
// pushed tag. cigate trusts a push run whose head_branch is main or starts
// with hotfix/, and a tag push reports the tag's name there, so a tag named
// hotfix/x must never start a run.
func ciPushFindings(ci gatedWorkflow) []string {
	push, ok := ci.On["push"].(map[string]any)
	if !ok || push["branches"] == nil {
		return []string{"main.yml's push trigger does not name its branches, so a pushed tag runs CI"}
	}
	var out []string
	for _, k := range []string{"tags", "tags-ignore"} {
		if _, has := push[k]; has {
			out = append(out, "main.yml's push trigger carries "+k+", so a tag named hotfix/x could pass as a hotfix branch run")
		}
	}
	return out
}

// gateOrderFindings: each gated job runs the gate before it publishes.
func gateOrderFindings(parsed map[string]gatedWorkflow) []string {
	var out []string
	for _, r := range gateRules {
		steps := parsed[r.file].Jobs[r.job].Steps
		gate := slices.IndexFunc(steps, func(s gatedStep) bool {
			return s.Run == gateSteps
		})
		pub := slices.IndexFunc(steps, func(s gatedStep) bool { return strings.Contains(s.Uses+"\n"+s.Run, r.publishes) })
		switch {
		case pub < 0:
			out = append(out, r.file+" job "+r.job+" no longer has a step with "+r.publishes)
		case gate < 0 || gate > pub:
			out = append(out, r.file+" job "+r.job+" reaches "+r.publishes+" without scripts/ci-gate.sh and scripts/night.sh clear before it")
		}
	}
	return out
}

// gateGrantFindings: the gate's token can read what the gate asks for
// (a write grant reads too).
func gateGrantFindings(parsed map[string]gatedWorkflow) []string {
	var out []string
	for _, g := range gateGrants {
		perms := parsed[g[0]].Jobs[g[1]].Permissions
		for _, scope := range []string{"checks", "actions", "pull-requests"} {
			if perms[scope] != "read" && perms[scope] != "write" {
				out = append(out, fmt.Sprintf("%s job %s does not grant %s: read, which the gate needs", g[0], g[1], scope))
			}
		}
	}
	return out
}

// guarded: the job's own condition requires a successful CI run of this
// repository.
func guarded(j gatedJob) bool {
	return strings.Contains(j.If, ciSucceeded) && strings.Contains(j.If, sameRepo)
}

// statusCheck: a condition that runs the job whatever its needs did.
var statusCheck = regexp.MustCompile(`\b(always|failure|cancelled)\(\)`)

// guardedJob: the job requires a successful CI run of this repository, by its
// own condition or through a job it needs, however far back. A job whose
// condition calls always() (or failure(), cancelled()) runs whatever its needs
// did, so it is guarded through a need only when it requires that need's
// success itself and does not also accept it skipped (a need skipped by the
// guard is skipped too).
func guardedJob(w gatedWorkflow, id string, path map[string]bool) bool {
	j, ok := w.Jobs[id]
	if !ok || path[id] {
		return false
	}
	if guarded(j) {
		return true
	}
	path[id] = true
	defer delete(path, id)
	return slices.ContainsFunc(needs(j.Needs), func(n string) bool {
		ok := !statusCheck.MatchString(j.If) || strings.Contains(j.If, "needs."+n+".result == 'success'") && !strings.Contains(j.If, "needs."+n+".result == 'skipped'")
		return ok && guardedJob(w, n, path)
	})
}

// workflowRunFindings: the workflow starts on a completed CI run, not a
// push; every job is guarded (guardedJob); and no checkout takes a ref from
// the event.
func workflowRunFindings(name string, w gatedWorkflow) []string {
	var out []string
	if _, onPush := w.On["push"]; onPush || w.On["workflow_run"] == nil {
		out = append(out, name+" must follow a completed CI run (workflow_run), not a push")
	}
	for id, j := range w.Jobs {
		if !guardedJob(w, id, map[string]bool{}) {
			out = append(out, name+" job "+id+" does not require a successful CI run of this repository")
		}
		for _, s := range j.Steps {
			if strings.HasPrefix(s.Uses, "actions/checkout@") && strings.Contains(s.With["ref"], "github.event") {
				out = append(out, name+" job "+id+" checks out a ref taken from the event")
			}
		}
	}
	return out
}

// shellRuleFindings: the rules written as shell inside the workflows.
func shellRuleFindings(files map[string][]byte) []string {
	var out []string
	rel := string(files["release.yml"])
	sign := strings.Index(rel, "cosign sign")
	before := func(s string) bool { i := strings.Index(rel, s); return i >= 0 && i < sign }
	if !before(onMain) {
		out = append(out, "release.yml signs without first checking that the tag lies on main")
	}
	if !before(hotfixRules) || !before(hotfixNeeds) {
		out = append(out, "release.yml signs a hotfix tag without checking that the hotfix ruleset protects its branch")
	}
	if !before(reviewCount) || !before(hotfixReviews) {
		out = append(out, "release.yml signs a hotfix tag without requiring at least one approving review")
	}
	build := strings.Index(rel, "docker/build-push-action")
	beforeBuild := func(s string) bool { i := strings.Index(rel, s); return i >= 0 && i < build }
	if !beforeBuild(publishedRef) {
		out = append(out, "release.yml rebuilds a release without first checking that it is not published")
	}
	if !beforeBuild(imageExists) {
		out = append(out, "release.yml rebuilds a release without first checking that :X.Y.Z does not exist")
	}
	if notes := strings.Index(rel, "--json body --jq .body > /tmp/notes.md"); notes < 0 || !strings.Contains(rel[notes:], notesOnce) {
		out = append(out, "release.yml appends the image section to notes that may already carry it")
	}
	if !strings.Contains(rel, minorGuard) {
		out = append(out, "release.yml moves :X.Y without the highest-in-minor guard")
	}
	return out
}

// publishingGrants are the scopes only release.yml may hold: the image push,
// the keyless signature and the attestations, the Pages deploy and SARIF
// uploads.
var publishingGrants = []string{"packages", "id-token", "attestations", "pages", "security-events"}

var secretRef = regexp.MustCompile(`secrets\.([A-Za-z0-9_]+)`)

// stepIndex: the first step of the job that matches, or -1.
func stepIndex(j gatedJob, match func(gatedStep) bool) int {
	return slices.IndexFunc(j.Steps, match)
}

// releasePleaseFindings: the jobs of release-please.yml, each one step of the
// release. release writes the draft release and opens no pull request; tag
// runs the gate, pushes the tag and then dispatches release.yml for it;
// pull-request opens the next release pull request after tag (or when no
// release was cut), never after a failed tag; approve approves CI and
// Security on it. The built-in GITHUB_TOKEN is the only credential, and no
// job holds a publishing grant or calls another workflow: release.yml runs
// on its own.
func releasePleaseFindings(files map[string][]byte, w gatedWorkflow) []string {
	var out []string
	rp := string(files["release-please.yml"])
	for _, m := range secretRef.FindAllStringSubmatch(rp, -1) {
		if m[1] != "GITHUB_TOKEN" {
			out = append(out, "release-please.yml does not run with the built-in GITHUB_TOKEN alone (secrets."+m[1]+")")
		}
	}
	skip := map[string]string{"release": "skip-github-pull-request", "pull-request": "skip-github-release"}
	for _, id := range []string{"release", "pull-request"} {
		j := w.Jobs[id]
		i := stepIndex(j, func(s gatedStep) bool { return strings.HasPrefix(s.Uses, rpAction) })
		switch {
		case i < 0:
			out = append(out, "release-please.yml job "+id+" does not run release-please")
		case j.Steps[i].With["token"] != "${{ secrets.GITHUB_TOKEN }}":
			out = append(out, "release-please.yml job "+id+" does not run with the built-in GITHUB_TOKEN alone")
		case j.Steps[i].With[skip[id]] != "true":
			out = append(out, "release-please.yml job "+id+" does not set "+skip[id]+": true, so it does the other job's step")
		}
	}
	for id, j := range w.Jobs {
		for _, scope := range publishingGrants {
			if j.Permissions[scope] == "write" {
				out = append(out, "release-please.yml job "+id+" holds a publishing grant ("+scope+": write); only release.yml publishes")
			}
		}
	}
	if strings.Contains(rp, "uses: ./.github/workflows/") {
		out = append(out, "release-please.yml calls a workflow; release.yml runs on its own, dispatched by the tag job")
	}
	tag := w.Jobs["tag"]
	push := stepIndex(tag, func(s gatedStep) bool { return strings.Contains(s.Run, "git push origin") })
	dispatch := stepIndex(tag, func(s gatedStep) bool { return strings.Contains(s.Run, dispatchRun) })
	if dispatch < 0 || dispatch < push {
		out = append(out, "release-please.yml job tag does not dispatch release.yml for the tag after pushing it")
	}
	if tag.Permissions["actions"] != "write" {
		out = append(out, "release-please.yml job tag does not grant actions: write, which the dispatch needs")
	}
	pr := w.Jobs["pull-request"]
	if n := needs(pr.Needs); !slices.Contains(n, "release") || !slices.Contains(n, "tag") || pr.If != pullRequestIf {
		out = append(out, "release-please.yml job pull-request does not run after the tag job (needs [release, tag], not after a failed tag)")
	}
	approve := string(files[approveScript])
	ap := w.Jobs["approve"]
	step := stepIndex(ap, func(s gatedStep) bool { return strings.Contains(s.Run, approveStep) })
	if ap.If != approveIf {
		out = append(out, "release-please.yml job approve does not run after a skipped tag job")
	}
	if step < 0 || !slices.Contains(needs(ap.Needs), "pull-request") || ap.Permissions["actions"] != "write" || !strings.Contains(approve, approveRun) || !strings.Contains(approve, "for wf in CI Security; do") {
		out = append(out, "release-please.yml does not approve CI and Security on the release pull request")
	}
	// The approval script is in the repository, so the job checks it out first.
	if co := stepIndex(ap, func(s gatedStep) bool { return strings.HasPrefix(s.Uses, "actions/checkout@") }); co < 0 || co > step {
		out = append(out, "release-please.yml runs the approval script without checking the repository out first")
	}
	if !strings.Contains(approve, approveWait) {
		out = append(out, "approve-release-runs.sh does not wait "+approveWait+" seconds by default")
	}
	return out
}

// imagePushers are the texts that publish or sign an image, or that grant or
// obtain what publishing needs (a registry login, packages: write). Only
// release.yml may carry them.
var imagePushers = []string{
	"push: true", "push=true", "--push", "type=registry", "docker push", "docker login", "docker/login-action", "packages: write",
	"cosign sign", "imagetools create", "oras push", "crane push", "crane copy",
}

// confirmedReleaseFindings: images are published for confirmed releases only.
// No workflow but release.yml pushes or signs an image (there is no main-line
// image), release.yml starts on a pushed vX.Y.Z tag or a dispatch that names
// the tag, never as a called workflow, and it refuses a tag with a suffix (a
// release candidate) and a tag that differs from version.txt before anything
// is built.
func confirmedReleaseFindings(files map[string][]byte, rel gatedWorkflow) []string {
	var out []string
	for name, src := range files {
		if name == "release.yml" || !strings.HasSuffix(name, ".yml") && !strings.HasSuffix(name, ".yaml") {
			continue
		}
		text := string(src)
		for _, p := range imagePushers {
			if strings.Contains(text, p) {
				out = append(out, name+" publishes an image ("+p+"); only release.yml publishes, for a confirmed release")
			}
		}
	}
	push, _ := rel.On["push"].(map[string]any)
	tags, _ := push["tags"].([]any)
	if len(tags) != 1 || tags[0] != releaseTags {
		out = append(out, fmt.Sprintf("release.yml starts on tags %v, not on %s alone", tags, releaseTags))
	}
	var triggers []string
	for k := range rel.On {
		triggers = append(triggers, k)
	}
	slices.Sort(triggers)
	if !slices.Equal(triggers, []string{"push", "workflow_dispatch"}) {
		out = append(out, fmt.Sprintf("release.yml runs on %v, not on a pushed tag and a dispatch alone", triggers))
	}
	dispatch, _ := rel.On["workflow_dispatch"].(map[string]any)
	inputs, _ := dispatch["inputs"].(map[string]any)
	if tag, _ := inputs["tag"].(map[string]any); tag["required"] != true {
		out = append(out, "release.yml's dispatch does not require the input tag")
	}
	src := string(files["release.yml"])
	build := strings.Index(src, "docker/build-push-action")
	for rule, text := range map[string]string{
		"a tag with a suffix":                  confirmedTag,
		"a tag that differs from version.txt":  versionFile,
		"a tag that is not the release commit": releaseCommit,
	} {
		if i := strings.Index(src, text); i < 0 || i > build {
			out = append(out, "release.yml builds without first refusing "+rule)
		}
	}
	return out
}

func TestReleaseGateIsWired(t *testing.T) {
	req.Covers(t, "REL-015")
	files := readWorkflows(t)
	script, err := os.ReadFile(filepath.Join(root, "scripts", "ci-gate.sh"))
	if err != nil {
		t.Fatal(err)
	}
	approve, err := os.ReadFile(filepath.Join(root, "scripts", approveScript))
	if err != nil {
		t.Fatal(err)
	}
	files[approveScript] = approve
	if f := releaseGateFindings(files, string(script)); len(f) > 0 {
		t.Fatal(strings.Join(f, "; "))
	}
	plant := func(file, from, to string) map[string][]byte {
		m := map[string][]byte{}
		for k, v := range files {
			m[k] = v
		}
		bad := strings.Replace(string(m[file]), from, to, 1)
		if bad == string(m[file]) {
			t.Fatalf("plant in %s changed nothing: %q", file, from)
		}
		m[file] = []byte(bad)
		return m
	}
	gateStep := "          scripts/ci-gate.sh \"$SHA\"\n          scripts/night.sh clear\n"
	// The gate moved after the push: the release runs it once the image is
	// already published.
	late := plant("release.yml", gateStep, "          echo skipped\n")
	late["release.yml"] = []byte(strings.Replace(string(late["release.yml"]), "        run: cosign sign --yes \"$IMAGE@$DIGEST\"\n", "        run: |\n"+gateStep+"          cosign sign --yes \"$IMAGE@$DIGEST\"\n", 1))
	// A main-line image workflow comes back.
	edge := map[string][]byte{}
	for k, v := range files {
		edge[k] = v
	}
	edge["image.yml"] = []byte("on:\n  push:\n    branches: [main]\njobs:\n  publish:\n    steps:\n      - uses: docker/build-push-action@x\n        with:\n          push: true\n")
	// extra adds a workflow that tries to publish some other way.
	extra := func(name, steps string) map[string][]byte {
		m := map[string][]byte{}
		for k, v := range files {
			m[k] = v
		}
		m[name] = []byte("on:\n  push:\n    branches: [main]\njobs:\n  publish:\n    runs-on: ubuntu-24.04\n    steps:\n" + steps)
		return m
	}
	const pushBranches = "    branches: [main, \"hotfix/**\"]\n"
	s := string(script)
	for want, c := range map[string]struct {
		files  map[string][]byte
		script string
	}{
		"release-please.yml job tag reaches git push origin without":                                                                                           {plant("release-please.yml", gateStep, "          echo skipped\n"), s},
		"release.yml job publish reaches docker/build-push-action without":                                                                                     {plant("release.yml", gateStep, "          echo skipped\n"), s},
		"release-please.yml must follow a completed CI run":                                                                                                    {plant("release-please.yml", "  workflow_run:\n    workflows: [Main]\n    types: [completed]\n    branches: [main]\n", ""), s},
		"release-please.yml job release does not require":                                                                                                      {plant("release-please.yml", "(github.event.workflow_run.conclusion == 'success' && ", "("), s},
		"release-please.yml job release does not require a successful CI run of this":                                                                          {plant("release-please.yml", " && "+sameRepo, ""), s},
		"release-please.yml job tag does not require":                                                                                                          {plant("release-please.yml", "    needs: release\n", "    needs: [other]\n"), s},
		"release-please.yml job pull-request does not require":                                                                                                 {plant("release-please.yml", "always() && needs.release.result == 'success' && ", "always() && "), s},
		"release-please.yml job tag does not grant checks: read":                                                                                               {plant("release-please.yml", "      checks: read\n      actions: write # the gate", "      actions: write # the gate"), s},
		"release-please.yml job tag does not grant actions: read":                                                                                              {plant("release-please.yml", "      actions: write # the gate", "      actions: none # the gate"), s},
		"release-please.yml publishes an image (packages: write)":                                                                                              {plant("release-please.yml", "      pull-requests: write\n    outputs:\n      created:", "      pull-requests: write\n      packages: write\n    outputs:\n      created:"), s},
		"release-please.yml job approve holds a publishing grant (id-token: write)":                                                                            {plant("release-please.yml", "      contents: read\n      actions: write # approves", "      contents: read\n      id-token: write\n      actions: write # approves"), s},
		"release-please.yml job tag holds a publishing grant (attestations: write)":                                                                            {plant("release-please.yml", "      checks: read\n      actions: write # the gate", "      checks: read\n      attestations: write\n      actions: write # the gate"), s},
		"release-please.yml calls a workflow":                                                                                                                  {plant("release-please.yml", "\n  approve:\n", "\n  release-yml:\n    needs: tag\n    uses: ./.github/workflows/release.yml\n\n  approve:\n"), s},
		"does not run with the built-in GITHUB_TOKEN alone (other token)":                                                                                      {plant("release-please.yml", builtinToken, "token: ${{ secrets.RELEASE_PLEASE_TOKEN }}"), s},
		"does not run with the built-in GITHUB_TOKEN alone (fallback)":                                                                                         {plant("release-please.yml", builtinToken, "token: ${{ secrets.RELEASE_PLEASE_TOKEN || secrets.GITHUB_TOKEN }}"), s},
		"release-please.yml job pull-request does not run with the built-in GITHUB_TOKEN alone":                                                                {plant("release-please.yml", builtinToken+"\n          config-file: release-please-config.json\n          manifest-file: .release-please-manifest.json\n          skip-github-release: true", "token: ${{ steps.app.outputs.token }}\n          skip-github-release: true"), s},
		"does not run with the built-in GITHUB_TOKEN alone (app token)":                                                                                        {plant("release-please.yml", "    steps:\n      - id: rp\n", "    steps:\n      - uses: actions/create-github-app-token@x\n        with:\n          private-key: ${{ secrets.APP_PRIVATE_KEY }}\n      - id: rp\n"), s},
		"release-please.yml job release does not run release-please":                                                                                           {plant("release-please.yml", "      - id: rp\n        uses: "+rpAction, "      - id: rp\n        uses: other/action@"), s},
		"release-please.yml job release does not set skip-github-pull-request":                                                                                 {plant("release-please.yml", "          skip-github-pull-request: true\n", ""), s},
		"release-please.yml job pull-request does not set skip-github-release":                                                                                 {plant("release-please.yml", "          skip-github-release: true\n", ""), s},
		"release-please.yml job tag does not dispatch release.yml for the tag after pushing it (no tag)":                                                       {plant("release-please.yml", dispatchRun, "gh workflow run release.yml --ref main"), s},
		"release-please.yml job tag does not dispatch release.yml for the tag after pushing it (no step)":                                                      {plant("release-please.yml", "          "+dispatchRun, "          echo"), s},
		"release-please.yml job tag does not dispatch release.yml for the tag after pushing it (before)":                                                       {plant("release-please.yml", "      - name: Create and push the annotated tag\n", "      - name: Too early\n        run: "+dispatchRun+"\n      - name: Create and push the annotated tag\n"), s},
		"release-please.yml job tag does not grant actions: write, which the dispatch needs":                                                                   {plant("release-please.yml", "      actions: write # the gate", "      actions: read # the gate"), s},
		"release-please.yml job pull-request does not run after the tag job (needs)":                                                                           {plant("release-please.yml", "    needs: [release, tag]\n", "    needs: [release]\n"), s},
		"release-please.yml job pull-request does not run after the tag job (skipped tag refused)":                                                             {plant("release-please.yml", pullRequestIf, "always() && needs.release.result == 'success' && needs.tag.result == 'success'"), s},
		"release-please.yml job pull-request does not run after the tag job (after a failed tag)":                                                              {plant("release-please.yml", "(needs.tag.result == 'success' || needs.tag.result == 'skipped')", "needs.tag.result != 'cancelled'"), s},
		"runs the approval script without checking the repository out first":                                                                                   {plant("release-please.yml", "      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1\n        with:\n          persist-credentials: false\n      - name: Approve", "      - name: Approve"), s},
		"release-please.yml job approve does not run after a skipped tag job":                                                                                  {plant("release-please.yml", approveIf, "needs.pull-request.outputs.pr != ''"), s},
		"does not approve CI and Security on the release pull request (no grant)":                                                                              {plant("release-please.yml", "      actions: write # approves", "      actions: read # approves"), s},
		"does not approve CI and Security on the release pull request (no need)":                                                                               {plant("release-please.yml", "    needs: pull-request\n", "    needs: [release]\n"), s},
		"approve-release-runs.sh does not wait":                                                                                                                {plant(approveScript, approveWait, "${APPROVE_WAIT_S:-180}"), s},
		"release.yml runs on":                                                                                                                                  {plant("release.yml", "on:\n  push:", "on:\n  workflow_call:\n  push:"), s},
		"release.yml's dispatch does not require the input tag":                                                                                                {plant("release.yml", "(an rc or a published one is refused)\n        required: true\n", "(an rc or a published one is refused)\n        required: false\n"), s},
		"signs without first checking that the tag lies on main":                                                                                               {plant("release.yml", onMain, "true"), s},
		"signs a hotfix tag without checking that the hotfix ruleset (rules API)":                                                                              {plant("release.yml", hotfixRules, "echo"), s},
		"signs a hotfix tag without checking that the hotfix ruleset (rule list)":                                                                              {plant("release.yml", hotfixNeeds, "for rule in; do"), s},
		"signs a hotfix tag without requiring at least one approving review (no count)":                                                                        {plant("release.yml", reviewCount, "length"), s},
		"signs a hotfix tag without requiring at least one approving review (no test)":                                                                         {plant("release.yml", hotfixReviews, "true || {"), s},
		"signs a hotfix tag without requiring at least one approving review (zero)":                                                                            {plant("release.yml", hotfixReviews, "(( reviews >= 0 )) || {"), s},
		"ci-gate.sh does not name the repository":                                                                                                              {files, strings.ReplaceAll(s, gateRepo, "")},
		"moves :X.Y without the highest-in-minor guard":                                                                                                        {plant("release.yml", minorGuard, `if true; then echo "$IMAGE:$MINOR"; fi`), s},
		"release.yml job publish reaches docker/build-push-action without scripts/ci-gate.sh and scripts/night.sh clear before it (gate moved after the push)": {late, s},
		"release.yml job publish does not grant actions: read":                                                                                                 {plant("release.yml", "      actions: read\n      pull-requests: read\n      packages: write\n", "      pull-requests: read\n      packages: write\n"), s},
		"image.yml publishes an image (push: true)":                                                                                                            {edge, s},
		"ci.yml publishes an image (push: true)":                                                                                                               {plant("ci.yml", "push: false", "push: true"), s},
		"release-please.yml publishes an image (cosign sign)":                                                                                                  {plant("release-please.yml", "jobs:\n", "# cosign sign\njobs:\n"), s},
		"release.yml starts on tags":                                                                                                                           {plant("release.yml", `tags: ["v[0-9]+.[0-9]+.[0-9]+"]`, `tags: ["v*"]`), s},
		"release.yml builds without first refusing a tag with a suffix":                                                                                        {plant("release.yml", confirmedTag, `[[ $TAG =~ ^v([0-9]+)\.([0-9]+)\.([0-9]+)(-rc\.[0-9]+)?$ ]] || {`), s},
		"release.yml builds without first refusing a tag that differs from version.txt":                                                                        {plant("release.yml", versionFile, `[[ true ]] || {`), s},
		"release.yml builds without first refusing a tag that is not the release commit":                                                                       {plant("release.yml", releaseCommit, `[[ true ]] || {`), s},
		"edge.yml publishes an image (--push)":                                                                                                                 {extra("edge.yml", "      - run: docker buildx build --platform linux/amd64 --push -t ghcr.io/x/y:edge .\n"), s},
		"edge.yml publishes an image (type=registry)":                                                                                                          {extra("edge.yml", "      - uses: docker/build-push-action@x\n        with:\n          outputs: type=registry\n"), s},
		"edge.yml publishes an image (docker/login-action)":                                                                                                    {extra("edge.yml", "      - uses: docker/login-action@x\n"), s},
		"edge.yaml publishes an image (--push)":                                                                                                                {extra("edge.yaml", "      - run: docker buildx build --push -t ghcr.io/x/y:edge .\n"), s},
		"edge.yml publishes an image (docker login)":                                                                                                           {extra("edge.yml", "      - run: echo \"$T\" | docker login ghcr.io -u x --password-stdin\n"), s},
		"edge.yml publishes an image (push=true)":                                                                                                              {extra("edge.yml", "      - run: docker buildx build --output type=image,name=ghcr.io/x/y:edge,push=true .\n"), s},
		"edge.yml publishes an image (packages: write)":                                                                                                        {extra("edge.yml", "    permissions:\n      packages: write\n"), s},
		"does not approve CI and Security on the release pull request (no step)":                                                                               {plant("release-please.yml", approveStep, "echo"), s},
		"does not approve CI and Security on the release pull request (no approval)":                                                                           {plant(approveScript, approveRun, "echo"), s},
		"does not approve CI and Security on the release pull request (no loop)":                                                                               {plant(approveScript, "for wf in CI Security; do", "for wf in CI; do"), s},
		"rebuilds a release without first checking that it is not published":                                                                                   {plant("release.yml", publishedRef, `echo "repos/$GH_REPO"`), s},
		"rebuilds a release without first checking that :X.Y.Z does not exist":                                                                                 {plant("release.yml", imageExists, `echo "$IMAGE:$VERSION"`), s},
		"appends the image section to notes that may already carry it":                                                                                         {plant("release.yml", notesOnce, "if false; then"), s},
		"ci-gate.sh does not require CI passed of ci.yml":                                                                                                      {files, strings.Replace(s, `require="CI passed"`, `require="Lint"`, 1)},
		"ci-gate.sh does not require the last job of ci.yml as main.yml calls it":                                                                              {plant("main.yml", "    name: CI\n", "    name: Tests\n"), s},
		"ci.yml has no job CI passed":                                                                                                                          {plant("ci.yml", "    name: CI passed\n", "    name: CI ended\n"), s},
		"ci.yml: CI passed does not need the job image":                                                                                                        {plant("ci.yml", "docs-portal, image, stack, sonar]\n", "docs-portal, stack, sonar]\n"), s},
		"ci.yml: CI passed can pass or be skipped although a job":                                                                                              {plant("ci.yml", "              \"true change\" | \"true release\") ;;\n", "              \"true \"*) continue ;;\n"), s},
		"reaches docker/build-push-action without (no nights)":                                                                                                 {plant("release.yml", "          scripts/night.sh clear\n", ""), s},
		"reaches git push origin without (no nights)":                                                                                                          {plant("release-please.yml", "          scripts/night.sh clear\n", ""), s},
		"main.yml job tree does not grant pull-requests: read":                                                                                                 {plant("main.yml", "      pull-requests: read\n", ""), s},
		"push trigger carries tags,":                                                                                                                           {plant("main.yml", pushBranches, pushBranches+"    tags: [\"hotfix/**\"]\n"), s},
		"push trigger carries tags-ignore":                                                                                                                     {plant("main.yml", pushBranches, pushBranches+"    tags-ignore: [\"v*\"]\n"), s},
		"push trigger does not name its branches (bare)":                                                                                                       {plant("main.yml", pushBranches, ""), s},
		"push trigger does not name its branches (ignore list)":                                                                                                {plant("main.yml", pushBranches, "    branches-ignore: [docs]\n"), s},
		"ci.yml does not parse": {plant("ci.yml", "jobs:\n", "jobs: [\n"), s},
	} {
		// One subtest per planted fault, so each is bounded on its own
		// (TST-012): as one leaf the forty plants crossed 2 s under -race.
		t.Run(want, func(t *testing.T) {
			w := strings.Split(want, " (")[0]
			if got := strings.Join(releaseGateFindings(c.files, c.script), "; "); !strings.Contains(got, w) {
				t.Errorf("planted %q, the rule said %q", want, got)
			}
		})
	}
}
