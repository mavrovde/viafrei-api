package translation

import (
	_ "embed"
	"encoding/json"
)

// licencesJSON is the platform's licence list for message translation,
// written by test/parity/translation/gen.mjs from the platform's own
// catalogue: for every source family whose rows the platform credits,
// whether its licence permits a translation (an adaptation licence, never
// a Verkehrswarndienst one), and the same for every publisher a relay
// names.
//
//go:embed licences.json
var licencesJSON []byte

// licenceList is licencesJSON read.
type licenceList struct {
	Families map[string]bool `json:"families"`
	Credits  map[string]bool `json:"credits"`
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
	may, credited := licences.Families[family]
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
