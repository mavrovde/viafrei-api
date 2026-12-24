package translation

import (
	"maps"
	"regexp"
	"slices"
	"strings"
)

// A traffic message is no prose (#105 E1): it says where it is
// ("A70 Schweinfurt/Werneck Richtung Bamberg", "zwischen Haßfurt und
// Knetzgau") and then lists what happens ("Gefahr durch defekten LKW,
// Standstreifen blockiert, bis 16:30 Uhr"). Read as one sentence, every
// place and every list of the same few phrases is a sentence nobody has
// translated before: the message is shown pending although each of its
// phrases was translated an hour ago for the next motorway. And the towns
// its row does not name go to the machine as words, which translates them
// ("Bogen" becomes an arch).
//
// So the message is read as it is written. Its place is read by the
// template table, names kept, the connectors in the language's words. Each
// phrase of the list is read by the table or, if the table does not hold
// it, is a sentence of its own for the machine and the cache. The
// publisher's sentences after the list stay whole. What says for certain
// where the place ends is the publisher's line break or a phrase of the
// table; a message that has neither is planned as one text, as before.

// MessagePlanOf plans a message's note for lang from its lines, each
// through the entry rule: TextPlanOf, but for the place and the phrases
// of a traffic message, which are planned one by one. A first sentence the
// table reads whole is planned as TextPlanOf plans it, unless it took a
// road's word for a name ("... und Saalhaupt Fahrbahn auf 1: lane
// narrowing"): then only if the message cannot be read better.
func MessagePlanOf(lines []string, lang string, names NameSet) Plan {
	note := strings.Join(lines, " ")
	names = withDetourSigns(names, note)
	p := TextPlanOf(note, lang, names)
	pack, ok := PackOf(lang)
	if !ok || len(p.Sentences) == 0 {
		return p
	}
	if first := &p.Sentences[0]; first.Templated {
		en, _ := TemplateOf(first.De, "en")
		if !roadWord.MatchString(en) {
			return p
		}
		if s := closureFirst(first.De, lang, pack); s != nil {
			return Plan{Lang: lang, Sentences: append(s, p.Sentences[1:]...)}
		}
	}
	if n := placeLines(lines); n > 0 {
		head, list := alsoPlace(Normalise(strings.Join(lines[:n], " ")), Normalise(lines[n]))
		q := planPlace(head, lang, pack)
		q.add(": ", planList(splitClauses(list), lang, names, pack))
		// lines after the list that are phrases too ("(streckenweise
		// stockender Verkehr)"), then the publisher's sentences
		for n++; n < len(lines); n++ {
			s, _ := phraseAt([]string{Normalise(lines[n])}, 0, lang, pack)
			if s == nil {
				break
			}
			q.add(" ", Plan{Sentences: s})
		}
		q.add(" ", TextPlanOf(strings.Join(lines[n:], " "), lang, names))
		return q
	}
	head, phrases, rest, ok := placeBefore(p.Sentences[0].De, lang, pack)
	if !ok {
		return p
	}
	q := planPlace(head, lang, pack)
	q.add(": ", planList(phrases, lang, names, pack))
	q.add(", ", TextPlanOf(rest, lang, names))
	q.add(" ", Plan{Sentences: p.Sentences[1:]})
	return q
}

// opposite is a German word for the other direction or carriageway
// ("Gegenrichtung", "Gegenfahrbahn") left in what the table read.
var opposite = regexp.MustCompile(`(?i)(?:^|[^\p{L}])gegen\p{L}`)

// TextPlanOf plans a message as one text: GlossaryPlanOf, but a sentence the
// table read with the opposite direction taken for a name ("in
// Gegenrichtung: closed") goes to the machine whole: its answer would put
// the closure on the wrong side of the road.
func TextPlanOf(text, lang string, names NameSet) Plan {
	p := GlossaryPlanOf(text, lang, names)
	for i := range p.Sentences {
		s := &p.Sentences[i]
		if !s.Templated {
			continue
		}
		if en, _ := TemplateOf(s.De, "en"); opposite.MatchString(en) {
			s.Template, s.Templated = "", false
		}
	}
	return p
}

