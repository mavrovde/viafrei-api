package roads

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"
)

// The motorway index's search (q of the catalogue), the platform's index
// search exactly (its indexQueryOf, searchMotorways and searchCatalogue, and
// the page search's matcher they share): a text with a digit is a motorway
// number, any other a junction or a town, matched against every motorway's
// named junctions.

// SearchLimits are the limits of the search, each a setting.
type SearchLimits struct {
	// NumberMax is how much of a text with a digit is read (SEARCH_MAX).
	NumberMax int
	// NameMax is how much of any other text is read (INDEX_SEARCH_MAX).
	NameMax int
	// QueryMax is how much of a name the matcher reads
	// (MOTORWAY_SEARCH_MAX).
	QueryMax int
	// HitsPerRoad is how many junctions of one motorway a hit names
	// (CATALOGUE_JUNCTIONS_MAX).
	HitsPerRoad int
	// Suggestions is how many junction names a search that found nothing
	// suggests (SUGGESTIONS_MAX).
	Suggestions int
}

// SearchKind is what a search text asks.
type SearchKind int

// The kinds of a search text.
const (
	// SearchNone is no search: the text is empty once cleaned.
	SearchNone SearchKind = iota
	// SearchNumber is a motorway number.
	SearchNumber
	// SearchName is a junction or a town.
	SearchName
)

// IndexSearch is a search text cleaned as the index reads it, and what it
// asks.
type IndexSearch struct {
	Kind SearchKind
	Text string
}

var (
	indexDropped = regexp.MustCompile(`[^\p{L}\p{N} .\-]`)
	indexSpaces  = regexp.MustCompile(`\s+`)
	anyDigit     = regexp.MustCompile(`[0-9]`)
	numberDigits = regexp.MustCompile(`[0-9]{1,3}`)
	foldBreaks   = regexp.MustCompile(`[^a-z0-9]+`)
	junctionNo   = regexp.MustCompile(`^[0-9]{1,3}[a-z]?$`)
	umlauts      = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss")
)

// IndexSearchOf reads raw as the index does (indexQueryOf): letters, digits,
// spaces, hyphens and dots kept (after canonical composition), every run of
// spaces one space, trimmed, then cut to l.NumberMax characters when raw
// holds a digit, else to l.NameMax. Empty is no search; a digit left makes
// it a number search, else a name search.
func IndexSearchOf(raw string, l SearchLimits) IndexSearch {
	q := norm.NFC.String(raw)
	q = strings.TrimSpace(indexSpaces.ReplaceAllString(indexDropped.ReplaceAllString(q, ""), " "))
	limit := l.NameMax
	if anyDigit.MatchString(raw) {
		limit = l.NumberMax
	}
	q = cutUnits(q, limit)
	switch {
	case q == "":
		return IndexSearch{}
	case anyDigit.MatchString(q):
		return IndexSearch{Kind: SearchNumber, Text: q}
	}
	return IndexSearch{Kind: SearchName, Text: q}
}

// cutUnits is s cut to its first n UTF-16 code units, as the platform's
// string slice cuts it; a pair split by the cut leaves its first half out.
func cutUnits(s string, n int) string {
	used := 0
	for i, r := range s {
		w := utf16.RuneLen(r)
		if used+w > n {
			return s[:i]
		}
		used += w
	}
	return s
}

// NumberHits are the motorways of roads (in their order) a number search
// names (searchMotorways): its first run of one to three digits within the
// first numberMax characters, as a number; the motorway of that number
// first, then the others whose number begins with it, in their order.
func NumberHits(roads []string, text string, numberMax int) []string {
	digits := numberDigits.FindString(cutUnits(text, numberMax))
	if digits == "" {
		return []string{}
	}
	v, _ := strconv.Atoi(digits)
	n := strconv.Itoa(v)
	exact := "A" + n
	out := []string{}
	if slices.Contains(roads, exact) {
		out = append(out, exact)
	}
	for _, r := range roads {
		if r != exact && strings.HasPrefix(r[1:], n) {
			out = append(out, r)
		}
	}
	return out
}

// abbreviations are the words of the signs and the location code list that
// mean one thing, folded: each alias to its one word.
var abbreviations = map[string]string{
	"as": "as", "anschlussstelle": "as", "ausfahrt": "as",
	"ak": "ak", "kreuz": "ak", "kr": "ak", "autobahnkreuz": "ak",
	"ad": "ad", "dreieck": "ad", "dr": "ad", "autobahndreieck": "ad",
	"rastanlage": "rast", "raststaette": "rast", "rastst": "rast", "rasthof": "rast", "rastplatz": "rast", "tr": "rast",
	"tankstelle": "tank", "tanken": "tank",
	"str": "strasse",
}

// typeWords are the words that only say "a junction".
var typeWords = map[string]bool{"as": true, "ak": true, "ad": true}

