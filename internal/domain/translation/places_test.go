package translation_test

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// TestEveryPlaceIsAPlaceholder: a phrase is one template whichever towns,
// streets and junctions it names; a word that is a town's name too, or that
// only follows a word a place follows, stays a word.
func TestEveryPlaceIsAPlaceholder(t *testing.T) {
	for text, want := range map[string]string{
		"zwischen Bissendorf und Gesmold":                      "zwischen [1] und [2]",
		"Bauzaun in Frankfurt am Main":                         "Bauzaun in [1]",
		"Bauzaun in Frankfurt":                                 "Bauzaun in [1]",
		"Umleitung über Siegsdorfer Straße und Alte Allee":     "Umleitung über [1] und [2]",
		"Arbeiten an der AS Laage und in der OD Bad Sulza":     "Arbeiten an der AS [1] und in der OD [2]",
		"Sperrung Richtung Innenstadt und Richtung Weidenhof":  "[1] Richtung Innenstadt und Richtung [2]",
		"Neubau der Halle, Ausbau im Wald, Nebel auf dem Berg": "Neubau der Halle, Ausbau im Wald, [1] auf dem Berg",
		"zwischen Fahrbahn und Gehweg":                         "zwischen Fahrbahn und Gehweg",
		"Dieser Weg ist frei":                                  "Dieser Weg ist frei",
		"zwischen Bad Hersfeld und Kirchheim am [Bauzaun]":     "zwischen [1] und [2] am [3]",
	} {
		if got := translation.MaskPlaces(text, nil).Text; got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
	// the rows held from before are keyed without the register
	if got := translation.MaskTerms("Bauzaun in Gesmold und Aachen", nil).Text; got != "Bauzaun in Gesmold und Aachen" {
		t.Errorf("MaskTerms %q", got)
	}
}
