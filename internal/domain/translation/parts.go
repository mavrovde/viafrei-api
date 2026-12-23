package translation

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A Part is a masked sentence, or a clause of one, written with fewer
// placeholders than the sentence holds, for a sentence the machine breaks
// in every form (#105 E1). A model copies one or two placeholders well and
// begins to drop them at three, so the sentence is asked again with fewer:
//
//   - whole (WholePart), a stretch or a span of time the template table has
//     words for ("vom [2] bis [3]", "zwischen [1] und [2]") written as one
//     placeholder and filled back with the table's words in the language,
//     and neighbours ("[4] [5]", a list "[1], [2] und [3]") written as one;
//   - then clause by clause (PartsOf), cut only at a sign after which
//     something of its own begins, never at a comma.
//
// Like a Form it is only the wire to the translator: the key and the row
// are the whole sentence's, and the joined answer is checked like any other.
type Part struct {
	// Text is what the machine is asked, its placeholders numbered from
	// [1] in the order they occur, and Slots how many it holds.
	Text  string
	Slots int
	// stands is what each placeholder of Text stands for, in the
	// sentence's own placeholders; join what stands between the part
	// before and this one; capital whether the sentence begins with a
	// capital letter, which only its first part may tell.
	stands  []string
	join    string
	capital bool
}

var (
	// tight is what may stand between any two neighbours, and spaced what
	// may between two where the second is no number. A comma and a full
	// stop are neither: a clause may end there ("endet in [2], [3]
	// entfällt"). Nor is a dash between spaces, but from one date to
	// another (dateDash).
	tight    = regexp.MustCompile(`^[/+&–—-]?$`)
	spaced   = regexp.MustCompile(`^ (?:[/+&] )?$`)
	dateDash = regexp.MustCompile(`^ [–—-] $`)
	// nameList is a list written out to its last name, the only place where
	// a comma joins neighbours.
	nameList = regexp.MustCompile(`\[\d+\](?:, \[\d+\])+,? (?:und|oder|sowie|and|or) \[\d+\]`)
	// clauseEnd is a sign a clause may end at, with the spaces around it,
	// or a remark in brackets, read whole so that nothing in it is a cut.
	clauseEnd = regexp.MustCompile(`\([^()]*\)|[;:] +| +[-–—] +`)
	// lastRemark is a remark in brackets that ends its clause.
	lastRemark = regexp.MustCompile(`^(.*[^ ])( *\()([^()]+)(\)[^\pL\pN(\[]*)$`)
	// denies is a word that turns or narrows what stands before it, in the
	// languages the models read.
	denies = regexp.MustCompile(`(?i)(?:^|[^\pL])(?:nicht\pL*|kein\pL*|nie|niemals|nirgends|weder|ohne|außer|ausgenommen|nur|not|no|none|never|nowhere|neither|nor|cannot|\pL+n['’]t|without|except|only)(?:[^\pL]|$)`)
	// lowerEnd is a last word in lower case: in German the verb, or the
	// part of it, a clause was waiting for ("... wird umgeleitet").
	lowerEnd = regexp.MustCompile(`(?:^|[^\pL])\p{Ll}\pL*[^\pL\pN\[\]]*$`)
	// spanHole is a hole of a phrase, with its type or without.
	spanHole = regexp.MustCompile(`\{(\w+)(?::\w+)?\}`)
)

// spanWords is a phrase of the tables made of nothing but its holes and what
// joins them: its key and one wording of it. Its holes are dates and times,
// or, in a stretch, anything.
type spanWords struct {
	key, words string
	stretch    bool
}

// stretchKey is the key of a pack's words for a stretch, and stretchDe their
// German, which the template table reads word by word and does not hold.
const (
	stretchKey = "between"
	stretchDe  = "zwischen {a} und {b}"
)

