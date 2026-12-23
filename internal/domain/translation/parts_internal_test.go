package translation

import (
	"slices"
	"testing"
)

var (
	deEn = Models["opus-mt-de-en"]
	deUk = Models["opus-mt-de-uk"]
	enTr = Models["opus-mt-tc-big-en-tr"]
)

// textsOf are what the machine is asked, part by part.
func textsOf(parts []Part) []string {
	var out []string
	for _, p := range parts {
		out = append(out, p.Text)
	}
	return out
}

// TestAWholePartHoldsFewerPlaceholders (#105 E1): what belongs together is
// one placeholder for the machine and is filled back in the sentence's own,
// a span of the table in the language's words.
func TestAWholePartHoldsFewerPlaceholders(t *testing.T) {
	const n, d, num = SlotName, SlotDateTime, SlotNumber
	for _, k := range []struct {
		name, masked string
		kinds        []SlotKind
		m            Model
		asked        string
		answer, want string
	}{
		{"from a date to a date", "Die [1] wird vom [2] bis [3] gesperrt.", []SlotKind{n, d, d}, deEn,
			"Die [1] wird [2] gesperrt.", "The [1] will be closed [2].", "The [1] will be closed from [2] to [3]."},
		{"in another language", "Die [1] wird vom [2] bis zum [3] gesperrt.", []SlotKind{n, d, d}, deUk,
			"Die [1] wird [2] gesperrt.", "[1] закрито [2].", "[1] закрито з [2] до [3]."},
		{"a day and its hours", "Halt entfällt am [1] von [2] bis [3].", []SlotKind{d, d, d}, deEn,
			"Halt entfällt [1].", "Stop cancelled [1].", "Stop cancelled [1], [2]–[3]."},
		{"from the pivot's English", "The [1] will be closed from [2] to [3].", []SlotKind{n, d, d}, enTr,
			"The [1] will be closed [2].", "[1], [2] kapatılacak.", "[1], [2] ile [3] arasında kapatılacak."},
		{"a stretch at the beginning", "Zwischen [1] und [2] kommt es an der [3] zu Lärm.", []SlotKind{n, n, n}, deEn,
			"[1] kommt es an der [2] zu Lärm.", "[1] there is noise at the [2].", "Between [1] and [2] there is noise at the [3]."},
		{"a stretch the machine puts at the end", "Zwischen [1] und [2] ruht die Linie [3].", []SlotKind{n, n, n}, deEn,
			"[1] ruht die Linie [2].", "The line [2] is at rest [1].", "The line [3] is at rest between [1] and [2]."},
		{"names are no span of time", "Busse von [1] bis [2] halten in [3].", []SlotKind{n, n, n}, deEn,
			"Busse von [1] bis [2] halten in [3].", "Buses from [1] to [2] stop in [3].", "Buses from [1] to [2] stop in [3]."},
		{"a word that ends like a span's", "Davon [1] bis [2] in [3].", []SlotKind{d, d, n}, deEn,
			"Davon [1] bis [2] in [3].", "Of it [1] to [2] in [3].", "Of it [1] to [2] in [3]."},
		{"a list of names", "In [1], [2] und [3] entfällt der Halt.", []SlotKind{n, n, n}, deEn,
			"In [1] und [2] entfällt der Halt.", "In [1] and [2] the stop is cancelled.", "In [1], [2] and [3] the stop is cancelled."},
		{"a comma that ends a clause", "Die Linie [1] endet in [2], [3] entfällt.", []SlotKind{n, n, n}, deEn,
			"Die Linie [1] endet in [2], [3] entfällt.", "Line [1] ends in [2], [3] is cancelled.", "Line [1] ends in [2], [3] is cancelled."},
		{"a full stop, a slash and a dash between spaces", "Linie [1] - [2]. [3].[4] zu", []SlotKind{n, n, n, n}, deEn,
			"Linie [1] - [2]. [3].[4] zu", "Line [1] - [2]. [3].[4] shut", "Line [1] - [2]. [3].[4] shut"},
		{"a dash from a date to a date", "Linie [1]: [2] - [3] / [4] zu", []SlotKind{n, d, d, n}, deEn,
			"Linie [1]: [2] zu", "Line [1]: [2] shut", "Line [1]: [2] - [3] / [4] shut"},
		{"a list of dates", "Am [1], [2] und [3] zu", []SlotKind{d, d, d}, deEn,
			"Am [1], [2] und [3] zu", "On [1], [2] and [3] shut", "On [1], [2] and [3] shut"},
		{"an expected end", "Die [1] ist von [2] bis voraussichtlich [3] zu.", []SlotKind{n, d, d}, deEn,
			"Die [1] ist von [2] bis voraussichtlich [3] zu.", "The [1] is shut from [2] to probably [3].", "The [1] is shut from [2] to probably [3]."},
		{"a number counts the word after it", "Auf der [1], [2] Fahrstreifen frei, [3] km/h", []SlotKind{n, num, num}, deEn,
			"Auf der [1], [2] Fahrstreifen frei, [3] km/h", "On the [1], [2] lanes free, [3] km/h", "On the [1], [2] lanes free, [3] km/h"},
		{"a number without a space", "Hotline [1]-[2]/[3] der Stadt", []SlotKind{num, num, num}, deEn,
			"Hotline [1] der Stadt", "City hotline [1]", "City hotline [1]-[2]/[3]"},
		{"a span and its neighbours", "[1] [2] zwischen [3] und [4] gesperrt", []SlotKind{n, n, n, n}, deEn,
			"[1] gesperrt", "[1] closed.", "[1] [2] between [3] and [4] closed"},
	} {
		p := WholePart(k.masked, k.kinds, k.m)
		if p.Text != k.asked {
			t.Errorf("%s: asked %q, want %q", k.name, p.Text, k.asked)
			continue
		}
		if got, ok := JoinParts([]Part{p}, []string{k.answer}); !ok || got != k.want || !PlaceholdersIntact(got, len(k.kinds)) {
			t.Errorf("%s: %v %q, want %q", k.name, ok, got, k.want)
		}
	}
}

