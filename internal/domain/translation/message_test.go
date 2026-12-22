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
		{"a stretch", "A70 Schweinfurt/Werneck Richtung Bamberg\nzwischen Haßfurt und Knetzgau\nHang abgerutscht",
			[]string{"Hang abgerutscht"}},
		{"another stretch", "A3 Nürnberg Richtung Passau\nzwischen Straubing und Bogen\nHang abgerutscht",
			[]string{"Hang abgerutscht"}},
		{"the table's phrases are not asked, the date neither", "A3 Köln Richtung Frankfurt\nzwischen Königsforst und Lohmar\nBaustelle, Hang abgerutscht, bis 22.12.2026 16:30 Uhr",
			[]string{"Hang abgerutscht"}},
		{"both directions belong to the place", "Berlin-Mitte, Spandauer Straße\nin Höhe Rathausstraße\nin beiden Richtungen Hang abgerutscht",
			[]string{"Hang abgerutscht"}},
		{"a remark is apart from its phrase", "A96 Lindau Richtung München\nzwischen Gräfelfing und München-Blumenau\nGegenstände auf der Fahrbahn (eine Schaufel)",
			[]string{"(eine Schaufel)"}},
		{"a remark after a phrase the table does not hold", "A96 Lindau Richtung München\nzwischen Gräfelfing und München-Blumenau\nHang abgerutscht (eine Schaufel)",
			[]string{"Hang abgerutscht", "(eine Schaufel)"}},
		{"a phrase with no word but the glossary's is not asked", "A3 Köln Richtung Frankfurt\nzwischen Königsforst und Lohmar\nNebel, Hang abgerutscht",
			[]string{"Hang abgerutscht"}},
		{"a clause that goes on stays with its phrase", "A3 Köln Richtung Frankfurt\nzwischen Königsforst und Lohmar\nbitte beachten Sie, dass der Hang abgerutscht ist, Hang abgerutscht",
			[]string{"bitte beachten Sie, dass der Hang abgerutscht ist", "Hang abgerutscht"}},
		{"the sentences after the list stay whole", "Berlin-Buckow, Rudower Straße\nzwischen Kormoranweg und Zadekstraße\ngesperrt, Bauarbeiten\nAnwohner, Lieferverkehr und Rettungsdienst sind frei. Bitte langsam fahren.",
			[]string{"Anwohner, Lieferverkehr und Rettungsdienst sind frei.", "Bitte langsam fahren."}},
		{"names of several words", "A3 Nürnberg Richtung Passau\nzwischen Aicha vorm Wald und Wörth an der Donau/Wiesent\nHang abgerutscht",
			[]string{"Hang abgerutscht"}},
		{"an interchange's own name", "A3 Köln Richtung Frankfurt\nzwischen Raststätte Medenbach West und Wiesbadener Kreuz\nHang abgerutscht",
			[]string{"Hang abgerutscht"}},
		{"an abbreviation inside a name", "A33 Osnabrück Richtung Bielefeld\nzwischen Hilter a.T.W. und Dissen\nHang abgerutscht",
			[]string{"Hang abgerutscht"}},
		{"a comma inside the first end", "St2790 Füssen\nzwischen B17, Schwangauer Straße und Hintere Gasse\nHang abgerutscht",
			[]string{"Hang abgerutscht"}},
		{"one line: a phrase of the table ends the place", "Landstuhl, Bruchwiesenstraße zwischen Brauereistraße und Marktplatz Baustelle, gesperrt, Baustellenausfahrt beachten. Bitte langsam fahren.",
			[]string{"Baustellenausfahrt beachten.", "Bitte langsam fahren."}},
		{"one line of known phrases alone", "A61 Mönchengladbach Richtung Koblenz zwischen Brohltalbrücke und Wehr Grünpflege, 1 rechter Fahrstreifen gesperrt, bis 22.12.2026 16:30 Uhr", nil},
		{"one line, one frequent phrase", "A3 zwischen Königsforst und Lohmar ungesicherte Unfallstelle", nil},
		{"a known line after the list is a phrase, the next is not", "A3 Köln Richtung Frankfurt\nzwischen Königsforst und Lohmar\ngesperrt, Hang abgerutscht\n(Streckenweise stockender Verkehr)\nBitte Geduld haben.",
			[]string{"Hang abgerutscht", "Bitte Geduld haben."}},
		{"a road's word taken for a name by the table", "A93 Holledau Richtung Regensburg\nzwischen Rastplatz Großmuß-Ost und Saalhaupt\nFahrbahn auf 1 Fahrstreifen verengt, Baustelle", []string{"Fahrbahn auf [1] Fahrstreifen verengt"}},
		{"names of the landscape", "B22 Weiden Richtung Bayreuth\nzwischen Weiden in der Oberpfalz und Altenstadt an der Waldnaab\nHang abgerutscht", []string{"Hang abgerutscht"}},
		{"a name before the end's connector", "A3 Nürnberg Richtung Passau\nzwischen Aicha vorm Wald und Passau-Nord\nHang abgerutscht", []string{"Hang abgerutscht"}},
		{"a name before the Rhön", "B285 Mellrichstadt Richtung Dorndorf\nzwischen Nordheim vor der Rhön und Heufurt\nHang abgerutscht", []string{"Hang abgerutscht"}},
		{"a signed detour keeps its number", "A448 Bochum-West Richtung Witten\nin Höhe Kreuz Bochum\ngesperrt, Umfahrung mit U88 frei",
			[]string{"Umfahrung mit [1] frei"}},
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
		"A3 Köln Richtung Frankfurt\nHang abgerutscht\nbitte langsam fahren",
		"stadtauswärts halbseitig\nzwischen Königsforst und Lohmar\nHang abgerutscht",
		"A3 zwischen Königsforst und Lohmar Hang abgerutscht",
		"B9 Köln Richtung Bad Stein, Umfahrung ist frei",
		"A3 Köln Richtung Frankfurt gesperrt, die Umfahrung ist frei",
		"Ober-Olm, Obergasse zwischen Essenheimer Straße und Pfarrgasse Böschungsarbeiten, gesperrt, Umfahrung ist frei",
		"Halbseitige Sperrung, Umfahrung ist frei",
		"A8 München Richtung Stuttgart\nKreuz Ulm Überleitung zur A7 Richtung Füssen\nHang abgerutscht",
		"",
	} {
		got, want := translation.MessagePlanOf(lines(text), "en", nil), translation.GlossaryPlanOf(strings.Join(lines(text), " "), "en", nil)
		if !slices.Equal(asked(got), asked(want)) || len(got.Sentences) != len(want.Sentences) {
			t.Errorf("%q: %q, want %q", text, asked(got), asked(want))
		}
	}
	if p := translation.MessagePlanOf(lines("A3 Köln Richtung Frankfurt\nzwischen A und B\nHang abgerutscht"), "xx", nil); len(p.Sentences) != 1 || p.Sentences[0].Templated {
		t.Errorf("a language no pack serves: %+v", p)
	}
}