// spansDe are the German spans of the tables, those of the most holes
// first.
var spansDe = func() []spanWords {
	var out []spanWords
	for _, c := range slices.Concat(roadText.compiled, thePhrases.phrases) {
		// "bis voraussichtlich" is no plain span: the table leaves the
		// "expected" out
		if len(c.holes) > 1 && !strings.Contains(c.de, "voraussichtlich") {
			out = append(out, spanWords{key: c.key, words: c.de})
		}
	}
	slices.SortStableFunc(out, func(a, b spanWords) int { return strings.Count(b.words, "{") - strings.Count(a.words, "{") })
	return append(out, spanWords{stretchKey, stretchDe, true})
}()

// wordsIn are the span's words in a language; empty when it has none.
func (s spanWords) wordsIn(lang string) string {
	if s.stretch {
		return roadText.packs[lang].Loc[s.key]
	}
	return thePhrases.words[lang][s.key]
}

// reading is one span as it is read in the language a model translates
// from and written in the one it translates into.
type reading struct {
	re      *regexp.Regexp
	into    string
	stretch bool
}

// readings are the spans of each pair of languages a model serves.
var readings = func() map[[2]string][]reading {
	out := map[[2]string][]reading{}
	for _, m := range Models {
		pair := [2]string{m.Src, m.Tgt}
		seen := map[string]bool{}
		for _, s := range spansDe {
			from, into := s.words, s.wordsIn(m.Tgt)
			if m.Src != "de" {
				from = s.wordsIn(m.Src)
			}
			if from == "" || into == "" || seen[from] {
				continue
			}
			seen[from] = true
			out[pair] = append(out[pair], reading{readSpan(from), into, s.stretch})
		}
	}
	return out
}()

// readSpan is a span's words as an expression, its first letter in either
// case, each hole a placeholder captured by the hole's name.
func readSpan(words string) *regexp.Regexp {
	var src strings.Builder
	if r, n := utf8.DecodeRuneInString(words); unicode.IsLetter(r) {
		src.WriteString(`\b[` + string(unicode.ToLower(r)) + string(unicode.ToUpper(r)) + `]`)
		words = words[n:]
	}
	last := 0
	for _, m := range spanHole.FindAllStringSubmatchIndex(words, -1) {
		src.WriteString(regexp.QuoteMeta(words[last:m[0]]))
		src.WriteString(`(?P<` + words[m[2]:m[3]] + `>\[\d{1,3}\])`)
		last = m[1]
	}
	src.WriteString(regexp.QuoteMeta(words[last:]))
	return regexp.MustCompile(src.String())
}

// WholePart is the masked sentence as one part, as the model m is asked for
// it; kinds are what its placeholders stand for.
func WholePart(masked string, kinds []SlotKind, m Model) Part {
	p := Part{Text: masked}
	first, _ := utf8.DecodeRuneInString(masked)
	p.capital = unicode.IsUpper(first)
	p = p.regroup(placeholder.FindAllStringIndex(p.Text, -1), func(one string) string { return one })
	for _, r := range readings[[2]string{m.Src, m.Tgt}] {
		p = p.regroup(r.re.FindAllStringIndex(p.Text, -1), func(found string) string { return p.spanned(r, found, kinds) })
	}
	return p.neighbours(kinds)
}

// kindOf is what a placeholder of the part stands for; empty when it stands
// for more than one of the sentence's.
func (p Part) kindOf(one string, kinds []SlotKind) SlotKind {
	for i, k := range kinds {
		if p.fill(one) == "["+strconv.Itoa(i+1)+"]" {
			return k
		}
	}
	return ""
}

// neighbours is the part with neighbouring placeholders as one. A number
// after a space is no neighbour, for it counts the word that follows ("[1]
// [2] Fahrstreifen gesperrt").
func (p Part) neighbours(kinds []SlotKind) Part {
	lists := nameList.FindAllStringIndex(p.Text, -1)
	kind := func(m []int) SlotKind { return p.kindOf(p.Text[m[0]:m[1]], kinds) }
	joined := func(a, b []int) bool {
		gap := p.Text[a[1]:b[0]]
		switch {
		case tight.MatchString(gap):
			return true
		case spaced.MatchString(gap):
			return kind(b) != SlotNumber
		case dateDash.MatchString(gap):
			return kind(a) == SlotDateTime && kind(b) == SlotDateTime
		}
		return gap == ", " && kind(a) == SlotName && kind(b) == SlotName &&
			slices.ContainsFunc(lists, func(l []int) bool { return l[0] <= a[0] && b[1] <= l[1] })
	}
	var runs [][]int
	var before []int
	for _, m := range placeholder.FindAllStringIndex(p.Text, -1) {
		if before != nil && joined(before, m) {
			runs[len(runs)-1][1] = m[1]
		} else {
			runs = append(runs, slices.Clone(m))
		}
		before = m
	}
	return p.regroup(runs, p.fill)
}

