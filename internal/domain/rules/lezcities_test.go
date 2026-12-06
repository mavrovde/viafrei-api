package rules_test

import (
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/rules"
)

func TestCityOf(t *testing.T) {
	green := "green"
	doubtDe, doubtEn := "die Grenze im Norden", "the northern boundary"
	e := &rules.ListEntry{Key: "muenchen", Name: "München", Plaque: &green, Covered: true,
		Zone: rules.Words{De: "Innerhalb des Mittleren Rings.", En: "Inside the Mittlerer Ring."}, ToVerify: rules.OptionalWords{De: &doubtDe, En: &doubtEn}}
	e.ReviewedOn, e.SourceName, e.SourceURL = time.Date(2026, 10, 22, 0, 0, 0, 0, time.UTC), "UBA", "https://uba.example"
	if c := rules.CityOf("Munich", e, "en"); c.Name != "München" || !c.Covered || c.Excluded || c.Plakette != &green || *c.Zone != "Inside the Mittlerer Ring." || c.Caveat != "" ||
		!c.ReviewedOn.Equal(e.ReviewedOn) || *c.SourceName != "UBA" || *c.SourceURL != "https://uba.example" || c.LiftedOn != nil || c.ExcludedText != nil ||
		*c.ToVerify != doubtEn || *c.ToVerifyNote != "not confirmed: the northern boundary — check the source" {
		t.Fatalf("an entry: %+v", c)
	}
	if c := rules.CityOf("München", e, "de"); *c.Zone != "Innerhalb des Mittleren Rings." || *c.ToVerify != doubtDe ||
		*c.ToVerifyNote != "nicht bestätigt: die Grenze im Norden — bitte an der Quelle nachlesen" {
		t.Fatalf("an entry in German: %+v", c)
	}
	// An entry that states no zone: excluded, not uncovered, with the list's sentence and no doubt.
	closedDe, closedEn := "Geschlossene Lizenz.", "Closed licence."
	x := &rules.ListEntry{Name: "Düsseldorf", Excluded: rules.OptionalWords{De: &closedDe, En: &closedEn}}
	if c := rules.CityOf("Düsseldorf", x, "en"); c.Covered || !c.Excluded || c.Caveat != "" || *c.ExcludedText != closedEn || c.ToVerify != nil || c.ToVerifyNote != nil {
		t.Fatalf("excluded: %+v", c)
	}
	if c := rules.CityOf("Düsseldorf", x, "de"); *c.ExcludedText != closedDe {
		t.Fatalf("excluded in German: %+v", c)
	}
	for _, lang := range []string{"en", "de"} {
		u := rules.CityOf("Matfienland", nil, lang)
		if u.Name != "Matfienland" || u.Covered || u.Plakette != nil || !strings.Contains(u.Caveat, "Matfienland") {
			t.Fatalf("%s: no entry: %+v", lang, u)
		}
	}
	if rules.NoBoundaryCaveat("X", "en") == rules.NoBoundaryCaveat("X", "de") {
		t.Fatal("one caveat for both languages")
	}
	for in, want := range map[string]string{"Köln-Süd ß": "koelnsuedss", "Monaco di Baviera": "monacodibaviera", "Château": "chateau", "!!": ""} {
		if got := rules.NormaliseCity(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