// TestAMessageIsPutTogetherInItsOwnOrder: the place, a colon, the phrases
// with commas (the full stop the machine ends one with left out), a remark
// and the sentences after a space; every name, road
// and value the publisher wrote is there word for word, in every language;
// and one phrase missing leaves the message pending with that phrase alone.
func TestAMessageIsPutTogetherInItsOwnOrder(t *testing.T) {
	text := "A3 Nürnberg Richtung Passau\nzwischen Straubing und Bogen\nHang abgerutscht (eine Schaufel), 1 km Stau, bis 22.12.2026 16:30 Uhr\nUmfahrung über die B8 bei Aach."
	p := translation.MessagePlanOf(lines(text), "en", nil)
	cached := map[string]string{
		translation.Key("Hang abgerutscht"):                 "slope slipped.",
		translation.Key("(eine Schaufel)"):                  "(a shovel)",
		translation.Key("Umfahrung über die [1] bei Aach."): "Bypass via the [1] near Aach.",
	}
	got, missing, ok := p.Assemble(cached)
	want := "A3 Nürnberg towards Passau between Straubing and Bogen: slope slipped (a shovel), traffic jam: 1 km, until 22/12/2026, 16:30 Bypass via the B8 near Aach."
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
// is found to be none in time that grows with its length (#105: a scan that
// joins the rest anew at every word is quadratic). The bound is a ratio, so
// it holds on any machine, with the race detector or without: four times the
// words take the scan four to seven times as long, one that reads the rest as
// phrases at every word about fifteen times. The short line counts its
// fastest of five passes; the long one is read again, three times at most,
// only while it looks a little too slow: a pause of the machine is in neither.
func TestALongLineIsPlannedInTime(t *testing.T) {
	const words, most = 1000, 11.0
	pass := func(n int) time.Duration {
		text := "A3 " + strings.Repeat("Wort ", n) + ", gesperrt, frei"
		start := time.Now()
		if p := translation.MessagePlanOf([]string{text}, "en", nil); len(p.Sentences) != 1 {
			t.Errorf("%d sentences", len(p.Sentences))
		}
		return time.Since(start)
	}
	short := pass(words)
	for range 4 {
		short = min(short, pass(words))
	}
	long := pass(4 * words)
	for i := 1; i < 3 && float64(long) > most*float64(short) && float64(long) < 2*most*float64(short); i++ {
		long = min(long, pass(4*words))
	}
	ratio := float64(long) / float64(short)
	t.Logf("%d words %v, %d words %v: %.1f times", words, short, 4*words, long, ratio)
	if ratio > most {
		t.Errorf("four times the words take %.1f times as long (%v and %v), more than %.0f: the scan is quadratic", ratio, short, long, most)
	}
}

// TestARoadsWordIsNoName: "zwischen Königsforst und Lohmar auf der
// Gegenfahrbahn" says on which carriageway, it is no town: such a line is no
// place, and the message is no answer of the table with a German road word
// in it. Real names with the same small words stay names.
func TestARoadsWordIsNoName(t *testing.T) {
	for _, where := range []string{"auf der Gegenfahrbahn", "auf der Fahrbahn", "auf der Überholspur", "auf der Abbiegespur", "in der Baustelle", "in der Ausfahrt",
		"in der Einfahrt", "auf der Auffahrt", "in der Zufahrt", "auf der Rampe", "an der Rampe", "an der Baustelle", "an der Anschlussstelle", "an der Unfallstelle",
		"an der Engstelle", "an der Überfahrt", "an der Kreuzung", "an der Ampel", "an der Brücke", "an der Einmündung", "vor der Kreuzung", "auf dem Standstreifen", "auf den Fahrstreifen", "an den Fahrbahnen", "in der Überleitung",
		"unter der Brücke", "beim Tunnel"} {
		lines := []string{"A3 Köln Richtung Frankfurt", "zwischen Königsforst und Lohmar " + where, "gesperrt"}
		for _, l := range [][]string{lines, {strings.Join(lines, " ")}} {
			for _, s := range translation.MessagePlanOf(l, "en", nil).Sentences {
				if s.Templated {
					t.Errorf("%q: answered by the table as %q", l, s.Template)
				}
			}
		}
	}
	for _, name := range []string{"Wörth an der Donau", "Rothenburg ob der Tauber", "Neumarkt in der Oberpfalz", "Ostheim vor der Rhön", "Homburg vor der Höhe", "Neunburg vorm Wald", "Neustadt an der Weinstraße"} {
		p := translation.MessagePlanOf([]string{"A3 Köln Richtung Frankfurt", "zwischen Königsforst und " + name, "gesperrt"}, "en", nil)
		if got, _, ok := p.Assemble(nil); !ok || got != "A3 Köln towards Frankfurt between Königsforst and "+name+": closed" {
			t.Errorf("%s: %q %v", name, got, ok)
		}
	}
}

// TestAClosureBeforeThePlaceIsWords: the closure a publisher writes before
// the street is translated, never a part of the street's name.
func TestAClosureBeforeThePlaceIsWords(t *testing.T) {
	for de, want := range map[string]string{
		"Straßensperrung Mülhauser Straße Baustelle":                "road closed: Mülhauser Straße: roadworks",
		"Teilsperrung Mülhauser Straße Baustelle":                   "partially closed: Mülhauser Straße: roadworks",
		"Brückensperrung Mülhauser Straße Baustelle. Bitte Geduld.": "",
		"Straßensperrung Baustelle":                                 "road closed: Roadworks",
	} {
		p := translation.MessagePlanOf([]string{de}, "en", nil)
		got, _, ok := p.Assemble(nil)
		if got != want || ok != (want != "") {
			t.Errorf("%q: %q %v, want %q", de, got, ok, want)
		}
		if p.Sentences[0].Template == de || !p.Sentences[0].Templated {
			t.Errorf("%q: %+v", de, p.Sentences[0])
		}
	}
}

// TestTheOppositeDirectionIsNeverLeftGerman: a closure in the opposite
// direction or on the opposite carriageway is no answer of the table with
// the German word in it, on lines, on one line, alone or in a later
// sentence; the machine gets the word. The table's own phrase for traffic
// led onto that carriageway stays its phrase.
func TestTheOppositeDirectionIsNeverLeftGerman(t *testing.T) {
	const where = "A3 Köln Richtung Frankfurt"
	for _, l := range [][]string{
		{where, "zwischen Königsforst und Lohmar in Gegenrichtung", "gesperrt, Hang abgerutscht"},
		{where, "zwischen Königsforst und Lohmar in Gegenrichtung", "gesperrt"},
		{where, "zwischen Königsforst und Lohmar", "in Gegenrichtung gesperrt"},
		{where, "zwischen Königsforst und Lohmar", "Gegenfahrbahn gesperrt"},
		{where + " zwischen Königsforst und Lohmar in Gegenrichtung gesperrt"},
		{where + " zwischen Königsforst und Lohmar auf Gegenfahrbahn gesperrt"},
		{where + " auf Gegenfahrbahn gesperrt"},
		{where + " Gegenrichtung gesperrt"},
		{"in Gegenrichtung gesperrt"},
		{"In Gegenrichtung gesperrt"},
		{"auf Gegenfahrbahn gesperrt"},
		{"Gegenrichtung gesperrt"},
		{"Gegenfahrbahn gesperrt"},
		{"Baustelle. Gegenrichtung gesperrt."},
	} {
		for _, lang := range []string{"en", "ru"} {
			for name, p := range map[string]translation.Plan{"message": translation.MessagePlanOf(l, lang, nil), "text": translation.TextPlanOf(strings.Join(l, " "), lang, nil)} {
				asked := false
				for _, s := range p.Sentences {
					if s.Templated && strings.Contains(strings.ToLower(s.Template), "gegen") {
						t.Errorf("%s %s %q: answered by the table as %q", name, lang, l, s.Template)
					}
					asked = asked || !s.Templated && strings.Contains(strings.ToLower(s.Masked.Text), "gegen")
				}
				if _, _, done := p.Assemble(nil); done || !asked {
					t.Errorf("%s %s %q: done %v, the word asked %v", name, lang, l, done, asked)
				}
			}
		}
	}
	p := translation.MessagePlanOf([]string{"Verkehr wird über die Gegenfahrbahn geleitet"}, "en", nil)
	if got, _, ok := p.Assemble(nil); !ok || got != "Traffic is routed onto the opposite carriageway" {
		t.Errorf("%q %v", got, ok)
	}
}
