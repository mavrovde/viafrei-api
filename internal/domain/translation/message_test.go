package translation_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// asked are the masked texts a plan asks of the machine, in order.
func asked(p translation.Plan) []string {
	var out []string
	for _, s := range p.Sentences {
		if !s.Templated {
			out = append(out, s.Masked.Text)
		}
	}
	return out
}

func lines(text string) []string { return strings.Split(text, "\n") }

// TestAPlaceIsNeverAskedOfTheMachine: a message's place is read by the
// template table and only the phrases the table does not hold are asked, so
// two motorways with the same phrase ask one sentence (#105 E1). Before,
// each place made its own.
func TestAPlaceIsNeverAskedOfTheMachine(t *testing.T) {
	for _, c := range []struct {
		name, text string
		asked      []string
	}{
		{"a stretch", "A70 Schweinfurt/Werneck Richtung Bamberg\nzwischen Haßfurt und Knetzgau\nStandstreifen blockiert",
			[]string{"Standstreifen blockiert"}},
		{"another stretch", "A3 Nürnberg Richtung Passau\nzwischen Straubing und Bogen\nStandstreifen blockiert",
			[]string{"Standstreifen blockiert"}},
		{"the table's phrases are not asked, the date neither", "A3 Köln Richtung Frankfurt\nzwischen Königsforst und Lohmar\nBaustelle, Standstreifen blockiert, bis 22.12.2026 16:30 Uhr",
			[]string{"Standstreifen blockiert"}},
		{"both directions belong to the place", "Berlin-Mitte, Spandauer Straße\nin Höhe Rathausstraße\nin beiden Richtungen Standstreifen blockiert",
			[]string{"Standstreifen blockiert"}},
		{"a remark is apart from its phrase", "A96 Lindau Richtung München\nzwischen Gräfelfing und München-Blumenau\nGegenstände auf der Fahrbahn (eine Schaufel)",
			[]string{"(eine Schaufel)"}},
		{"a remark after a phrase the table does not hold", "A96 Lindau Richtung München\nzwischen Gräfelfing und München-Blumenau\nStandstreifen blockiert (eine Schaufel)",
			[]string{"Standstreifen blockiert", "(eine Schaufel)"}},
		{"a phrase with no word but the glossary's is not asked", "A3 Köln Richtung Frankfurt\nzwischen Königsforst und Lohmar\nNebel, Standstreifen blockiert",
			[]string{"Standstreifen blockiert"}},
		{"a clause that goes on stays with its phrase", "A3 Köln Richtung Frankfurt\nzwischen Königsforst und Lohmar\nbitte beachten Sie, dass der Standstreifen blockiert ist, langsam fahren",
			[]string{"bitte beachten Sie, dass der Standstreifen blockiert ist", "langsam fahren"}},
		{"the sentences after the list stay whole", "Berlin-Buckow, Rudower Straße\nzwischen Kormoranweg und Zadekstraße\ngesperrt, Bauarbeiten\nAnwohner, Lieferverkehr und Rettungsdienst sind frei. Bitte langsam fahren.",
			[]string{"Anwohner, Lieferverkehr und Rettungsdienst sind frei.", "Bitte langsam fahren."}},
		{"names of several words", "A3 Nürnberg Richtung Passau\nzwischen Aicha vorm Wald und Wörth an der Donau/Wiesent\nStandstreifen blockiert",
			[]string{"Standstreifen blockiert"}},
		{"an interchange's own name", "A3 Köln Richtung Frankfurt\nzwischen Raststätte Medenbach West und Wiesbadener Kreuz\nStandstreifen blockiert",
			[]string{"Standstreifen blockiert"}},
		{"an abbreviation inside a name", "A33 Osnabrück Richtung Bielefeld\nzwischen Hilter a.T.W. und Dissen\nStandstreifen blockiert",
			[]string{"Standstreifen blockiert"}},
		{"a comma inside the first end", "St2790 Füssen\nzwischen B17, Schwangauer Straße und Hintere Gasse\nStandstreifen blockiert",
			[]string{"Standstreifen blockiert"}},
		{"one line: a phrase of the table ends the place", "Landstuhl, Bruchwiesenstraße zwischen Brauereistraße und Marktplatz Baustelle, gesperrt, Baustellenausfahrt beachten. Bitte langsam fahren.",
			[]string{"Baustellenausfahrt beachten.", "Bitte langsam fahren."}},
		{"a signed detour keeps its number", "A448 Bochum-West Richtung Witten\nin Höhe Kreuz Bochum\ngesperrt, empfohlene Umleitung: U88",
			[]string{"empfohlene Umleitung: [1]"}},
	} {
		p := translation.MessagePlanOf(lines(c.text), "en", nil)
		if got := asked(p); !slices.Equal(got, c.asked) {
			t.Errorf("%s: asked %q, want %q", c.name, got, c.asked)
		}
	}
}

