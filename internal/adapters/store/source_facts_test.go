package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestEveryFactReadIsOneOfTheList: no statement reads a fact of a source
// around factOf, but openFamilies' one containment, whose every field is in
// the list the digest is written from.
func TestEveryFactReadIsOneOfTheList(t *testing.T) {
	req.Covers(t, "SEC-030")
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	reads := regexp.MustCompile(`\.facts\s*(->|#>|@>|\?|::)`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		// factOf's own, and the groups factsVersions hashes, made from the list
		want := map[string]int{"source_facts.go": 2, "weather.go": 1}[f]
		if got := len(reads.FindAll(b, -1)); got != want {
			t.Errorf("%s reads a source's facts %d times, want %d: read them by factOf", f, got, want)
		}
	}
	asked := regexp.MustCompile(`(?s)@>\s*'(\{.*?\})'`).FindStringSubmatch(openFamilies("$1"))
	if asked == nil {
		t.Fatal("openFamilies asks no facts")
	}
	var facts map[string]map[string]any
	if err := json.Unmarshal([]byte(asked[1]), &facts); err != nil {
		t.Fatal(err)
	}
	n := 0
	for group, fields := range facts {
		for f := range fields {
			n++
			if !strings.Contains(factsDigest, "'{"+group+","+f+"}'") {
				t.Errorf("openFamilies asks %s,%s, which the digest leaves out", group, f)
			}
		}
	}
	if n < 8 {
		t.Errorf("openFamilies asks %d facts", n)
	}
	for _, f := range factFields {
		if !strings.Contains(factsDigest, "'{"+f.path+"}'") {
			t.Errorf("the digest leaves %s out", f.path)
		}
		if group, _, _ := strings.Cut(f.path, ","); !strings.Contains(factsVersions, "o.facts -> '"+group+"'") {
			t.Errorf("the probe leaves %s out", f.path)
		}
	}
}

// TestAFactOutsideTheListIsRefused: a statement that asks for a fact the
// list does not hold stops the package from starting.
func TestAFactOutsideTheListIsRefused(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("a fact outside the list was read")
		}
	}()
	factOf("x", "display,unheard_of")
}
