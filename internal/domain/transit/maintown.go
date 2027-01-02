package transit

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mavrovde/viafrei-api/internal/domain/germany"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// A town's bare name asked as a station means the town's main station, not
// the stop of some hamlet that is called just so (#598). Which station that is
// DB's station register says by three facts: the town a station lies in, the
// name it has there and its rank (the station category). No town is named
// here.

// MajorTown is the population from which a town is the one the beginning of
// its name means, even where a stop bears just that as its whole name: what
// German statistics call a Großstadt.
const MajorTown = 100_000

// beginningMin is how many letters the beginning of a town's name has at
// least, as of a TownPrefix.
const beginningMin = 4

// TownStation is a station of DB's register in a town a text may name.
type TownStation struct {
	// Town is the town's official name, TownKey its key.
	Town, TownKey string
	Population    int
	Name          string
	// Rank is the register's category, 1 the highest; 0 when none is stated.
	Rank int
	// Stop is the DHID the station is filed under.
	Stop string
}

// TownLead is what a town's bare name says about a station search: the
// stations it means, the one station or those to choose between, and whether
// they stand before a stop whose whole name the text is.
type TownLead struct {
	Stations []TownStation
	First    bool
}

// townForms are a text read as a town's name alone, without an operator's
// letters: as written, and in German where it is another language's name.
func townForms(text string) []string {
	words := strings.Fields(WithoutOperator(text))
	german := make([]string, len(words))
	for i, w := range words {
		german[i] = germany.InGerman(w)
	}
	return []string{strings.Join(words, " "), strings.Join(german, " ")}
}

// TownNames are the folds (NameFold) a town's name may have in the gazetteer
// where the text is that name alone, without a word for the kind of a region;
// and those of them that may be the beginning of one ("Halle" for "Halle
// (Saale)").
func TownNames(text string) (names, beginnings []string) {
	names, beginnings = []string{}, []string{}
	for _, form := range townForms(text) {
		fold := stripAdminWords(strings.Fields(NameFold(form)))
		for _, n := range []string{fold, digraphs.Replace(fold)} {
			if n == "" || slices.Contains(names, n) {
				continue
			}
			names = append(names, n)
			if utf8.RuneCountInString(n) >= beginningMin && !genericStopWords[n] {
				beginnings = append(beginnings, n)
			}
		}
	}
	return names, beginnings
}

// naming is how well a text names a town.
type naming int

const (
	notNamed naming = iota
	// byBeginning: the name without what tells the town from its namesakes.
	byBeginning
	// byLetters: the whole name, but for its umlauts ("Munster" for Münster).
	byLetters
	// byName: the whole name.
	byName
)

// namingOf is how well a text, whose folds are names, names a town. What is
// left out behind a beginning only tells the town from its namesakes, so it
// stands in brackets, behind a hyphen, a stroke or a comma, or begins small
// ("am Main", "v.d.Höhe"): "Bad" is no name of Bad Homburg.
func namingOf(town, text string, names []string) naming {
	if slices.Contains(names, NameFold(town)) {
		if slices.ContainsFunc(townForms(text), func(f string) bool { return Fold(f) == Fold(town) }) {
			return byName
		}
		return byLetters
	}
	for i, r := range town {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || !slices.Contains(names, NameFold(town[:i])) {
			continue
		}
		rest, _ := utf8.DecodeRuneInString(strings.TrimSpace(town[i:]))
		if unicode.IsUpper(rest) || unicode.IsDigit(rest) {
			return notNamed
		}
		return byBeginning
	}
	return notNamed
}

// StationsMeant are the stations the bare name of a town means, of those the
// register holds in the towns the text may name.
//
// In each town it is the station called after the town and nothing else, a
// Hauptbahnhof before another, then the one of the highest rank; where none is
// called so, the town's Hauptbahnhof. Where there is neither, or two are alike,
// they are all given, the highest rank first: a reader chooses.
//
// Of several towns it is the one that outweighs every other as the place search
// weighs them (places.DominanceFactor), or the largest where the text names it
// better than every other (naming); else each that is not outweighed, or whose
// very name the text is where it is not the largest's, has its stations here,
// the largest town first. A town without a station is none of them.
func StationsMeant(text string, held []TownStation) TownLead {
	names, _ := TownNames(text)
	type town struct {
		stations []TownStation
		size     int
		named    naming
	}
	byKey := map[string]*town{}
	var towns []*town
	for _, s := range held {
		t := byKey[s.TownKey]
		if t == nil {
			named := namingOf(s.Town, text, names)
			if named == notNamed {
				continue
			}
			t = &town{size: s.Population, named: named}
			byKey[s.TownKey] = t
			towns = append(towns, t)
		}
		t.stations = append(t.stations, s)
	}
	if len(towns) == 0 {
		return TownLead{}
	}
	slices.SortStableFunc(towns, func(a, b *town) int { return b.size - a.size })
	largest := towns[0]
	out := TownLead{First: largest.named > byBeginning || largest.size >= MajorTown, Stations: mainOf(largest.stations, names)}
	for _, t := range towns[1:] {
		own := t.named == byName && largest.named < byName
		if own || t.named >= largest.named && t.size*places.DominanceFactor > largest.size {
			out.Stations = append(out.Stations, mainOf(t.stations, names)...)
		}
	}
	return out
}

