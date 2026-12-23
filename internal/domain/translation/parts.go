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
//     and neighbours ("[4] [5]", "[2], [3]") written as one;
//   - then clause by clause (PartsOf), cut only at a sign the publisher
//     wrote.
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
	// between is what may stand between two neighbours: nothing, or a
	// space, a comma, a dash, a slash, a full stop or a sign of addition.
	between = regexp.MustCompile(`^[` + jsSpaceClass + `.,/+&–—-]{0,3}$`)
	// apart is a space or a comma in it.
	apart = regexp.MustCompile(`[` + jsSpaceClass + `,]`)
	// clauseEnd is a sign that ends a clause, with the spaces around it (a
	// dash, a slash, a bar or a dot only between spaces), or a remark in
	// brackets with those around it, read whole so that nothing inside it
	// is a cut.
	clauseEnd = regexp.MustCompile(`[,;:] +| +[-–—/|·] +|( *\()([^()]*)(\) *)`)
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
		if len(c.holes) > 1 {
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

// neighbours is the part with neighbouring placeholders as one, so a list
// of names ("in [1], [2] und [3]") is never cut inside: its verb stands
// after it. A number after a space or a comma is no neighbour, for it
// counts the word that follows ("[1], [2] Fahrstreifen gesperrt").
func (p Part) neighbours(kinds []SlotKind) Part {
	var runs [][]int
	for _, m := range placeholder.FindAllStringIndex(p.Text, -1) {
		if n := len(runs); n > 0 {
			gap := p.Text[runs[n-1][1]:m[0]]
			if between.MatchString(gap) && (!apart.MatchString(gap) || p.kindOf(p.Text[m[0]:m[1]], kinds) != SlotNumber) {
				runs[n-1][1] = m[1]
				continue
			}
		}
		runs = append(runs, m)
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

// PartsOf is a whole sentence (WholePart) cut into clauses, neighbours kept
// together while they hold at most most placeholders between them. A clause
// that holds more by itself stays whole, and a remark in brackets is one of
// its own when it holds a placeholder, else it stays in its clause. Nil when
// there is nowhere to cut.
func PartsOf(whole Part, most int) []Part {
	var parts []Part
	add := func(join, text string, apart bool) {
		n := len(placeholder.FindAllString(text, -1))
		if len(parts) > 0 && !apart {
			if last := &parts[len(parts)-1]; last.Slots+n <= most {
				last.Text += join + text
				last.Slots += n
				return
			}
		}
		parts = append(parts, Part{Text: text, Slots: n, join: join})
	}
	join, at, apart := "", 0, false
	for _, c := range clauseEnd.FindAllStringSubmatchIndex(whole.Text, -1) {
		if c[2] < 0 {
			add(join, whole.Text[at:c[0]], apart)
			join, at, apart = whole.Text[c[0]:c[1]], c[1], false
			continue
		}
		if remark := whole.Text[c[4]:c[5]]; placeholder.MatchString(remark) {
			add(join, whole.Text[at:c[0]], apart)
			add(whole.Text[c[2]:c[3]], remark, true)
			join, at, apart = whole.Text[c[6]:c[7]], c[1], true
		}
	}
	add(join, whole.Text[at:], apart)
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

// Asks tells whether the part holds a word for the machine; one that holds
// none is its own translation.
func (p Part) Asks() bool { return !wordless(p.Text) }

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