// FoldSearch is s folded as the search compares it: lower case, ä, ö, ü
// and ß spelled out, every other accent dropped, anything not a letter a
// to z or a digit a word break.
func FoldSearch(s string) string {
	s = norm.NFKD.String(umlauts.Replace(strings.ToLower(s)))
	s = strings.Map(func(r rune) rune {
		if r >= 0x300 && r <= 0x36f {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(foldBreaks.ReplaceAllString(s, " "))
}

// searchWords are the folded words of s, each abbreviation its one word.
func searchWords(s string) []string {
	out := []string{}
	for w := range strings.SplitSeq(FoldSearch(s), " ") {
		if w == "" {
			continue
		}
		if a, ok := abbreviations[w]; ok {
			w = a
		}
		out = append(out, w)
	}
	return out
}

// searchQuery is what a name asks (queryOf): its words and, when it is one
// (with or without a type word), a junction number.
type searchQuery struct {
	words  []string
	number bool
}

func queryOf(raw string, queryMax int) searchQuery {
	words := searchWords(strings.TrimSpace(cutUnits(raw, queryMax)))
	named := untyped(words)
	return searchQuery{words: words, number: len(named) == 1 && junctionNo.MatchString(named[0])}
}

// untyped are the words that are no type word.
func untyped(words []string) []string {
	return slices.DeleteFunc(slices.Clone(words), func(w string) bool { return typeWords[w] })
}

// junctionScore is the score of a junction's text (its type and name) for
// q (scoreOf of a junction): 0 when it does not match. Every word of the
// query must begin a word of the text or, from three letters, sit inside
// one; a type word asked must be the junction's own type when it has one,
// and a type word alone matches nothing. 1000 when the text is the query's
// words, 800 when every word begins one and the first begins the text,
// else 600.
func junctionScore(q searchQuery, text string) int {
	tw := searchWords(text)
	asked := slices.IndexFunc(q.words, func(w string) bool { return typeWords[w] })
	own := slices.IndexFunc(tw, func(w string) bool { return typeWords[w] })
	if asked >= 0 && own >= 0 && q.words[asked] != tw[own] {
		return 0
	}
	named := untyped(q.words)
	if len(named) == 0 {
		return 0
	}
	prefixes := true
	for _, w := range named {
		if slices.ContainsFunc(tw, func(t string) bool { return strings.HasPrefix(t, w) }) {
			continue
		}
		if len(w) >= 3 && slices.ContainsFunc(tw, func(t string) bool { return strings.Contains(t, w) }) {
			prefixes = false
			continue
		}
		return 0
	}
	core := untyped(tw)
	if strings.Join(core, " ") == strings.Join(named, " ") {
		return 1000
	}
	if prefixes && len(core) > 0 && strings.HasPrefix(core[0], named[0]) {
		return 800
	}
	return 600
}

// SearchRoad is a motorway and its named junctions in the order of the
// road.
type SearchRoad struct {
	Road      string
	Junctions []Junction
}

// RoadHit is a motorway a name search found: its best score and the
// junctions that matched, in the order of the road.
type RoadHit struct {
	Road  string
	Score int
	Hits  []Junction
}

// NameHits are the motorways of rs with a junction the name text matches
// (searchCatalogue): each junction's text is its type and its name; the
// best match first, then by road number (CompareRoads); each with the first
// hitsPerRoad junctions that matched, in the order of the road. None for a
// text with no word or one that is a junction number.
func NameHits(rs []SearchRoad, text string, l SearchLimits) []RoadHit {
	q := queryOf(text, l.QueryMax)
	out := []RoadHit{}
	if len(q.words) == 0 || q.number {
		return out
	}
	for _, r := range rs {
		best := 0
		var hits []Junction
		for _, j := range r.Junctions {
			s := junctionScore(q, j.Type+" "+j.Name)
			if s == 0 {
				continue
			}
			best = max(best, s)
			hits = append(hits, j)
		}
		if len(hits) > 0 {
			out = append(out, RoadHit{Road: r.Road, Score: best, Hits: hits[:min(len(hits), l.HitsPerRoad)]})
		}
	}
	slices.SortStableFunc(out, func(a, b RoadHit) int { return cmp.Or(cmp.Compare(b.Score, a.Score), CompareRoads(a.Road, b.Road)) })
	return out
}

// editDistance is the Levenshtein distance of a and b (folded, so one byte
// a character), bounded by limit: anything above is limit + 1.
func editDistance(a, b string, limit int) int {
	if abs(len(a)-len(b)) > limit {
		return limit + 1
	}
	prev := make([]int, len(b)+1)
	for i := range prev {
		prev[i] = i
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, 1, len(b)+1)
		cur[0] = i
		best := i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			v := min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			cur = append(cur, v)
			best = min(best, v)
		}
		if best > limit {
			return limit + 1
		}
		prev = cur
	}
	return prev[len(b)]
}

func abs(n int) int { return max(n, -n) }

// Suggestions are the junction names nearest a text that found nothing
// (suggestions): by edit distance over the folded names, type words
// dropped (a text naming the start of a long name measured against that
// start, one more), within about a third of the text's length (at least
// 2), closest first, then in German order, distinct, at most most. None for
// a text of fewer than two characters once folded.
func Suggestions(text string, names []string, most int) []string {
	q := strings.Join(untyped(searchWords(text)), " ")
	if len(q) < 2 {
		return []string{}
	}
	limit := max(2, int(math.Ceil(float64(len(q))/3)))
	type near struct {
		n string
		d int
	}
	var found []near
	seen := map[string]bool{}
	for _, n := range names {
		if seen[n] {
			continue
		}
		seen[n] = true
		f := strings.Join(untyped(searchWords(n)), " ")
		d := min(editDistance(q, f, limit), editDistance(q, f[:min(len(q), len(f))], limit)+1)
		if d <= limit {
			found = append(found, near{n, d})
		}
	}
	german := collate.New(language.German)
	slices.SortFunc(found, func(a, b near) int { return cmp.Or(cmp.Compare(a.d, b.d), german.CompareString(a.n, b.n)) })
	out := make([]string, 0, min(len(found), most))
	for _, f := range found[:min(len(found), most)] {
		out = append(out, f.n)
	}
	return out
}
