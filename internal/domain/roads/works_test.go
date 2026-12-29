package roads_test

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// A road's page says a roadwork's title before its description, once when the
// description opens with it, whole or cut short, and names nobody.
func TestWorkWordsSayTheTitleOnce(t *testing.T) {
	for name, c := range map[string]struct {
		title, description, place string
		wantPlace, want           string
	}{
		"both":                      {"Leitungsarbeiten — Halbseitige Sperrung", "Bahnhofstr. (L246)", "L246", "L246", "Leitungsarbeiten — Halbseitige Sperrung · Bahnhofstr. (L246)"},
		"a title cut short":         {"Baugrunduntersuchung Im Zeitraum…", "Baugrunduntersuchung Im Zeitraum besteht eine Sperrung.", "", "", "Baugrunduntersuchung Im Zeitraum besteht eine Sperrung."},
		"the title alone":           {"Deckenerneuerung", "", "", "", "Deckenerneuerung"},
		"the description alone":     {"", "Deckenerneuerung", "", "", "Deckenerneuerung"},
		"nothing":                   {"", "", "Bauherr: Erika Mustermann", "", ""},
		"a person's name goes with": {"Kanalbau", "Haus 4, Bauherr: Erika Mustermann", "", "", "Kanalbau · Haus 4"},
	} {
		of := func(s string) *string {
			if s == "" {
				return nil
			}
			return &s
		}
		said := func(s *string) string {
			if s == nil {
				return ""
			}
			return *s
		}
		place, detail := roads.WorkWords(c.title, of(c.description), of(c.place))
		if said(place) != c.wantPlace || said(detail) != c.want {
			t.Errorf("%s: %q at %q, want %q at %q", name, said(detail), said(place), c.want, c.wantPlace)
		}
	}
}