// TestASentenceIsCutWhereItMeansTheSame (#105 E1): clauses are kept together
// up to the limit, which moves the cuts; a remark in brackets is apart only
// when it ends its clause and holds a placeholder; a clause over the limit
// stays whole.
func TestASentenceIsCutWhereItMeansTheSame(t *testing.T) {
	const long = "Die [1] ist gesperrt; Umleitung: Baustelle [2]; Busse halten an [3] - Ende [4]"
	for _, k := range []struct {
		name, masked string
		most         int
		asked        []string
	}{
		{"two at a time", long, 2, []string{"Die [1] ist gesperrt; Umleitung: Baustelle [2]", "Busse halten an [1] - Ende [2]"}},
		{"one at a time", long, 1, []string{"Die [1] ist gesperrt; Umleitung", "Baustelle [1]", "Busse halten an [1]", "Ende [1]"}},
		{"all at a time", long, 4, nil},
		{"no sign", "Die [1] an [2] bei [3] ruht.", 2, nil},
		{"a clause over the limit", "Die [1] an [2] bei [3] ruht; Ende [4].", 2, []string{"Die [1] an [2] bei [3] ruht", "Ende [1]."}},
		{"a remark with a value", "Die [1] an [2] ruht (Stand [3]).", 2, []string{"Die [1] an [2] ruht", "Stand [1]", ""}},
		{"a remark, then a clause", "Die [1] an [2] ruht (Stand [3]); Ende [4]", 2, []string{"Die [1] an [2] ruht", "Stand [1]", "", "Ende [1]"}},
		{"a remark without one", "Die [1] an [2] ruht (alt; neu); Ende [3]", 2, []string{"Die [1] an [2] ruht (alt; neu)", "Ende [1]"}},
		{"a value without a word", "Hotline der Stadt [1] am [2]: [3]", 2, []string{"Hotline der Stadt [1] am [2]", "[1]"}},
	} {
		if got := textsOf(PartsOf(WholePart(k.masked, nil, deEn), k.most)); !slices.Equal(got, k.asked) {
			t.Errorf("%s: %q, want %q", k.name, got, k.asked)
		}
	}
}

