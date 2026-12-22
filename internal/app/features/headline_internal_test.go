package features

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// TestAHeadlineOfOursIsCreditedAsEdited (#105 B3): ViaFrei's word is shown only
// under a credit that says the data was changed, whatever lets the family be
// worded: its own line, else the register's line of an edited text; a licence
// that waives every condition needs none. With neither, or not credited at all,
// there is no headline, and a family that may not be worded has neither a
// headline nor another line.
func TestAHeadlineOfOursIsCreditedAsEdited(t *testing.T) {
	note := func(text string) []provenance.Note {
		return []provenance.Note{{Kind: provenance.TranslatedCredit, Text: text}}
	}
	const word = "Baustelle"
	for name, c := range map[string]struct {
		family, licence, line string
		notes                 []provenance.Note
		headline, wantLine    string
	}{
		"its own line says so":           {"ald_14d", "R", "A, bearbeitet", note("B, bearbeitet"), word, "A, bearbeitet"},
		"the register's line":            {"roadworks_akd", "R", "A", note("B, bearbeitet"), word, "B, bearbeitet"},
		"the register's English line":    {"traffic_sh", "R", "A", note("B, edited"), word, "B, edited"},
		"no such line":                   {"traffic_hamburg", "R", "A", nil, "", "A"},
		"a register line without it":     {"traffic_sh", "R", "A", note("B"), "", "A"},
		"another word that holds it":     {"traffic_sh", "R", "A, unbearbeitet", nil, "", "A, unbearbeitet"},
		"a permitting licence, unmarked": {"roadworks_ald_sn", "CC BY 4.0", "A", nil, "", "A"},
		"a permitting licence, a note":   {"roadworks_ald_sn", "CC BY 4.0", "A", note("B, bearbeitet"), word, "B, bearbeitet"},
		"a permitting licence, changed":  {"roadworks_ald_th", "GeoNutzV", "A, Daten verändert", nil, word, "A, Daten verändert"},
		"a permitting licence, unknown":  {"nms_events", "", "A", nil, "", "A"},
		"a zero licence":                 {"nms_events", "dl-de/zero-2-0", "A", nil, word, "A"},
		"a public-domain licence":        {"nms_events", "CC0 1.0", "A", nil, word, "A"},
		"a family that may not":          {"traffic_bw", "dl-de/by-2-0", "A, Daten verändert", note("B, bearbeitet"), "", "A, Daten verändert"},
		"a family no list holds yet":     {"no_such_family", "CC0 1.0", "A", nil, "", "A"},
	} {
		t.Run(name, func(t *testing.T) {
			fams := []provenance.Family{{Source: access.Source{Family: c.family, Licence: c.licence, AttributionText: c.line}, Notes: c.notes}}
			typ, words := "maintenanceWorks", "Zwischen A und B"
			one := roads.Situation{ID: "message:x:1", Family: c.family, Kind: roads.KindRoadworks, Description: &words, Note: roads.SituationNote{EventType: &typ}}
			items := []roads.Situation{one, one}
			ctx := WithMessageLanguage(t.Context(), "en")
			wordHeadlines(ctx, fams, items)
			for _, v := range items {
				if v.Headline != c.headline || (v.HeadlineIn != nil) != (c.headline != "") || (v.HeadlineBy != "") != (c.headline != "") || v.Description != &words {
					t.Errorf("headline %q by %q in %+v", v.Headline, v.HeadlineBy, v.HeadlineIn)
				}
			}
			if fams[0].Source.AttributionText != c.wantLine {
				t.Errorf("credited %q, want %q", fams[0].Source.AttributionText, c.wantLine)
			}
			if wordHeadlines(ctx, nil, items); items[0].Headline != "" || items[0].HeadlineBy != "" || items[0].HeadlineIn != nil {
				t.Errorf("not credited, yet a headline: %+v", items[0])
			}
		})
	}
}
