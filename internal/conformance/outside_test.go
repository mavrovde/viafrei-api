package conformance_test

import (
	"regexp"
	"strings"
	"testing"
)

const (
	sonarScan = "        id: scan\n        continue-on-error: true # the next step asks again, and decides\n        uses: SonarSource/sonarqube-scan-action@"
	sonarNext = "        if: steps.scan.outcome == 'failure'\n        env:\n          SONAR_TOKEN: ${{ secrets.SONAR_TOKEN }}\n        run: scripts/sonar-again.sh\n"
)

// asksOnce are the calls to a registry or the signing service that a workflow
// makes without scripts/again.sh.
var asksOnce = regexp.MustCompile(`(?m)^ +(?:run: )?(?:docker pull|cosign (?:sign|attest|verify)|gh attestation verify|oras |crane )[^\n]*`)

// outsideFindings: an outside service that does not answer once makes no run
// red. A pull and a signature are asked for again, and after a SonarCloud
// analysis that failed, scripts/sonar-again.sh tells a service that does not
// answer from a fault of ours.
func outsideFindings(files map[string][]byte) []string {
	var out []string
	for name, b := range files {
		src := string(b)
		for _, line := range asksOnce.FindAllString(src, -1) {
			out = append(out, name+" asks once: "+strings.TrimSpace(line))
		}
		scans := strings.Count(src, "uses: SonarSource/sonarqube-scan-action@")
		if scans != strings.Count(src, sonarScan) || scans != strings.Count(src, sonarNext) || scans != strings.Count(src, "continue-on-error: true") {
			out = append(out, name+": a failed SonarCloud analysis is not asked again, or another step carries on after an error")
		}
	}
	return out
}

func TestAnOutsideServiceIsAskedAgain(t *testing.T) {
	files := readWorkflows(t)
	if f := outsideFindings(files); len(f) > 0 {
		t.Fatal(strings.Join(f, "\n"))
	}
	if !strings.Contains(readText(t, "sonar-project.properties"), "\nsonar.host.url=https://sonarcloud.io\n") {
		t.Error("sonar-project.properties does not name the server scripts/sonar-again.sh asks")
	}
	for _, p := range [][3]string{
		{"ci.yml", "scripts/again.sh docker pull ", "docker pull "},
		{"release.yml", "run: scripts/again.sh cosign sign ", "run: cosign sign "},
		{"release.yml", "run: scripts/again.sh gh attestation verify ", "run: gh attestation verify "},
		{"ci.yml", "        run: scripts/sonar-again.sh\n", "        run: true\n"},
		{"main.yml", "        continue-on-error: true # the next step asks again, and decides\n", ""},
		{"ci.yml", "\n  lint:\n", "\n  lint:\n    continue-on-error: true\n"},
	} {
		src := string(files[p[0]])
		bad := strings.Replace(src, p[1], p[2], 1)
		if bad == src {
			t.Fatalf("the plant %q changed nothing", p[1])
		}
		if len(outsideFindings(map[string][]byte{p[0]: []byte(bad)})) == 0 {
			t.Errorf("%q for %q planted and not reported", p[2], p[1])
		}
	}
}