// mainOf are the main station of a town, or those to choose between.
func mainOf(stations []TownStation, names []string) []TownStation {
	rank := func(s TownStation) int {
		if s.Rank == 0 {
			return math.MaxInt
		}
		return s.Rank
	}
	sorted := slices.Clone(stations)
	slices.SortFunc(sorted, func(a, b TownStation) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), strings.Compare(a.Name, b.Name))
	})
	called := func(s TownStation) bool { return calledAfter(s, names) }
	central := func(s TownStation) bool { return slices.Contains(wordsOf(s.Name), "hbf") }
	for _, is := range []func(TownStation) bool{func(s TownStation) bool { return called(s) && central(s) }, called, central} {
		first := slices.IndexFunc(sorted, is)
		if first < 0 {
			continue
		}
		highest := rank(sorted[first])
		return slices.DeleteFunc(sorted, func(s TownStation) bool { return !is(s) || rank(s) != highest })
	}
	return sorted
}

// calledAfter is whether a station has the town's name and no more: "Halle
// (Saale) Hbf" in Halle (Saale), "Neustadt a Rübenberge" in Neustadt am
// Rübenberge; not "Halle-Neustadt", and not "Roßlau (Elbe)" where "Dessau" of
// Dessau-Roßlau was asked. What stands in brackets and the word for a station
// say nothing of it, nor do words of one or two letters, which the register
// shortens as it likes.
func calledAfter(s TownStation, names []string) bool {
	own := longWords(outsideBrackets(s.Name))
	town := longWords(s.Town)
	return slices.ContainsFunc(names, func(n string) bool {
		asked := longWords(n)
		return within(own, asked) || within(asked, own) && within(own, town)
	})
}

func within(words, of []string) bool {
	return !slices.ContainsFunc(words, func(w string) bool { return !slices.Contains(of, w) })
}

// longWords are the words of a name without the word for a station, and
// without those of one or two letters where others are left.
func longWords(name string) []string {
	words := slices.DeleteFunc(wordsOf(name), func(w string) bool { return w == "hbf" || w == "bf" })
	if long := slices.DeleteFunc(slices.Clone(words), func(w string) bool { return len(w) < 3 }); len(long) > 0 {
		return long
	}
	return words
}

// outsideBrackets is a name without what it has in brackets.
func outsideBrackets(name string) string {
	var b strings.Builder
	depth := 0
	for _, r := range name {
		switch {
		case r == '(':
			depth++
			b.WriteByte(' ')
		case r == ')':
			depth--
		case depth == 0:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// StopsNamed are the ids of the stations a search by name found that bear the
// text as their whole name, which the stations of a town whose name only begins
// so do not stand before ("Wannsee" is a stop, whatever town's name begins with
// it): none where one of those, lead, bears it itself.
func StopsNamed(text string, lead, found []Station) []string {
	asked := Fold(WithoutOperator(text))
	bears := func(s Station) bool {
		return Fold(WithoutOperator(s.Name)) == asked || s.RegisterName != nil && Fold(*s.RegisterName) == asked
	}
	if slices.ContainsFunc(lead, bears) {
		return nil
	}
	var ids []string
	for _, s := range found {
		if bears(s) {
			ids = append(ids, s.ID)
		}
	}
	return ids
}

// Lead puts the stations a town's bare name means, lead, before the stations a
// search by name found, each once, and behind those of them whose ids are
// ahead.
func Lead(lead, found []Station, ahead []string) []Station {
	var before, after []Station
	for _, s := range found {
		switch {
		case slices.ContainsFunc(lead, func(l Station) bool { return l.ID == s.ID }):
		case slices.Contains(ahead, s.ID):
			before = append(before, s)
		default:
			after = append(after, s)
		}
	}
	return slices.Concat(before, lead, after)
}

// SaysOnlyStation is whether a stop's name says that it is a station and not
// which one ("Hauptbahnhof", "Bahnhof"): a reader needs the name its station
// has in DB's register.
func SaysOnlyStation(name string) bool {
	words := wordsOf(name)
	return len(words) > 0 && within(words, []string{"hbf", "bf"})
}