// TestAClauseIsNeverCutFromItsVerbOrItsDenial (#105 E1): a sentence whose
// verb or whose "nicht" stands behind a sign is not cut there, whatever the
// sign, in German or in the pivot's English; it stays German.
func TestAClauseIsNeverCutFromItsVerbOrItsDenial(t *testing.T) {
	for _, masked := range []string{
		"Die Linie [1] fährt die Halte [2] (Nord), [3] (Tor) und [4] nicht an.",
		"Die Linie [1] wird ab [2], wie am [3] gemeldet, umgeleitet.",
		"Die Linie [1] fährt [2] an, [3] jedoch nicht.",
		"Die Linie [1] hält an [2] (Halt [3]) nicht.",
		"Die Linie [1] hält an [2] (nicht an [3]).",
		"Die Linie [1] hält an [2] (Halt an [3] nicht).",
		"Die Linie [1] hält an [2] (Halt [3]) und [4].",
		"Die Linie [1] wird an [2] (Halt [3]) Montag umgeleitet.",
		"Die Linie [1] hält an [2] - nicht an [3].",
		"Die Linie [1] hält an [2] - Halt [3] entfällt nicht",
		"Die Linie [1] hält an [2] - Halt nicht an [3]",
		"Die Linie [1] wird an [2] - Halt [3] - umgeleitet.",
		"Die Linie [1] wird an [2] - Halt [3] - Montag umgeleitet.",
		"Die Linie [1] wird an [2] vorbei - Halt [3] - Montag über [4] geleitet.",
		"Die Linie [1] an [2] wird - Montag [3]",
		"Die Linie [1] hält an [2]; [3] und [4] entfallen.",
		"Die Linie [1] fährt die Halte Nord [2]; Tor [3] und Markt [4] an.",
		"Es werden an [1] und [2] die Halte: Nord [3] umfahren.",
		"Für [1] an [2] gilt: Kein Halt an [3]",
		"Nur [1] an [2]: Halt ohne [3]",
		"Line [1] stops at [2]; Stop [3] is not served.",
		"Line [1] stops at [2]: No stop at [3]",
		"Line [1] stops at [2] - Trains don't stop at [3]",
		"Line [1] stops at [2] - Except at [3]",
		"Die [1] an [2] (Nord; Tor [3]",
	} {
		if got := textsOf(PartsOf(WholePart(masked, nil, deEn), 2)); got != nil {
			t.Errorf("%q cut into %q", masked, got)
		}
	}
}

// TestPartsAreJoinedInTheSentencesPlaceholders: the signs between the parts
// are the publisher's; what the machine adds to a clause is taken back; and
// an answer that drops, doubles or invents a placeholder of its part joins
// nothing.
func TestPartsAreJoinedInTheSentencesPlaceholders(t *testing.T) {
	parts := PartsOf(WholePart("ab [1] ist die [2] zu; Die [3] hält an [4] (EU [5]).", nil, deEn), 2)
	if got := textsOf(parts); !slices.Equal(got, []string{"ab [1] ist die [2] zu", "Die [1] hält an [2]", "EU [1]", ""}) {
		t.Fatalf("parts %q", got)
	}
	if !parts[2].Asks() || parts[3].Asks() {
		t.Error("a part without a word is asked, or one with a word is not")
	}
	answers := []string{"From [1] the [2] is closed.", "The [2] is where [1] stops.", "EU [1]", ""}
	const want = "from [1] the [2] is closed; The [4] is where [3] stops (EU [5])."
	if got, ok := JoinParts(parts, answers); !ok || got != want {
		t.Errorf("joined %v %q, want %q", ok, got, want)
	}
	for _, broken := range []string{"The stop.", "The [1] stops.", "The [1] stops at [2] and [2].", "The [1] stops at [3].", "The [1] stops at 2]."} {
		answers[1] = broken
		if got, ok := JoinParts(parts, answers); ok {
			t.Errorf("%q joined as %q", broken, got)
		}
	}
	for in, out := range map[string]string{"The bus": "the bus", "EU [1]": "EU [1]", "I go": "I go", "[1] The": "[1] The", "Über": "über", "": ""} {
		if got := lowerFirst(in); got != out {
			t.Errorf("%q in lower case %q, want %q", in, got, out)
		}
	}
}

// TestEveryModelReadsSpans: every pair of languages a model serves has the
// words for a stretch and for a span of time.
func TestEveryModelReadsSpans(t *testing.T) {
	for name, m := range Models {
		r := readings[[2]string{m.Src, m.Tgt}]
		if !slices.ContainsFunc(r, func(r reading) bool { return r.stretch }) || !slices.ContainsFunc(r, func(r reading) bool { return !r.stretch }) {
			t.Errorf("%s: %d spans, a kind of them missing", name, len(r))
		}
	}
	if (spanWords{key: "none"}).wordsIn("en") != "" {
		t.Error("words for no span")
	}
}
