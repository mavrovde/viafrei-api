package roads

import (
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
)

// TestEveryHeadlineWordIsWhole (#105 B3): every type's word is held in every
// language, is no code, and gives the lamp the signal the stored type gives.
func TestEveryHeadlineWordIsWhole(t *testing.T) {
	words := map[string]headlineWord{"abnormalTraffic": jamWord, "aTypeOfTomorrow": neutralWord}
	for typ, w := range headlineWords {
		words[typ] = w
	}
	for typ, w := range words {
		for i, text := range w {
			if strings.TrimSpace(text) != text || text == "" || WithoutRawCodes(text) != text {
				t.Errorf("%s in %s: %q", typ, headlineLanguages[i], text)
			}
		}
		if got, want := ampel.SafetyWordOf([]*string{&w[0]}), ampel.SafetyWordOf([]*string{&typ}); got != want {
			t.Errorf("%s: %q reads as the safety word %v, the type as %v", typ, w[0], got, want)
		}
	}
}

// TestAMessageIsWordedByItsType (#105 B3): the word follows the type in any
// case and, for abnormal traffic, whether it is a jam; an unknown type and
// none read as the neutral word.
func TestAMessageIsWordedByItsType(t *testing.T) {
	for _, c := range []struct {
		typ  *string
		kind Kind
		want string
	}{
		{sp("maintenanceWorks"), KindRoadworks, "Baustelle"},
		{sp("MaintenanceWorks"), KindRoadworks, "Baustelle"},
		{sp("abnormalTraffic"), KindJam, "Stau"},
		{sp("abnormalTraffic"), KindRestriction, "Verkehrsbehinderung"},
		{sp("Brückensperrung"), KindClosure, "Brückensperrung"},
		{sp("aTypeOfTomorrow"), KindOther, "Verkehrsmeldung"},
		{nil, KindOther, "Verkehrsmeldung"},
	} {
		s := Situation{ID: "message:x:1", Family: "nms_events", Kind: c.kind, Headline: "x", Note: SituationNote{EventType: c.typ}}
		s.WordHeadline("")
		if s.Headline != c.want || s.HeadlineBy != HeadlineByViaFrei || s.HeadlineIn != nil {
			t.Errorf("%v: %q by %q, want %q", c.typ, s.Headline, s.HeadlineBy, c.want)
		}
	}
}
