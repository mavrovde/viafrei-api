package translation

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// TestTheLicenceListIsThePlatforms: for every source family the platform
// knows and one it does not, alone and relayed from every publisher a relay
// names, a message is translated exactly when the platform's place render
// translates its note. A family whose name the public tree may not carry
// is a row by the hash of its name, judged by the hash.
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
	hashed := 0
	for _, f := range g.Families {
		got := MayTranslate(f.Family, f.Credits)
		if f.FamilyHash != "" {
			hashed++
			may, credited := licences.FamilyHashes[f.FamilyHash]
			got = permits(may, credited, f.Credits)
		}
		if got != f.Translated {
			t.Errorf("%s%s %v: %v, the platform %v", f.Family, f.FamilyHash, f.Credits, got, f.Translated)
		}
	}
	if hashed != 2*len(licences.FamilyHashes) || hashed == 0 {
		t.Errorf("%d rows by hash for %d hashed families", hashed, len(licences.FamilyHashes))
	}
	if MayTranslate("nms_events", []string{"no_such_licence"}) {
		t.Error("a credit the list does not know permits nothing")
	}
	// The newer store's sources: as the attribution register's licence says,
	// each and no other, DL-DE BY 2.0 only with the change stated.
	var stated []string
	for _, f := range g.RegisterFamilies {
		if got := MayTranslate(f.Family, nil); got != f.Translated {
			t.Errorf("%s: %v, the register %v", f.Family, got, f.Translated)
		}
		if StatesChange(f.Family) != (f.Licence == "dl-de/by-2-0") {
			t.Errorf("%s under %s: states the change %v", f.Family, f.Licence, StatesChange(f.Family))
		}
		if StatesChange(f.Family) {
			stated = append(stated, f.Family)
		}
	}
	known := map[string]bool{}
	for _, f := range g.Families {
		known[f.Family] = true
	}
	for _, f := range g.RegisterFamilies {
		known[f.Family] = true
	}
	for f := range licences.Families {
		if !known[f] {
			t.Errorf("%s is in the list and in no source of it", f)
		}
	}
	if len(g.RegisterFamilies) != 3 || !slices.Equal(stated, licences.ChangeStated) {
		t.Errorf("%d register families, the change stated for %v, the list %v", len(g.RegisterFamilies), stated, licences.ChangeStated)
	}
	// A family held by its hash is found by its name.
	licences.FamilyHashes[nameHash("hashed_family")] = true
	defer delete(licences.FamilyHashes, nameHash("hashed_family"))
	if !MayTranslate("hashed_family", nil) {
		t.Error("a family held by its hash is not found by its name")
	}
}
