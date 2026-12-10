package translation_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// TestTheLicenceListIsThePlatforms: for every source family the platform
// knows and one it does not, alone and relayed from every publisher a relay
// names, a message is translated exactly when the platform's place render
// translates its note.
func TestTheLicenceListIsThePlatforms(t *testing.T) {
	raw, err := os.ReadFile("../../../test/parity/translation/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Families []struct {
			Family     string   `json:"family"`
			Credits    []string `json:"credits"`
			Translated bool     `json:"translated"`
		} `json:"families"`
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	if len(g.Families) < 500 {
		t.Fatalf("%d rows", len(g.Families))
	}
	for _, f := range g.Families {
		if got := translation.MayTranslate(f.Family, f.Credits); got != f.Translated {
			t.Errorf("%s %v: %v, the platform %v", f.Family, f.Credits, got, f.Translated)
		}
	}
	if translation.MayTranslate("nms_events", []string{"no_such_licence"}) {
		t.Error("a credit the list does not know permits nothing")
	}
}
