package roads

import (
	"bytes"
	"log/slog"
	"regexp"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// TestEveryCodeWithATermNamesAGlossaryTerm: every code's term is one the
// glossary holds; a term it does not hold is refused.
func TestEveryCodeWithATermNamesAGlossaryTerm(t *testing.T) {
	if len(rawCodeWords) == 0 || rawCodeWords["stationaryTraffic"] != "Stau" || rawCodeWords["roadClosed"] != "Vollsperrung" ||
		rawCodeWords["vehicleOnWrongCarriageway"] != "Falschfahrer" {
		t.Fatalf("%v", rawCodeWords)
	}
	_, err := rawCodeWordsOf(map[string]string{"x": "noSuchTerm"}, translation.Glossary())
	if err == nil || !strings.Contains(err.Error(), "noSuchTerm") {
		t.Fatalf("%v", err)
	}
	defer func() {
		if r := recover(); r == nil || !strings.Contains(r.(string), "noSuchTerm") {
			t.Fatalf("recovered %v", r)
		}
	}()
	mustWords(nil, err)
}

// TestARawCodeReadsAsItsTermOrIsTakenOut (#105 B3): the entry rule writes
// a code with a glossary term as the term's German word and takes out a
// code with none, logged once per code and counted every time; a glued
// German word in camel case is no code.
func TestARawCodeReadsAsItsTermOrIsTakenOut(t *testing.T) {
	var log bytes.Buffer
	LogDroppedCodes(slog.New(slog.NewTextHandler(&log, nil)))
	defer LogDroppedCodes(nil)
	before := DroppedCodes()["heavyTraffic"]
	for in, want := range map[string]string{
		"stationaryTraffic zwischen Kassel und Göttingen": "Stau zwischen Kassel und Göttingen",
		"roadClosed: Bergung eines Lkw":                   "Vollsperrung: Bergung eines Lkw",
		"Gefahr: vehicleOnWrongCarriageway":               "Gefahr: Falschfahrer",
		"heavyTraffic, Stau auf 3 km":                     "Stau auf 3 km",
	} {
		if got := noteText(&in); got == nil || *got != want {
			t.Errorf("%q: %v, want %q", in, got, want)
		}
		// the entry rule itself changes no publisher's word: the families
		// whose terms forbid a change keep their codes word for word
		if got := CleanRoadEntryText(&in, ""); got == nil || *got != in {
			t.Errorf("entry rule %q: %v", in, got)
		}
	}
	// a glued German word is the glued-word rule's, never a code
	glued := "Ampelregelung mitWechselampel"
	if got := noteText(&glued); got == nil || !strings.Contains(*got, "echselampel") || DroppedCodes()["mitWechselampel"] != 0 {
		t.Errorf("glued: %v", got)
	}
	only := "heavyTraffic"
	if got := noteText(&only); got != nil {
		t.Errorf("a code alone with no term: %q", *got)
	}
	if n := DroppedCodes()["heavyTraffic"] - before; n < 2 || strings.Count(log.String(), "code=heavyTraffic") > 1 || (before == 0 && !strings.Contains(log.String(), "kind=raw_code_dropped")) {
		t.Errorf("counted %d, log %s", n, log.String())
	}
}

// TestAnAnsweredTextLosesOnlyItsCodes: a text with no code comes back byte
// for byte; one with a code has it written as its term, its spaces single.
func TestAnAnsweredTextLosesOnlyItsCodes(t *testing.T) {
	plain := "Zwischen A und B\n  Stau."
	if got := WithoutRawCodes(plain); got != plain {
		t.Errorf("%q", got)
	}
	if got := WithoutRawCodes(" laneClosures  zwischen A und B. slowTraffic "); got != "Sperrung zwischen A und B." {
		t.Errorf("%q", got)
	}
}

// TestNoRawCodeReachesATranslation (#105 B3): in every language, a message
// that holds codes is translated with their terms and shows none of them.
func TestNoRawCodeReachesATranslation(t *testing.T) {
	// the camel-case codes: a translation may say "fog" or "ice" itself
	var camel []string
	for _, k := range keysOf(rawCodeTerms) {
		if strings.ToLower(k) != k {
			camel = append(camel, k)
		}
	}
	code := regexp.MustCompile(`\b(` + strings.Join(camel, "|") + `)\b`)
	in := "queuingTraffic vor der Anschlussstelle. blackIce und denseFog, contraflow."
	note := NoteOf(&in)
	if note == nil || code.MatchString(*note) {
		t.Fatalf("%v", note)
	}
	for lang := range translation.Routes {
		p := translation.GlossaryPlanOf(*note, lang, nil)
		cached := map[string]string{}
		for _, s := range p.Sentences {
			if code.MatchString(s.Masked.Text) || code.MatchString(s.Template) {
				t.Errorf("%s: %q %q", lang, s.Masked.Text, s.Template)
			}
			cached[s.Key] = s.Masked.Text
		}
		text, _, done := p.Assemble(cached)
		terms, _ := translation.TermsOf(*note, lang, nil)
		if !done || code.MatchString(text) || len(terms) < 3 {
			t.Errorf("%s: %q %v %v", lang, text, terms, done)
		}
	}
}

// TestWhatARawCodeIs (#105 B3): every record and management type of the
// exchange format, as a word of its own, in the publishers' other spellings too; a
// road number, a place name in camel
// case, a glued German word and a web or mail address are none, in the rule
// that leaves a text out and in the one that edits it. A code of one
// lower-case word is a code as a whole part of a German text, and that
// English word among others and in an English text.
func TestWhatARawCodeIs(t *testing.T) {
	for _, c := range RecordCodes {
		if !HasRawCode("A7: "+c+", Nord") || HasRawCodeInEnglish(c) != (strings.ToLower(c) != c) {
			t.Errorf("%s", c)
		}
	}
	for _, in := range []string{
		"", "A7 B4n L1032 K12", "AS McDorf, BadStadt/WestTor", "mitWechselampel", "Unfall, Baustelle", "Roadclosed",
		"Infos: https://example.org/roadworks/roadClosed?x=accident", "www.example.org/roadClosed", "roadworks.example.de/accident, A7", "accident@example.de", "ICE-Trasse, LKW, UMLEITUNG", "Plan_A, bau_stelle",
		"a__b foo_ _x __", "https://example.org/a__b", "foo__bar@example.de", "www.example.org/_", "https://example.org/a_ä", "ÄÖÜß, ä_ö",
	} {
		if HasRawCode(in) || HasRawCodeInEnglish(in) || WithoutRawCodes(in) != in {
			t.Errorf("%q is read as a code: %q", in, WithoutRawCodes(in))
		}
	}
	if !HasRawCode("https://example.org/a,roadClosed") || !HasRawCode("Gesperrt.roadClosed") || !HasRawCode("(laneClosures)") {
		t.Error("a code beside other text is not seen")
	}
	for _, in := range []string{"contraflow auf der A8", "Snow and ice on the road", "A8: Vorsicht ice", "roadworks-Bereich", "A contraflow"} {
		if HasRawCode(in) {
			t.Errorf("%q is left out for a plain word", in)
		}
	}
	for _, in := range []string{"accident", "A9 | roadworks", "A7: contraflow", "A 7 contraflow", "BAB A7 - fog - Nord", "roadworks, contraflow", "(ice) A8", "Stau. snowfall"} {
		if !HasRawCode(in) || HasRawCodeInEnglish(in) {
			t.Errorf("%q: a plain code %v, in English %v", in, HasRawCode(in), HasRawCodeInEnglish(in))
		}
	}
	for in, want := range map[string]string{"A8 roadClosed": "A8 Vollsperrung", "A8 road_closed": "A8 Vollsperrung", "A8 STATIONARY_TRAFFIC": "A8 Stau", "A8 ROADWORKS": "A8 Baustelle"} {
		if !HasRawCode(in) || WithoutRawCodes(in) != want {
			t.Errorf("%q: %v %q", in, HasRawCode(in), WithoutRawCodes(in))
		}
	}
}

// TestASituationIsHeadedByItsKind (#105 B3): ViaFrei's own word for the kind,
// in the language asked beside it; the neutral one for a kind with none.
func TestASituationIsHeadedByItsKind(t *testing.T) {
	for kind, want := range map[Kind]string{KindClosure: "Straßensperrung", KindRoadworks: "Baustelle", KindJam: "Stau", KindAccident: "Unfall",
		KindRestriction: "Verkehrseinschränkung", KindHazard: "Verkehrsmeldung", KindOther: "Verkehrsmeldung"} {
		s := Situation{Kind: kind, Headline: "x", HeadlineIn: &HeadlineIn{}}
		if s.HeadByKind("de"); s.Headline != want || s.HeadlineBy != HeadlineByViaFrei || s.HeadlineIn != nil || KindHeadline(kind) != want {
			t.Errorf("%s: %+v", kind, s)
		}
	}
}

func keysOf(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