// TestAMessageWithNoCertainPlaceIsPlannedAsOneText: where the lines and the
// table do not say where the place ends, nothing is guessed: the message is
// planned as GlossaryPlanOf plans it. A word of the publisher's for what
// happens is never taken for a name, which would leave it German.
func TestAMessageWithNoCertainPlaceIsPlannedAsOneText(t *testing.T) {
	for _, text := range []string{
		"Deckenerneuerung\nFahrtrichtung Nord halbseitig frei",
		"Pflanzungen\nzwischen Heckelberg und Grüntal halbseitige Verkehrsführung",
		"Tiere auf der Fahrbahn, bitte langsam fahren",
		"A3 Köln Richtung Frankfurt\nzwischen Königsforst und Lohmar",
		"A3 Köln Richtung Frankfurt\nStandstreifen blockiert\nbitte langsam fahren",
		"stadtauswärts halbseitig\nzwischen Königsforst und Lohmar\nStandstreifen blockiert",
		"A3 zwischen Königsforst und Lohmar ungesicherte Unfallstelle",
		"A3 Köln Richtung Frankfurt gesperrt, die Umfahrung ist frei",
		"Ober-Olm, Obergasse zwischen Essenheimer Straße und Pfarrgasse Wartungsarbeiten, gesperrt, Umfahrung ist frei",
		"Halbseitige Sperrung, Umfahrung ist frei",
		"A8 München Richtung Stuttgart\nKreuz Ulm Überleitung zur A7 Richtung Füssen\nStandstreifen blockiert",
		"",
	} {
		got, want := translation.MessagePlanOf(lines(text), "en", nil), translation.GlossaryPlanOf(strings.Join(lines(text), " "), "en", nil)
		if !slices.Equal(asked(got), asked(want)) || len(got.Sentences) != len(want.Sentences) {
			t.Errorf("%q: %q, want %q", text, asked(got), asked(want))
		}
	}
	if p := translation.MessagePlanOf(lines("A3 Köln Richtung Frankfurt\nzwischen A und B\nStandstreifen blockiert"), "xx", nil); len(p.Sentences) != 1 || p.Sentences[0].Templated {
		t.Errorf("a language no pack serves: %+v", p)
	}
}

// TestAMessageIsPutTogetherInItsOwnOrder: the place, a colon, the phrases
// with commas (the full stop the machine ends one with left out), a remark
// and the sentences after a space; every name, road
// and value the publisher wrote is there word for word, in every language;
// and one phrase missing leaves the message pending with that phrase alone.
func TestAMessageIsPutTogetherInItsOwnOrder(t *testing.T) {
	text := "A3 Nürnberg Richtung Passau\nzwischen Straubing und Bogen\nStandstreifen blockiert (eine Schaufel), 1 km Stau, bis 22.12.2026 16:30 Uhr\nUmfahrung über die B8 bei Aach."
	p := translation.MessagePlanOf(lines(text), "en", nil)
	cached := map[string]string{
		translation.Key("Standstreifen blockiert"):          "hard shoulder blocked.",
		translation.Key("(eine Schaufel)"):                  "(a shovel)",
		translation.Key("Umfahrung über die [1] bei Aach."): "Bypass via the [1] near Aach.",
	}
	got, missing, ok := p.Assemble(cached)
	want := "A3 Nürnberg towards Passau between Straubing and Bogen: hard shoulder blocked (a shovel), traffic jam: 1 km, until 22/12/2026, 16:30 Bypass via the B8 near Aach."
	if !ok || got != want || len(missing) != 0 {
		t.Errorf("%q %v %v, want %q", got, missing, ok, want)
	}
	delete(cached, translation.Key("(eine Schaufel)"))
	if got, missing, ok := p.Assemble(cached); ok || got != "" || len(missing) != 1 || missing[0].Masked.Text != "(eine Schaufel)" {
		t.Errorf("one missing: %q %+v %v", got, missing, ok)
	}
	for lang := range translation.Routes {
		p := translation.MessagePlanOf(lines(text), lang, nil)
		rows := map[string]string{}
		for _, s := range p.Sentences {
			if !s.Templated {
				rows[s.Key] = s.Masked.Text
			}
		}
		got, _, ok := p.Assemble(rows)
		if !ok {
			t.Errorf("%s: not assembled", lang)
		}
		for _, name := range []string{"A3 Nürnberg", "Passau", "Straubing", "Bogen", "16:30", "B8"} {
			if !strings.Contains(got, name) {
				t.Errorf("%s: %q lost %q", lang, got, name)
			}
		}
	}
}

// TestTheRowsNamesAreStillMasked: a name the row carries stays a name in a
// phrase and in the sentences after the list.
func TestTheRowsNamesAreStillMasked(t *testing.T) {
	names := translation.NameSet{"Am Stau": true}
	p := translation.MessagePlanOf(lines("Kleve\nin Höhe Markt\nZufahrt Am Stau frei\nBitte Am Stau langsam fahren."), "en", names)
	if got := asked(p); !slices.Equal(got, []string{"Zufahrt [1] frei", "Bitte [1] langsam fahren."}) {
		t.Errorf("asked %q", got)
	}
	if len(names) != 1 {
		t.Errorf("the row's names were changed: %v", names)
	}
}

// TestALongLineIsPlannedInTime: a line of thousands of words is no place and
// is found to be none in time (#105: a scan that joins the rest anew at every
// word is quadratic).
func TestALongLineIsPlannedInTime(t *testing.T) {
	text := "A3 " + strings.Repeat("Wort ", 20000) + ", gesperrt, frei"
	start := time.Now()
	if p := translation.MessagePlanOf([]string{text}, "en", nil); len(p.Sentences) != 1 {
		t.Errorf("%d sentences", len(p.Sentences))
	}
	if took, bound := time.Since(start), 2*time.Second; took > bound {
		t.Errorf("%s, more than %s", took, bound)
	}
}
