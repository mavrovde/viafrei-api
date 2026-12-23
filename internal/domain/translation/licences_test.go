package translation

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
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
			FamilyHash string   `json:"familyHash"`
			Credits    []string `json:"credits"`
			Translated bool     `json:"translated"`
		} `json:"families"`
		RegisterFamilies []struct {
			Family     string `json:"family"`
			Licence    string `json:"licence"`
			Translated bool   `json:"translated"`
		} `json:"registerFamilies"`
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	if len(g.Families) < 500 {
		t.Fatalf("%d rows", len(g.Families))
	}
	// A family whose name the public tree may not carry is a row by the hash
	// of its name; the database seeds it by that hash.
	for _, f := range g.Families {
		if f.FamilyHash != "" {
			continue
		}
		// The platform takes a source it does not credit for no author and
		// asks the publisher it relays alone. Here its own licence is asked
		// too: none of these sources relays one.
		want := f.Translated && (len(f.Credits) == 0 || MayTranslate(f.Family, nil))
		if got := MayTranslate(f.Family, f.Credits); got != want {
			t.Errorf("%s %v: %v, the platform %v", f.Family, f.Credits, got, f.Translated)
		}
	}
	if MayTranslate("nms_events", []string{"no_such_licence"}) {
		t.Error("a credit the database does not state permits nothing")
	}
	// The newer store's sources: as the attribution register's licence says,
	// each and no other, DL-DE BY 2.0 only with the change stated.
	for _, f := range g.RegisterFamilies {
		if got := MayTranslate(f.Family, nil); got != f.Translated {
			t.Errorf("%s: %v, the register %v", f.Family, got, f.Translated)
		}
		if StatesChange(f.Family) != (f.Licence == "dl-de/by-2-0") {
			t.Errorf("%s under %s: states the change %v", f.Family, f.Licence, StatesChange(f.Family))
		}
	}
	if len(g.RegisterFamilies) != 3 {
		t.Errorf("%d register families", len(g.RegisterFamilies))
	}
}

// TestOneAuthorThatForbidsForbids: a message relayed from several publishers
// is translated only when none of them, nor its own source, forbids it,
// whatever the licences permit.
func TestOneAuthorThatForbidsForbids(t *testing.T) {
	defer answers.Use(answers.Use(answerseed.Set(
		answers.Registered{Source: "free", MayTranslate: true},
		answers.Registered{Source: "also_free", MayTranslate: true},
		answers.Registered{Source: "forbids", MayTranslate: true, Answers: []byte(`{"never_translate": true}`)},
		answers.Registered{Source: "malformed", MayTranslate: true, Answers: []byte(`{"never_translate": "no"}`)})))
	for _, c := range []struct {
		family  string
		credits []string
		want    bool
	}{
		{"free", nil, true}, {"free", []string{"also_free"}, true}, {"forbids", nil, false}, {"malformed", nil, false},
		{"free", []string{"also_free", "forbids"}, false}, {"free", []string{"malformed", "also_free"}, false}, {"forbids", []string{"free"}, false},
	} {
		if got := MayTranslate(c.family, c.credits); got != c.want {
			t.Errorf("%s %v: %v", c.family, c.credits, got)
		}
	}
}