// spanned is what a span found in the part stands for: its words in the
// language it is translated into; empty when a hole that takes a date holds
// something else.
func (p Part) spanned(r reading, found string, kinds []SlotKind) string {
	m := r.re.FindStringSubmatch(found)
	ok := true
	out := spanHole.ReplaceAllStringFunc(r.into, func(h string) string {
		one := m[r.re.SubexpIndex(strings.Trim(h, "{}"))]
		ok = ok && (r.stretch || p.kindOf(one, kinds) == SlotDateTime)
		return p.fill(one)
	})
	if !ok {
		return ""
	}
	return out
}

// regroup is the part with each piece of its text at the places found
// written as one placeholder that stands for what as says of it, a piece as
// says nothing of left as it is, and every placeholder numbered anew.
func (p Part) regroup(found [][]int, as func(string) string) Part {
	out := p
	out.stands = nil
	var text strings.Builder
	rest := func(s string) {
		text.WriteString(placeholder.ReplaceAllStringFunc(s, func(one string) string { return out.stand(p.fill(one)) }))
	}
	last := 0
	for _, m := range found {
		stand := as(p.Text[m[0]:m[1]])
		if stand == "" {
			continue
		}
		rest(p.Text[last:m[0]])
		text.WriteString(out.stand(stand))
		last = m[1]
	}
	rest(p.Text[last:])
	out.Text, out.Slots = text.String(), len(out.stands)
	return out
}

// stand is the part's next placeholder, standing for what.
func (p *Part) stand(what string) string {
	p.stands = append(p.stands, what)
	return "[" + strconv.Itoa(len(p.stands)) + "]"
}

// fill is a text of the part's placeholders in those they stand for.
func (p Part) fill(text string) string {
	if p.stands == nil {
		return text
	}
	return placeholder.ReplaceAllStringFunc(text, func(one string) string { return p.stands[number(placeholder, one)-1] })
}

// piece is a piece of a sentence's text and what stands before it.
type piece struct{ join, text string }

// PartsOf is a whole sentence (WholePart) cut into clauses, neighbours kept
// together while they hold at most most placeholders between them. Its
// signs are a semicolon, a colon, its only dash between spaces and the
// brackets of a remark that ends a clause and holds a placeholder. A cut is
// made only where what follows is something of its own (standsAlone): a
// clause cut off from its verb or its "nicht" would say the opposite. A
// clause that holds more placeholders by itself stays whole. Nil when there
// is nowhere to cut.
func PartsOf(whole Part, most int) []Part {
	var parts []Part
	for _, c := range clausesOf(whole.Text) {
		for i, x := range remarkOf(c) {
			n := len(placeholder.FindAllString(x.text, -1))
			if len(parts) > 0 && i == 0 {
				if last := &parts[len(parts)-1]; last.Slots+n <= most && !strings.Contains(last.join, ")") {
					last.Text += x.join + x.text
					last.Slots += n
					continue
				}
			}
			parts = append(parts, Part{Text: x.text, Slots: n, join: x.join})
		}
	}
	if len(parts) == 1 {
		return nil
	}
	for i := range parts {
		text := parts[i].Text
		parts[i].Text = placeholder.ReplaceAllStringFunc(text, func(one string) string { return parts[i].stand(whole.fill(one)) })
	}
	parts[0].capital = whole.capital
	return parts
}

