package features

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// TestAHeadlineOfOursIsCreditedAsEdited (#105 B3): a family ruled for the
// headline alone shows ViaFrei's word only under a credit that says the data
// was edited: its own line, else the register's line of an edited text. With
// neither, or not credited at all, it has no headline; a family whose licence
// permits the change keeps its line, and one that may not be worded has
// neither a headline nor another line.
func TestAHeadlineOfOursIsCreditedAsEdited(t *testing.T) {
	edited := []provenance.Note{{Kind: provenance.TranslatedCredit, Text: "Zeile, bearbeitet"}}
	for name, c := range map[string]struct {
		family, line string
		notes        []provenance.Note
		credited     bool
		headline     string
		wantLine     string
	}{
		"its own line says so":       {"ald_14d", "A, bearbeitet", edited, true, "Baustelle", "A, bearbeitet"},
		"the register's line":        {"roadworks_akd", "A", edited, true, "Baustelle", "Zeile, bearbeitet"},
		"no such line":               {"traffic_hamburg", "A", nil, true, "", "A"},
		"a line that does not":       {"traffic_sh", "A", []provenance.Note{{Kind: provenance.TranslatedCredit, Text: "B"}}, true, "", "A"},
		"not credited":               {"traffic_hannover", "A", edited, false, "", "A"},
		"a licence that permits":     {"nms_events", "A", nil, true, "Baustelle", "A"},
		"a family that may not":      {"traffic_bw", "A", edited, true, "", "A"},
		"a family no list holds yet": {"no_such_family", "A", edited, true, "", "A"},
	} {
		t.Run(name, func(t *testing.T) {
			fam := c.family
			if !c.credited {
				fam = "another"
			}
			fams := []provenance.Family{{Source: access.Source{Family: fam, AttributionText: c.line}, Notes: c.notes}}
			typ, words := "maintenanceWorks", "Zwischen A und B"
			one := roads.Situation{ID: "message:x:1", Family: c.family, Kind: roads.KindRoadworks, Description: &words, Note: roads.SituationNote{EventType: &typ}}
			items := []roads.Situation{one, one}
			wordHeadlines(WithMessageLanguage(t.Context(), "en"), fams, items)
			for _, v := range items {
				if v.Headline != c.headline || (v.HeadlineIn != nil) != (c.headline != "") || (v.HeadlineBy != "") != (c.headline != "") || v.Description != &words {
					t.Errorf("headline %q by %q in %+v", v.Headline, v.HeadlineBy, v.HeadlineIn)
				}
			}
			if fams[0].Source.AttributionText != c.wantLine {
				t.Errorf("credited %q, want %q", fams[0].Source.AttributionText, c.wantLine)
			}
		})
	}
}
