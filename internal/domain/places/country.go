package places

import (
	"regexp"
	"strings"
	"sync"

	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

// The countries a text may name beside a place. Their names are CLDR's
// (golang.org/x/text), in every language the API answers in; none is typed
// here.

// nameLanguages are the languages the API answers in, whose names of
// countries a text may use.
var nameLanguages = []language.Tag{language.German, language.English, language.Russian, language.Bulgarian, language.Ukrainian, language.Romanian, language.Turkish}

// homeRegion is the country the gazetteer holds.
var homeRegion = language.MustParseRegion("DE")

// countryFold is the fold a country's name is compared by: a name's, with the
// Turkish letter without a dot as the one with it, for its capital is the
// other's (MISIR).
func countryFold(name string) string {
	return strings.ReplaceAll(normalizeName(name), "ı", "i")
}

// countryNames are the folds of every country's names, true for the home
// country's. Codes are none of them: a two-letter one is a Land's short form
// too (BY, SH), a three-letter one a word (DOM, TOR).
var countryNames = sync.OnceValue(func() map[string]bool {
	out := map[string]bool{}
	for a := 'A'; a <= 'Z'; a++ {
		for b := 'A'; b <= 'Z'; b++ {
			r, err := language.ParseRegion(string([]rune{a, b}))
			if err != nil || !r.IsCountry() || r.Canonicalize() != r {
				continue
			}
			for _, l := range nameLanguages {
				name := display.Regions(l).Name(r)
				// "Myanmar (Birma)" is either name too.
				all := []string{name, inBrackets.ReplaceAllString(name, " ")}
				for _, n := range append(all, inBrackets.FindAllString(name, -1)...) {
					if f := countryFold(n); f != "" {
						out[f] = r == homeRegion
					}
				}
			}
		}
	}
	return out
})

// leadingArticle is the article a country's name may be said with ("The
// Netherlands", "die Schweiz").
var leadingArticle = regexp.MustCompile(`^(the|die|der|den|dem|das) `)

// countryOf reports whether a text is the name of a country, and of the
// home country. The word of a kind of place is none: English says "Sylt
// island", and German calls Iceland so.
func countryOf(text string) (home, ok bool) {
	fold := leadingArticle.ReplaceAllString(countryFold(text), "")
	for kind := range kindWords {
		if isKindWord(fold, kind) {
			return false, false
		}
	}
	names := countryNames()
	if home, ok = names[fold]; !ok {
		expanded, _ := transliterateDigraphs(fold)
		home, ok = names[expanded]
	}
	return home, ok
}

// countryOfCode reports whether what stands apart at the end of a text is the
// code of a country (UK, USA, CH), and of the home country. A Land's code or
// short form is none (BE, SA), nor a joining word; and three letters are one
// only written as one, for they may be a word (Köln, Dom).
func countryOfCode(code, text string) (home, ok bool) {
	code = strings.ReplaceAll(strings.TrimSpace(code), ".", "")
	if len(code) != 2 && len(code) != 3 || nameJoiners[strings.ToLower(code)] || landmarkKindOf(code) != nil {
		return false, false
	}
	if len(code) == 3 && code != strings.ToUpper(code) && text != strings.ToLower(text) {
		return false, false
	}
	if lands, _ := landsNamed(code, true); len(code) == 2 && lands != nil {
		return false, false
	}
	r, err := language.ParseRegion(code)
	if err != nil || !r.Canonicalize().IsCountry() {
		return false, false
	}
	return r.Canonicalize() == homeRegion, true
}

// endsBracketed is a text that ends in "(...)".
var endsBracketed = regexp.MustCompile(`^(.*\S)\s*\(([^()]+)\)[.\s]*$`)

// besideCountry splits a text that names a place and, set apart by a comma
// or in brackets, its country: "Wien, Österreich", "Krakow (Poland)"; a
// country's name may hold a comma or brackets itself. A label of ours is no
// such text.
func besideCountry(text string) (place string, home, ok bool) {
	if _, _, own := ownLabelName(text); own {
		return "", false, false
	}
	split := func(place, country string) bool {
		if home, ok = countryOf(country); !ok {
			home, ok = countryOfCode(country, text)
		}
		return ok && normalizeName(place) != ""
	}
	for i, c := range text {
		if c == ',' && split(text[:i], text[i+1:]) {
			return strings.TrimSpace(text[:i]), home, true
		}
	}
	if m := endsBracketed.FindStringSubmatch(strings.TrimSpace(text)); m != nil && split(m[1], m[2]) {
		return m[1], home, true
	}
	return "", false, false
}

// endsInCountry splits a text whose last words are a country's name with no
// mark before it ("Rom Germany", "Wien Österreich"), the longest such name.
func endsInCountry(text string) (place string, home, ok bool) {
	ws := strings.Fields(strings.TrimRight(strings.TrimSpace(text), "."))
	for i := 1; i < len(ws); i++ {
		if home, ok = countryOf(strings.Join(ws[i:], " ")); ok {
			return strings.TrimRight(strings.Join(ws[:i], " "), ","), home, true
		}
	}
	return "", false, false
}

// kindFolds are the folds of what German and English call each kind of place.
var kindFolds = sync.OnceValue(func() map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for kind, said := range kindWords {
		out[kind] = map[string]bool{normalizeName(said[1]): true}
		for _, w := range strings.Split(said[0], "/") {
			out[kind][normalizeName(w)] = true
		}
	}
	return out
})

// isKindWord reports whether a fold is what German or English calls a kind of
// place.
func isKindWord(fold, kind string) bool { return kindFolds()[kind][fold] }

// homeShort is the short form of the home country no register of names holds.
var homeShort = regexp.MustCompile(`(?i)^(.+?)[\s,]+brd[.\s]*$`)

// withoutHome is a text without the home country it ends in; false when it
// ends in none.
func withoutHome(text string) (string, bool) {
	if place, home, ok := besideCountry(text); ok && home {
		return place, true
	}
	if place, home, ok := endsInCountry(text); ok && home {
		return place, true
	}
	if m := homeShort.FindStringSubmatch(strings.TrimSpace(text)); m != nil {
		return strings.TrimSpace(m[1]), true
	}
	return "", false
}

// meansAbroad reports whether a text nothing here is named by names another
// country, or something in one with no mark between them ("Wien Österreich").
func meansAbroad(text string) bool {
	if home, ok := countryOf(text); ok {
		return !home
	}
	place, home, ok := endsInCountry(text)
	return ok && !home && !asksThing(place) && !attribute.MatchString(place)
}

// attribute is a word that says which one of what follows it is meant, so the
// two are one name: "Holsteinische Schweiz".
var attribute = regexp.MustCompile(`(?i)ische[nrms]?$`)
