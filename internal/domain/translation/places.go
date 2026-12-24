package translation

import (
	_ "embed"
	"regexp"
	"slices"
	"strings"
)

// One phrase is one template: whatever varies in it is a placeholder. A
// message's row names some of its places, and MaskTerms masks those and what
// has the shape of a name; a town the row does not name stayed a word, so the
// same phrase was kept in several cuts ("between [2] and [3]" beside "between
// [2] and Gesmold"), and the machine took a town for a word ("Bogen", an
// arch). MaskPlaces masks the towns of the register too, the streets written
// in two words, and the name after a word that a place always follows.

// placesFile holds the names of the municipalities, one a line, the lines
// that begin with # its source and terms.
//
//go:embed places.txt
var placesFile string

// notPlacesFile holds the reviewed words that are no place where a text
// stands them alone, one a line, though a town is called so ("Halle",
// "Nebel") or they follow a word a place follows ("Richtung Innenstadt").
//
//go:embed not_places.txt
var notPlacesFile string

// notPlaces and thePlaces are the two files read; a town's name without its
// river or region is a name too ("Frankfurt").
var (
	notPlaces = setOf(notPlacesFile)
	thePlaces = placesOf(placesFile, notPlaces)
)

func setOf(file string) map[string]bool {
	out := map[string]bool{}
	for l := range strings.SplitSeq(file, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			out[l] = true
		}
	}
	return out
}

// placeAddition is what a town's register name adds to the name it is
// called by: its river, region or a remark in brackets.
var placeAddition = regexp.MustCompile(` (?:am|an|im|in|ob|vor|bei|a\.|i\.|o\.|v\.|b\.|\().*$`)

func placesOf(file string, not map[string]bool) NameSet {
	out := NameSet{}
	for name := range setOf(file) {
		for _, n := range []string{name, placeAddition.ReplaceAllString(name, "")} {
			if !not[n] {
				out[n] = true
			}
		}
	}
	return out
}

// placeShapes are the places known by how they are written.
var placeShapes = []shape{
	// a street in two words: "Siegsdorfer Straße", "Alte Allee"
	{kind: SlotName, re: anchored(`(?:\p{Lu}[\p{L}-]*er|Alte|Neue|Große|Kleine|Lange|Obere|Untere|Hohe) (?:Straße|Str\.|Allee|Weg|Platz|Ring|Damm|Ufer|Chaussee|Tor|Kreuz|Dreieck)`, `\p{L}`),
		before: isLetter, starts: isUpper, accept: func(m string) bool {
			first, _, _ := strings.Cut(m, " ")
			return !notPlaces[first]
		}},
}

// afterPlaceWord is a name after a word a place always follows: the
// abbreviations of a junction, a through road and a district, a direction.
var afterPlaceWord = regexp.MustCompile(`(?:^|[^\p{L}])(?:AS|AK|AD|OD|OT|Ortsdurchfahrt|Anschlussstelle|Richtung|Abzweig nach) ((?:(?:Bad|Sankt|Groß|Klein|Alt|Neu) )?\p{Lu}[\p{L}]+(?:-[\p{L}]+)*(?: (?:am|an der|ob der|im|a\.) \p{Lu}\p{L}+)?)`)

// betweenPlaces is a stretch between two names of one word each or one beside
// a longer one: "zwischen Königsforst und", "und Weidenhof".
var betweenPlaces = regexp.MustCompile(`(?:^|[^\p{L}])zwischen (?:(\p{Lu}[\p{L}]+(?:-[\p{L}]+)*)|[^,;:.()]{3,60}?) und (?:(\p{Lu}[\p{L}]+(?:-[\p{L}]+)*)|.)`)

// aThing is a common noun a stretch may lie between, by its end.
var aThing = regexp.MustCompile(`(?:ung|verkehr|weg|tunnel|brücke|haus|platz|ampel|werk|bahn|zeit|gleis|gleise|haltestelle)$`)

// placeSpans are the places in a text, the register's first.
func placeSpans(text string) []span {
	out := registerSpans(text, thePlaces)
	for _, s := range placeShapes {
		out = append(out, s.matches(text)...)
	}
	for _, m := range afterPlaceWord.FindAllStringSubmatchIndex(text, -1) {
		if name := text[m[2]:m[3]]; !notPlaces[name] && !roadWord.MatchString(name) {
			out = append(out, span{m[2], m[3], SlotName})
		}
	}
	for _, m := range betweenPlaces.FindAllStringSubmatchIndex(text, -1) {
		for _, i := range []int{2, 4} {
			if m[i] < 0 {
				continue
			}
			if name := text[m[i]:m[i+1]]; !notPlaces[name] && !roadWord.MatchString(name) && !aThing.MatchString(strings.ToLower(name)) {
				out = append(out, span{m[i], m[i+1], SlotName})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b span) int { return a.start - b.start })
	return out
}

// MaskPlaces is MaskTerms with every place masked, the glossary's words
// before them (a town is called "Nebel").
func MaskPlaces(text string, names NameSet) Masked {
	return mask(text, names, slices.Concat(theGlossary.termSpans(text), placeSpans(text)))
}