// detourSign is the number of a signed detour ("U88"), a road's name on its
// signs.
var detourSign = regexp.MustCompile(`\bU ?\d{1,3}\b`)

// withDetourSigns are the names and the note's detour signs, which its row
// never names: a number the machine must not touch.
func withDetourSigns(names NameSet, note string) NameSet {
	signs := detourSign.FindAllString(note, -1)
	if len(signs) == 0 {
		return names
	}
	out := NameSet{}
	maps.Copy(out, names)
	for _, s := range signs {
		out[s] = true
	}
	return out
}

// add appends the sentences of q, the first joined to p by join.
func (p *Plan) add(join string, q Plan) {
	if len(q.Sentences) == 0 {
		return
	}
	q.Sentences[0].Join = join
	p.Sentences = append(p.Sentences, q.Sentences...)
}

// Under is p with q, planned as a text of its own, on the line under it: q
// alone when p says nothing.
func (p Plan) Under(q Plan) Plan {
	p.Sentences = slices.Clone(p.Sentences)
	join := "\n"
	if len(p.Sentences) == 0 {
		join = ""
	}
	p.add(join, q)
	return p
}

// placeLines is how many of a message's lines say where it is, 0 when that
// is not certain or no line follows them: the road, town or street, then at
// least one line that begins with a connector ("zwischen", "in Höhe",
// "Ausfahrt"), each read whole as a place. A first line alone may as well
// be the publisher's word for what happens ("Deckenerneuerung"), no name.
func placeLines(lines []string) int {
	if len(lines) < 3 || !isPlace(lines[0]) {
		return 0
	}
	n := 1
	for n < len(lines) && isPlace(lines[n]) && isConnectorAt(strings.Split(Normalise(lines[n]), " "), 0) {
		n++
	}
	if n == 1 || n == len(lines) {
		return 0
	}
	return n
}

// isPlace tells whether a line is read whole as a place. The words of a
// pack do not decide it, so any pack answers; the English one leaves no
// German word but the names, so a road's word left in it was taken for one
// ("Lohmar auf der Gegenfahrbahn") and the line is no place.
func isPlace(line string) bool {
	en, ok := placeIn(Normalise(line), roadText.packs["en"])
	return ok && !roadWord.MatchString(en)
}

// roadWord is a German word for a part of the road or for what happens on
// it, at the end of a word: a name that ends in one is none for certain. A
// street called so ("Horner Rampe") is only asked of the machine.
var roadWord = regexp.MustCompile(`(?i)(?:(?:^|[^\p{L}])gegen\p{L}*|fahrbahn|spur|streifen|rampe|stelle|(?:aus|ein|auf|ab|über|zu)fahrt|fahrtrichtung|überleitung|sperrung|arbeit|(?:hoch|tief|neu|aus|um|leitungs|straßen|brücken)bau|kreuzung|einmündung|ampel| an de[rmn] \p{L}*brücke)(?:en|n|e)?(?:[^\p{L}]|$)`)

// closures are the words for a closure that may stand before a place
// ("Straßensperrung Mülhauser Straße Baustelle"): no part of its name.
var closures = []string{"Straßensperrung ", "Teilsperrung ", "Brückensperrung "}

// closureFirst is a sentence that begins with a closure and is read whole
// by the table without it: the closure, then the sentence. Nil when it is
// not so.
func closureFirst(de, lang string, p Pack) []Sentence {
	for _, c := range closures {
		rest, found := strings.CutPrefix(de, c)
		closure, held := phraseAt([]string{strings.TrimSpace(c)}, 0, lang, p)
		en, read := TemplateOf(rest, "en")
		if found && held > 0 && read && !roadWord.MatchString(en) {
			t, _ := TemplateOf(rest, lang)
			return append(closure, Sentence{De: rest, Template: t, Templated: true, Join: ": "})
		}
	}
	return nil
}

// alsoPlace moves a connector that needs no name ("in beiden Richtungen")
// from the beginning of the list to the end of the place.
func alsoPlace(place, list string) (string, string) {
	w := strings.Split(list, " ")
	if c, ok := findConnector(roadText.alone, w, 0); ok && len(w) > len(c.words) {
		return place + " " + strings.Join(w[:len(c.words)], " "), strings.Join(w[len(c.words):], " ")
	}
	return place, list
}

