package translation

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// The safety glossary (#105 B): the words of a road message a wrong
// translation makes a safety problem (a closure, a jam, an accident, a
// danger, ice, fog, a wrong-way driver) are never left to the machine
// translation. Each is one term of glossary.json: its German words and its
// word in every language the road text serves, pinned by a test, so a
// changed term goes red. A sentence's glossary words are masked as term
// slots before it goes to the machine and filled back term by term; a
// term carried from the phrase table ("phrase": true) is the table's own
// word for it, so a sentence reads the same whether the table or the
// machine translated it.

//go:embed glossary.json
var glossaryJSON []byte

// Term is one term of the glossary: its key, its German words and its
// word in each language.
type Term struct {
	Key    string            `json:"key"`
	De     []string          `json:"de"`
	Phrase bool              `json:"phrase"`
	Terms  map[string]string `json:"terms"`
}

type glossaryFile struct {
	Terms []Term `json:"terms"`
}

// glossary is the loaded glossary: its terms, each German word's term,
// and the expression that finds the German words, the longest first.
type glossary struct {
	terms []Term
	byDe  map[string]*Term
	re    *regexp.Regexp
}

// loadGlossary reads the glossary: every term's German words unique and
// non-empty, and its word in exactly the languages the packs serve, none
// empty and none a code's shape (a raw DATEX II code is never a word).
func loadGlossary(raw []byte, packs map[string]Pack) (*glossary, error) {
	var f glossaryFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, err
	}
	if len(f.Terms) == 0 {
		return nil, errors.New("glossary: no term")
	}
	g := &glossary{byDe: map[string]*Term{}}
	var words []string
	for i := range f.Terms {
		t := &f.Terms[i]
		if len(t.De) == 0 || len(t.Terms) != len(packs) {
			return nil, fmt.Errorf("glossary: %s: %d German words, %d languages of %d", t.Key, len(t.De), len(t.Terms), len(packs))
		}
		for lang, w := range t.Terms {
			if _, ok := packs[lang]; !ok || strings.TrimSpace(w) == "" || codeShape.MatchString(w) {
				return nil, fmt.Errorf("glossary: %s: %s %q", t.Key, lang, w)
			}
		}
		for _, de := range t.De {
			if de == "" || g.byDe[de] != nil {
				return nil, fmt.Errorf("glossary: %s: German word %q empty or twice", t.Key, de)
			}
			g.byDe[de] = t
			words = append(words, regexp.QuoteMeta(de))
		}
	}
	// The longest first: Staugefahr is one term, not Stau and a remainder.
	slices.SortStableFunc(words, func(a, b string) int { return len(b) - len(a) })
	g.terms = f.Terms
	g.re = regexp.MustCompile(strings.Join(words, "|"))
	return g, nil
}

// codeShape is a DATEX II code's shape: a lower-case word with an
// upper-case letter inside (roadworks codes such as maintenanceWorks).
var codeShape = regexp.MustCompile(`^\p{Ll}+\p{Lu}`)

func mustGlossary(raw []byte, packs map[string]Pack) *glossary {
	g, err := loadGlossary(raw, packs)
	if err != nil {
		panic(err)
	}
	return g
}

var theGlossary = mustGlossary(glossaryJSON, roadText.packs)

// Glossary is every term of the glossary, in its order.
func Glossary() []Term { return slices.Clone(theGlossary.terms) }

// termSpans are the glossary's German words in a sentence, whole words
// only: neither a letter nor a digit right before or after one.
func (g *glossary) termSpans(text string) []span {
	var out []span
	for _, m := range g.re.FindAllStringIndex(text, -1) {
		before, _ := utf8.DecodeLastRuneInString(text[:m[0]])
		after, _ := utf8.DecodeRuneInString(text[m[1]:])
		if isLetterOrDigit(before) || isLetterOrDigit(after) {
			continue
		}
		out = append(out, span{m[0], m[1], SlotTerm})
	}
	return out
}

// termIn is a term slot's word in lang: the term its German word names.
func termIn(de, lang string) string { return theGlossary.byDe[de].Terms[lang] }

// TermsOf are the glossary's terms of a text in lang, in the order they
// occur, each once, and whether the text holds a word outside the
// glossary (a name, a value or the publisher's other words): those stay
// the publisher's German and are left out of a translated page, which
// names that once.
func TermsOf(text, lang string) ([]string, bool) {
	out := []string{}
	var rest strings.Builder
	last := 0
	for _, s := range theGlossary.termSpans(text) {
		if t := termIn(text[s.start:s.end], lang); !slices.Contains(out, t) {
			out = append(out, t)
		}
		rest.WriteString(text[last:s.start])
		last = s.end
	}
	rest.WriteString(text[last:])
	outside := strings.ContainsFunc(rest.String(), isLetterOrDigit)
	return out, outside
}
