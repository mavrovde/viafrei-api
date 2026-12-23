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

// TestASentenceIsCutAtItsSignsOnly (#105 E1): clauses are kept together up
// to the limit, which moves the cuts; a remark in brackets is apart only
// when it holds a placeholder; a clause over the limit stays whole.
func TestASentenceIsCutAtItsSignsOnly(t *testing.T) {
	const long = "Die [1] ist gesperrt, eine Umleitung über [2] ist da; Busse halten an [3]: bitte warten - Ende [4]"
	for _, k := range []struct {
		name, masked string
		most         int
		asked        []string
	}{
		{"two at a time", long, 2, []string{"Die [1] ist gesperrt, eine Umleitung über [2] ist da", "Busse halten an [1]: bitte warten - Ende [2]"}},
		{"one at a time", long, 1, []string{"Die [1] ist gesperrt", "eine Umleitung über [1] ist da", "Busse halten an [1]: bitte warten", "Ende [1]"}},
		{"all at a time", long, 4, nil},
		{"no sign", "Die [1] an [2] bei [3] ruht.", 2, nil},
		{"a clause over the limit", "Die [1] an [2] bei [3] ruht, Ende [4].", 2, []string{"Die [1] an [2] bei [3] ruht", "Ende [1]."}},
		{"a remark with a value", "Die [1] an [2] ruht (Stand [3]).", 2, []string{"Die [1] an [2] ruht", "Stand [1]", "."}},
		{"a remark without one", "Die [1] an [2] (alt, neu) ruht, Ende [3]", 2, []string{"Die [1] an [2] (alt, neu) ruht", "Ende [1]"}},
		{"signs inside a word or a remark", "Nord/Süd-Tor 8:30, siehe (a, [1]) da", 2, []string{"Nord/Süd-Tor 8:30, siehe", "a, [1]", "da"}},
	} {
		if got := textsOf(PartsOf(WholePart(k.masked, nil, deEn), k.most)); !slices.Equal(got, k.asked) {
			t.Errorf("%s: %q, want %q", k.name, got, k.asked)
		}
	}
}

// TestPartsAreJoinedInTheSentencesPlaceholders: the signs between the parts
// are the publisher's; what the machine adds to a clause is taken back; and
// an answer that drops, doubles or invents a placeholder of its part joins
// nothing.
func TestPartsAreJoinedInTheSentencesPlaceholders(t *testing.T) {
	parts := PartsOf(WholePart("Ab [1] ist die [2] zu, die [3] hält an [4] (EU [5]).", nil, deEn), 2)
	if got := textsOf(parts); !slices.Equal(got, []string{"Ab [1] ist die [2] zu", "die [1] hält an [2]", "EU [1]", "."}) {
		t.Fatalf("parts %q", got)
	}
	if !parts[2].Asks() || parts[3].Asks() {
		t.Error("a part without a word is asked, or one with a word is not")
	}
	answers := []string{"From [1] the [2] is closed.", "The [2] is where [1] stops.", "EU [1]", "."}
	const want = "From [1] the [2] is closed, the [4] is where [3] stops (EU [5])."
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