// clausesOf are a text's clauses. They are read from the end, so a piece
// that does not stand alone takes the one before it with it.
func clausesOf(text string) []piece {
	signs := slices.DeleteFunc(clauseEnd.FindAllStringIndex(text, -1), func(m []int) bool { return text[m[0]] == '(' })
	isDash := func(m []int) bool { return !strings.ContainsAny(text[m[0]:m[1]], ";:") }
	dashes := 0
	for _, m := range signs {
		if isDash(m) {
			dashes++
		}
	}
	var out []piece
	end := len(text)
	for i := len(signs) - 1; i >= 0; i-- {
		m := signs[i]
		start := 0
		if i > 0 {
			start = signs[i-1][1]
		}
		head, tail := text[start:m[0]], text[m[1]:end]
		// two dashes put something in, and the clause goes on after it; and
		// a clause that ends in a small word before a dash or a colon may
		// still wait for its verb ("wird - ...")
		if isDash(m) && dashes > 1 || bracketOpen(text[:m[0]]) || text[m[0]] != ';' && lowerEnd.MatchString(head) || !standsAlone(tail) {
			continue
		}
		out = append(out, piece{text[m[0]:m[1]], tail})
		end = m[0]
	}
	out = append(out, piece{"", text[:end]})
	slices.Reverse(out)
	return out
}

// bracketOpen tells whether a text ends inside brackets.
func bracketOpen(text string) bool { return strings.Count(text, "(") != strings.Count(text, ")") }

// standsAlone tells whether a text after a sign is something of its own: it
// holds no word at all, or it begins with a capital letter, does not end in
// a small word (a verb the clause before may wait for), and denies
// nothing.
func standsAlone(text string) bool {
	if wordless(text) {
		return true
	}
	first, _ := utf8.DecodeRuneInString(text)
	return unicode.IsUpper(first) && !lowerEnd.MatchString(text) && !denies.MatchString(text)
}

// remarkOf is a clause and the remark in brackets it ends with, when that
// holds a placeholder and stands alone; else the clause.
func remarkOf(c piece) []piece {
	m := lastRemark.FindStringSubmatch(c.text)
	if m == nil || !placeholder.MatchString(m[3]) || !standsAlone(m[3]) || bracketOpen(m[1]) {
		return []piece{c}
	}
	return []piece{{c.join, m[1]}, {m[2], m[3]}, {m[4], ""}}
}

// HasWord tells whether a masked text holds a letter outside its
// placeholders.
func HasWord(masked string) bool { return !wordless(masked) }

// Asks tells whether the part holds a word for the machine; one that holds
// none is its own translation.
func (p Part) Asks() bool { return HasWord(p.Text) }

// JoinParts is the sentence's translation from the translation of each of
// its parts, in the sentence's placeholders again; false when an answer
// does not carry each placeholder of its part exactly once. What the machine
// adds because it takes a clause for a sentence is taken back: a full stop
// at its end, a capital at its beginning.
func JoinParts(parts []Part, answers []string) (string, bool) {
	var out strings.Builder
	for i, p := range parts {
		a := answers[i]
		if !PlaceholdersIntact(a, p.Slots) {
			return "", false
		}
		if !strings.HasSuffix(p.Text, ".") {
			a = strings.TrimSuffix(a, ".")
		}
		if first, _ := utf8.DecodeRuneInString(p.Text); unicode.IsLower(first) {
			a = lowerFirst(a)
		}
		a = p.fill(a)
		if p.capital {
			first, n := utf8.DecodeRuneInString(a)
			a = string(unicode.ToUpper(first)) + a[n:]
		}
		out.WriteString(p.join + a)
	}
	return out.String(), true
}

// lowerFirst is the text with its first letter in lower case, unless the
// letter after it is a capital too or none follows ("EU", "I").
func lowerFirst(s string) string {
	first, n := utf8.DecodeRuneInString(s)
	if next, _ := utf8.DecodeRuneInString(s[n:]); !unicode.IsUpper(first) || !unicode.IsLower(next) {
		return s
	}
	return string(unicode.ToLower(first)) + s[n:]
}
