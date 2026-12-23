package translation

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"slices"
)

// licencesJSON is the platform's licence list for message translation,
// written by test/parity/translation/gen.mjs from the platform's own
// catalogue: for every source family whose rows the platform credits,
// whether its licence permits a translation (an adaptation licence, never
// a Verkehrswarndienst one), and the same for every publisher a relay
// names. A family whose name the public tree may not carry is held by the
// SHA-256 of its name (hex) instead, under familyHashes. The sources of the
// newer store, which the platform credits but does not read itself, are judged by
// their licence in its attribution register; changeStated names those whose
// licence asks the credit to say that the text was changed.
//
//go:embed licences.json
var licencesJSON []byte

// licenceList is licencesJSON read.
type licenceList struct {
	Families     map[string]bool `json:"families"`
	FamilyHashes map[string]bool `json:"familyHashes"`
	ChangeStated []string        `json:"changeStated"`
	Credits      map[string]bool `json:"credits"`
}

var licences = mustLicences(licencesJSON)

func mustLicences(b []byte) licenceList {
	var l licenceList
	if err := json.Unmarshal(b, &l); err != nil {
		panic("translation: licences.json: " + err.Error())
	}
	return l
}

// MayTranslate reports whether a message of family, relayed from the
// publishers credits names (their licence ids), may be translated, as the
// platform's place render decides it (mayTranslateMessageOf over the row's
// authors): every author's licence must permit it, and a message with no
// author is never translated. A family the platform does not credit is no
// author; one it does not know at all, nor a credit it does not know,
// permits nothing.
func MayTranslate(family string, credits []string) bool {
	may, credited := familyLicence(family)
	return permits(may, credited, credits)
}

// StatesChange reports whether a translated text of family is answered only
// with a credit that says the text was changed.
func StatesChange(family string) bool { return slices.Contains(licences.ChangeStated, family) }

// familyLicence is whether the list credits family, by its name or the
// SHA-256 of its name, and whether its licence permits a translation.
func familyLicence(family string) (may, credited bool) {
	if may, ok := licences.Families[family]; ok {
		return may, true
	}
	may, credited = licences.FamilyHashes[nameHash(family)]
	return may, credited
}

// nameHash is the SHA-256 of a family name, in hex, as familyHashes keys it.
func nameHash(name string) string {
	sum := sha256.Sum256([]byte(name))
	return hex.EncodeToString(sum[:])
}

// permits is MayTranslate's rule on a family's licence (may, and whether
// the list credits the family at all) and the credits a relay names.
func permits(may, credited bool, credits []string) bool {
	if credited && !may || !credited && len(credits) == 0 {
		return false
	}
	for _, c := range credits {
		if !licences.Credits[c] {
			return false
		}
	}
	return true
}
