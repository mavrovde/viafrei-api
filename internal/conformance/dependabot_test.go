package conformance_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// dependabotFindings: what would let Dependabot's pull requests take the machines
// from our own work.
func dependabotFindings(src string) []string {
	var d struct {
		Updates []struct {
			Ecosystem string `yaml:"package-ecosystem"`
			Rebase    string `yaml:"rebase-strategy"`
			Limit     *int   `yaml:"open-pull-requests-limit"`
			Schedule  struct{ Time, Timezone string }
			Groups    map[string]struct {
				Applies  string `yaml:"applies-to"`
				Patterns []string
			}
		}
	}
	if err := yaml.Unmarshal([]byte(src), &d); err != nil {
		return []string{"it does not parse"}
	}
	var out []string
	night := regexp.MustCompile(`^2[23]:[0-5][0-9]$`)
	for _, u := range d.Updates {
		security, codeql := false, false
		for _, g := range u.Groups {
			security = security || g.Applies == "security-updates" && slices.Equal(g.Patterns, []string{"*"})
			codeql = codeql || slices.Equal(g.Patterns, []string{"github/codeql-action*"})
		}
		for _, r := range []struct {
			bad  bool
			says string
		}{
			{u.Rebase != "disabled", "every merge restarts its pull requests"},
			{!night.MatchString(u.Schedule.Time) || u.Schedule.Timezone != "Europe/Berlin", "it does not run in its slot at night"},
			{u.Limit == nil || *u.Limit > 2, "more than two of its pull requests may be open"},
			{!security, "each security update is a pull request of its own"},
			{u.Ecosystem == "github-actions" && !codeql, "the parts of CodeQL come one by one, and each alone is red"},
		} {
			if r.bad {
				out = append(out, u.Ecosystem+": "+r.says)
			}
		}
	}
	if len(d.Updates) == 0 {
		out = append(out, "it watches nothing")
	}
	return out
}

func TestDependabotTakesNoMachineFromOurWork(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(root, ".github", "dependabot.yml"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	if f := dependabotFindings(src); len(f) > 0 {
		t.Fatal(strings.Join(f, "\n"))
	}
	for _, p := range [][2]string{
		{"    rebase-strategy: disabled\n", ""},
		{`time: "22:`, `time: "12:`},
		{"Europe/Berlin", "UTC"},
		{"open-pull-requests-limit: 2", "open-pull-requests-limit: 5"},
		{"    open-pull-requests-limit: 2\n", ""},
		{"applies-to: security-updates", "applies-to: version-updates"},
		{`["github/codeql-action*"]`, `["github/codeql-action/init"]`},
		{"updates:\n", "others:\n"},
		{"updates:\n", "updates: [\n"},
	} {
		bad := strings.Replace(src, p[0], p[1], 1)
		if bad == src {
			t.Fatalf("the plant %q changed nothing", p[0])
		}
		if len(dependabotFindings(bad)) == 0 {
			t.Errorf("%q for %q planted and not reported", p[1], p[0])
		}
	}
}
