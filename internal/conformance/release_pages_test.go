//nolint:misspell // GitHub Actions spells artifact: the workflow keys, actions and API paths this file matches
package conformance_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

type pagesStep struct {
	ID   string            `yaml:"id"`
	Name string            `yaml:"name"`
	Uses string            `yaml:"uses"`
	Run  string            `yaml:"run"`
	With map[string]string `yaml:"with"`
	Env  map[string]string `yaml:"env"`
}

type pagesJob struct {
	Needs       any               `yaml:"needs"`
	Permissions map[string]string `yaml:"permissions"`
	Outputs     map[string]string `yaml:"outputs"`
	Steps       []pagesStep       `yaml:"steps"`
}

const (
	uploadPages  = "actions/upload-pages-artifact@"
	deployPages  = "actions/deploy-pages@"
	docsArtifact = "${{ needs.docs.outputs.artifact }}"
)

// pagesFindings: how release.yml hands the docs site to deploy-pages.
// deploy-pages v5 lists the run's artefacts once, with no retry, and refuses
// anything but exactly one artifact of its name. Read in the job that had
// just uploaded it, the list did not yet hold the artifact (2.2.4 and 2.5.1,
// "Found 22 artifact(s)"); and an artifact outlives its attempt, so a re-run
// that uploads "github-pages" again finds two (both re-runs, "Artifact count
// is 2"). So:
//   - the docs job uploads the site under the name of its own output
//     artifact, and that name carries $GITHUB_RUN_ATTEMPT;
//   - the pages job needs docs and deploys artifact_name from that output;
//   - the pages job grants actions: read and, before deploy-pages, waits
//     until the run lists that artifact.
func pagesFindings(src []byte) []string {
	var w struct {
		Jobs map[string]pagesJob `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(src, &w); err != nil {
		return []string{"release.yml does not parse: " + err.Error()}
	}
	var out []string
	docs, ok := w.Jobs["docs"]
	if !ok {
		return []string{"release.yml has no docs job"}
	}
	expr := docs.Outputs["artifact"]
	stepID := strings.TrimSuffix(strings.TrimPrefix(expr, "${{ steps."), ".outputs.artifact }}")
	if stepID == expr || stepID == "" {
		out = append(out, "job docs has no output artifact taken from a step ("+expr+")")
	}
	named := slices.IndexFunc(docs.Steps, func(s pagesStep) bool { return s.ID == stepID })
	if named < 0 || !strings.Contains(docs.Steps[named].Run, "artifact=") || !strings.Contains(docs.Steps[named].Run, "$GITHUB_RUN_ATTEMPT") {
		out = append(out, "job docs does not name its artifact per attempt ($GITHUB_RUN_ATTEMPT)")
	}
	upload := slices.IndexFunc(docs.Steps, func(s pagesStep) bool { return strings.HasPrefix(s.Uses, uploadPages) })
	switch {
	case upload < 0:
		out = append(out, "job docs does not upload the site")
	case docs.Steps[upload].With["name"] != "${{ steps."+stepID+".outputs.artifact }}":
		out = append(out, "job docs uploads the site under another name than its output artifact")
	}

	pages, ok := w.Jobs["pages"]
	if !ok {
		return append(out, "release.yml has no pages job")
	}
	if !slices.Contains(needs(pages.Needs), "docs") {
		out = append(out, "job pages does not need docs")
	}
	if pages.Permissions["actions"] != "read" {
		out = append(out, "job pages does not grant actions: read")
	}
	deploy := slices.IndexFunc(pages.Steps, func(s pagesStep) bool { return strings.HasPrefix(s.Uses, deployPages) })
	wait := slices.IndexFunc(pages.Steps, func(s pagesStep) bool {
		return strings.Contains(s.Run, "/artifacts?name=$NAME") && s.Env["NAME"] == docsArtifact
	})
	switch {
	case deploy < 0:
		out = append(out, "job pages does not run deploy-pages")
	case pages.Steps[deploy].With["artifact_name"] != docsArtifact:
		out = append(out, "job pages does not deploy artifact_name "+docsArtifact)
	}
	switch {
	case wait < 0:
		out = append(out, "job pages does not wait until the run lists the site artifact")
	case deploy >= 0 && wait > deploy:
		out = append(out, "job pages waits for the site artifact after deploy-pages read it")
	}
	return out
}

func TestReleasePagesDeployOneArtifact(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if f := pagesFindings(src); len(f) > 0 {
		t.Fatal(strings.Join(f, "; "))
	}
	s := string(src)
	plant := func(from, to string) string {
		bad := strings.Replace(s, from, to, 1)
		if bad == s {
			t.Fatalf("plant changed nothing: %q", from)
		}
		return bad
	}
	const (
		waitStep   = "      - name: The run lists the site artifact\n"
		deployStep = "      - id: deploy\n"
		afterStep  = "      - name: The published site serves this version\n"
	)
	// The wait moved after deploy-pages.
	w, d, a := strings.Index(s, waitStep), strings.Index(s, deployStep), strings.Index(s, afterStep)
	if w < 0 || d < w || a < d {
		t.Fatal("the pages job's wait, deploy and check steps are not where the order plant expects them")
	}
	late := s[:w] + s[d:a] + s[w:d] + s[a:]
	for want, bad := range map[string]string{
		"job docs uploads the site under another name than its output artifact": plant("          name: ${{ steps.name.outputs.artifact }}\n", ""),
		"job docs does not name its artifact per attempt":                       plant("github-pages-$GITHUB_RUN_ATTEMPT", "github-pages"),
		"job docs has no output artifact taken from a step":                     plant("      artifact: ${{ steps.name.outputs.artifact }}\n", "      artifact: github-pages\n"),
		"job pages does not need docs":                                          plant("    needs: [publish, docs]\n", "    needs: [publish, verify]\n"),
		"job pages does not deploy artifact_name":                               plant("        with:\n          artifact_name: "+docsArtifact+"\n", ""),
		"job pages does not grant actions: read":                                plant("      actions: read\n      pages: write\n", "      pages: write\n"),
		"job pages does not wait until the run lists the site artifact":         plant("          NAME: "+docsArtifact+"\n", "          NAME: github-pages\n"),
		"job pages waits for the site artifact after deploy-pages read it":      late,
	} {
		f := pagesFindings([]byte(bad))
		if !slices.ContainsFunc(f, func(x string) bool { return strings.Contains(x, want) }) {
			t.Errorf("planted %q: findings %q", want, f)
		}
	}
}
