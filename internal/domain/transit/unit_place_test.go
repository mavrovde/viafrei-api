package transit_test

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func TestAUnitsPlaceRepeatsNeitherItsKindNorItsNumber(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-003")
	for described, want := range map[string]string{
		"Aufzug zu Gleis 2":           "zu Gleis 2",
		"Aufzug 04 zu Bahnsteig 1/2":  "zu Bahnsteig 1/2",
		"Aufzug - Bstg. 1, Gl. 2":     "Bstg. 1, Gl. 2",
		"Fahrtreppe, Gleis 9/10":      "Gleis 9/10",
		"Fahrtreppe 1/2":              "1/2",
		"PAufzug_Gleis 1":             "Gleis 1",
		"AUFZUG GLEIS 1":              "GLEIS 1",
		"Personenaufzug Gl. 3/4":      "Gl. 3/4",
		"zu Gleis 2/3":                "zu Gleis 2/3",
		"Liftgasse":                   "Liftgasse",
		"vom Vorplatz zum Aufzug":     "vom Vorplatz zum Aufzug",
		"Fahrtreppe 2. Untergeschoss": "Untergeschoss",
		"Lastenaufzug 1":              "",
		"Aufzug":                      "",
		"  ":                          "",
	} {
		got := ""
		if p := transit.UnitPlace(&described); p != nil {
			got = *p
		}
		if got != want {
			t.Errorf("%q is at %q, want %q", described, got, want)
		}
	}
	if transit.UnitPlace(nil) != nil {
		t.Error("a unit without a description has no place")
	}
}