// planPlace is a place isPlace reads, as a sentence of the table.
func planPlace(place, lang string, p Pack) Plan {
	t, _ := placeIn(place, p)
	return Plan{Lang: lang, Sentences: []Sentence{{De: place, Template: t, Templated: true}}}
}

// glue stands for a space inside a name while a place is read, so the name
// is one word of it; no normalised text holds one.
const glue = " "

var (
	// "Wörth an der Donau", "Aicha vorm Wald"
	// only: the words after the other prepositions are the landscapes such
	// names hold, for "auf der" and "in der" say where on the road it is
	nameWithin = regexp.MustCompile(`(\p{Lu}\S*) (?:(?:an|ob) (?:der|den|dem) \p{Lu}|(?:in der (?:Oberpfalz|Pfalz|Eifel|Heide|Rhön|Wetterau|Au)|vor der (?:Rhön|Höhe)|vorm Wald)(?:[^\p{L}]|$))`)
	// "Hilter a.T.W.", "Wörth a.d. Donau"
	nameShort = regexp.MustCompile(` (\p{Ll}\.\p{L}+\.(?:\p{L}+\.)*)`)
	// "Wiesbadener Kreuz": a proper name; "Kreuz Hilden" is a connector's
	nameCross = regexp.MustCompile(`(\p{Lu}\p{L}*er) (Kreuz|Dreieck)( |$)`)
	// "zwischen B286, Kissinger Straße und": the comma is inside the name
	firstEnd = regexp.MustCompile(`zwischen .*? und `)
)

// placeIn is a place in the pack's words (translateLocation), the names
// translateLocation cannot tell from words read as one word each. isPlace
// has refused a road's word among them.
func placeIn(place string, p Pack) (string, bool) {
	g := nameWithin.ReplaceAllStringFunc(place, func(m string) string {
		name := strings.TrimRight(m, " ")
		return strings.ReplaceAll(name, " ", glue) + m[len(name):]
	})
	g = nameShort.ReplaceAllString(g, glue+"$1")
	g = nameCross.ReplaceAllString(g, "$1"+glue+"$2$3")
	g = firstEnd.ReplaceAllStringFunc(g, func(m string) string { return strings.ReplaceAll(m, ", ", ","+glue) })
	out, ok := translateLocation(g, p)
	return strings.ReplaceAll(out, glue, " "), ok
}

// goesOn begins a clause that is no phrase of its own: it goes on with the
// clause before it.
var goesOn = regexp.MustCompile(`^(?:der|die|das|den|dem|des|dass|daß|deren|dessen|um|damit|weil|da|wenn|falls|sodass|so|und|oder|sowie|bzw\.|wo|wobei|welche[rsnm]?|jedoch|aber|sondern|ohne|statt)(?: |$)`)

// remark is a phrase with the publisher's remark in brackets after it.
var remark = regexp.MustCompile(`^(.*[^ (]) (\([^()]*\p{L}{2}[^()]*\))$`)

// planList plans a list of phrases, joined by ", ": each phrase the table
// holds from it (translatePhrase: up to three clauses, its own commas), any
// other clause as a sentence of its own, the clauses that go on with it
// too, a remark in brackets apart from its phrase.
func planList(clauses []string, lang string, names NameSet, p Pack) Plan {
	var out Plan
	for i := 0; i < len(clauses); {
		s, next := phraseAt(clauses, i, lang, p)
		if next == 0 {
			next = i + 1
			for next < len(clauses) && goesOn.MatchString(clauses[next]) {
				next++
			}
			s = planPhrase(strings.Join(clauses[i:next], ", "), lang, names, p)
		}
		out.add(", ", Plan{Sentences: s})
		i = next
	}
	return out
}

// phraseAt is the longest phrase that begins at clause i, of the template
// table or of the frequent ones (frequentPhrase), and the clause after it; 0
// when there is none.
func phraseAt(clauses []string, i int, lang string, p Pack) ([]Sentence, int) {
	for j := min(len(clauses), i+3); j > i; j-- {
		de := strings.Join(clauses[i:j], ", ")
		t, ok := translatePhrase(de, lang, p)
		if !ok {
			t, ok = frequentPhrase(de, lang, p)
		}
		if ok {
			return []Sentence{{De: de, Template: t, Templated: true}}, j
		}
	}
	return nil, 0
}

// planPhrase is a phrase the table does not hold: masked and keyed, its own
// translation when no word is left (wordless).
func planPhrase(de, lang string, names NameSet, p Pack) []Sentence {
	if m := remark.FindStringSubmatch(de); m != nil {
		var q Plan
		for _, part := range m[1:] {
			s, _ := phraseAt([]string{part}, 0, lang, p)
			if s == nil {
				s = planPhrase(part, lang, names, p)
			}
			q.add(" ", Plan{Sentences: s})
		}
		return q.Sentences
	}
	m := MaskTerms(de, names)
	s := Sentence{De: de, Masked: m, Key: Key(Normalise(m.Text))}
	if wordless(m.Text) {
		s.Template, s.Templated = Unmask(m.Text, m.Slots, lang)
	}
	return []Sentence{s}
}

// placeBefore reads a sentence written on one line: the place it begins
// with, the phrases of the table right after it, and the rest, which the
// table does not hold. The place must hold a connector and the first phrase
// follow it without a comma ("zwischen A und B Baustelle, gesperrt"): a
// capital word between them ("B Wartungsarbeiten, gesperrt") may be the
// publisher's word for what happens, and "Halbseitige" alone is no town.
// False when the sentence is not so.
func placeBefore(sentence, lang string, p Pack) (place string, phrases []string, rest string, ok bool) {
	clauses := splitClauses(sentence)
	for k := range clauses {
		tail := slices.Clone(clauses[k:])
		for at, r := range clauses[k] {
			if r != ' ' || !beginsPhrase(clauses[k][at+1:]) {
				continue
			}
			tail[0] = clauses[k][at+1:]
			n := 0
			for n < len(tail) {
				_, next := phraseAt(tail, n, lang, p)
				if next == 0 {
					break
				}
				n = next
			}
			if n == 0 || n < len(tail) && goesOn.MatchString(tail[n]) || !endsPlace(tail[0], lang, p) {
				continue
			}
			head := strings.TrimRight(strings.Join(slices.Concat(clauses[:k], []string{clauses[k][:at]}), ", "), ":")
			if hasConnector(head) && isPlace(head) {
				return head, tail[:n], strings.Join(tail[n:], ", "), true
			}
		}
	}
	return "", nil, "", false
}

// endsPlace tells whether a phrase may end a place on one line: any of the
// template table, and a frequent one of two words at least. A thing's word
// alone may be the place's own ("Richtung Bad Stein, gesperrt" is a town,
// no stone).
func endsPlace(clause, lang string, p Pack) bool {
	_, ok := translatePhrase(clause, lang, p)
	return ok || strings.Contains(clause, " ")
}

// beginsPhrase tells whether a phrase may begin the text, by its first
// word: read before the clauses are joined for every word.
func beginsPhrase(text string) bool {
	first, _, _ := strings.Cut(text, " ")
	return first != "" && (isDigit(rune(first[0])) || phraseStarts[strings.ToLower(first)])
}

// phraseStarts are the first words of the phrases, those of the template
// table and the frequent ones, in lower case; a phrase that begins with a
// value begins with a digit.
var phraseStarts = startsOf(roadText.compiled, thePhrases)

func startsOf(table []compiled, b *phraseBook) map[string]bool {
	out := map[string]bool{"gefahr": true, "ein": true, "eine": true, "einen": true}
	add := func(de string) {
		first, _, _ := strings.Cut(strings.ToLower(de), " ")
		out[first] = true
	}
	for _, c := range slices.Concat(table, b.phrases) {
		add(c.head)
	}
	for de := range b.things {
		add(de)
	}
	return out
}

// hasConnector tells whether a place holds a connector.
func hasConnector(place string) bool {
	w := strings.Split(place, " ")
	for i := range w {
		if isConnectorAt(w, i) {
			return true
		}
	}
	return false
}
