package places

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Whether a text names a place, the one rule the resolver and the place
// search answer by: every word of the text is a word of the place's name or
// an abbreviation of one, the word for what the place is, or a qualifier that
// is true of it (qualifiers.go: its Land, its postcode, its country); and what
// the name says more is only what an official name adds (Frankfurt am Main).
// A name that merely looks like the text (Wienhausen for Wien) or holds a
// part of it is a suggestion, said as one.

// rowNaming is what a row is called: the words of its names (its own, its
// English one, a brand), and whether it is a Gemeinde, whose official name
// may carry more than the name a person says.
type rowNaming struct {
	names    [][]nameWord
	gemeinde bool
	road     string
	// lived is set for a place people live in or a train stops at.
	lived bool
	// holds is set for a Kreis, a Bezirk or a Land, a part of no town.
	holds bool
	// small is set for what is no Kreis, Bezirk or Land, so no text that asks
	// for one of those names it ("Landkreis Sylt").
	small bool
}

// nameWord is a word of a name: its fold, whether it is written as an
// abbreviation (with a full stop), whether it is one that joins others, and
// whether it only tells the place from its namesakes: behind a joining word
// ("am Main"), beside a slash or in brackets.
type nameWord struct {
	fold             string
	dotted, joiner   bool
	bracketed, tells bool
}

var (
	inBrackets = regexp.MustCompile(`\([^()]*\)`)
	// roadApart is a road's number written apart from its letter ("A 99").
	roadApart = regexp.MustCompile(`(?i)\b([ab])\s+(\d{1,3})\b`)
)

// wordsOf are the words of a name or a text, without the administrative ones
// (stripAdminWords).
func wordsOf(text string) []nameWord {
	if i := strings.LastIndex(text, ","); i > 0 && suffixAdminWords[normalizeName(text[i+1:])] {
		text = text[:i]
	}
	text = roadApart.ReplaceAllString(text, "$1$2")
	var out []nameWord
	depth := 0
	for _, chunk := range strings.Fields(strings.NewReplacer("(", " ( ", ")", " ) ").Replace(text)) {
		switch chunk {
		case "(":
			depth++
			continue
		case ")":
			depth = max(depth-1, 0)
			continue
		}
		dotted := strings.Contains(chunk, ".")
		for part, side := range strings.Split(chunk, "/") {
			for _, w := range strings.Fields(normalizeName(side)) {
				fold := w
				if same, ok := sameWord[w]; ok {
					fold = same
				}
				tells := depth > 0 || part > 0 || len(out) > 0 && out[len(out)-1].joiner
				out = append(out, nameWord{fold: fold, dotted: dotted, joiner: nameJoiners[w], bracketed: depth > 0, tells: tells})
			}
		}
	}
	for len(out) > 1 && prefixAdminWords[out[0].fold] {
		out = out[1:]
	}
	return out
}

// abbreviates reports whether a word of a text is short for a word of a name
// ("Westf.", "Schwäb.", "Oldb."), or the name's word for the text's ("Halle
// (Westf.)" for Westfalen). A word written in full is short for none, beside a
// slash or not ("Stuttgart/Neckar" is no Neckarpark), and one or two letters
// are only for a word that tells the place from its namesakes ("a.M." for am
// Main, never for Mahndorf). initials takes a single letter for such a word
// even without a full stop ("Frankfurt M").
func (w nameWord) abbreviates(name nameWord, initials bool) bool {
	n := runeLen(w.fold)
	if w.dotted || n == 1 && initials {
		if strings.HasPrefix(name.fold, w.fold) && (n > 2 || name.tells) || n > 2 && name.tells && contracts(w.fold, name.fold) {
			return true
		}
	}
	saved := n - runeLen(name.fold)
	return (name.dotted || name.bracketed && runeLen(name.fold) >= 3 && saved >= 3) && strings.HasPrefix(w.fold, name.fold)
}

// contracts reports whether short is letters of long in their order, the first
// among them: "Oldb." for Oldenburg.
func contracts(short, long string) bool {
	if short[0] != long[0] {
		return false
	}
	for _, c := range []byte(long) {
		if short != "" && short[0] == c {
			short = short[1:]
		}
	}
	return short == ""
}

// joins reports whether a word of a text is a joining word written short: the
// "a." of "a.M.", the "o.d." of "o.d.T.".
func (w nameWord) joins() bool {
	if !w.dotted || runeLen(w.fold) > 2 {
		return false
	}
	for j := range nameJoiners {
		if strings.HasPrefix(j, w.fold) {
			return true
		}
	}
	return false
}

func namingOfNames(gemeinde bool, names ...string) rowNaming {
	n := rowNaming{gemeinde: gemeinde}
	for _, name := range names {
		n.names = append(n.names, wordsOf(name))
		// What stands in brackets tells a stop from its namesakes and is no
		// part of what it is called: "Frankfurt (Main) Hbf", "Hörnum(Sylt)".
		if bare := inBrackets.ReplaceAllString(name, " "); bare != name {
			n.names = append(n.names, wordsOf(bare))
		}
	}
	return n
}

func namingOf(c GazetteerRow) rowNaming {
	names := []string{c.NameNorm, c.Name}
	if c.NameEn != nil {
		names = append(names, *c.NameEn)
	}
	n := namingOfNames(c.Kind == "city" && c.AdminCode != nil && eightDigits.MatchString(*c.AdminCode) && c.Population != nil && *c.Population > 0, names...)
	if c.Road != nil {
		n.road = *c.Road
	}
	n.small = !containerKinds[c.Kind] && !namesContainer(c.Name) && (c.AdminCode == nil || !strings.HasSuffix(*c.AdminCode, "000"))
	n.holds = containerKinds[c.Kind]
	n.lived = c.Population != nil && *c.Population > 0 || transportKinds[c.Kind]
	return n
}

func poiNaming(h PoiHit) rowNaming {
	var names []string
	if h.Name != nil {
		names = append(names, *h.Name, legalCore(normalizeName(*h.Name)))
	}
	if h.Brand != nil {
		names = append(names, strings.Split(*h.Brand, ";")...)
	}
	return namingOfNames(false, names...)
}

// askedForms are the words a text is compared by: as it is typed, and with
// oe, ue and ae read as umlauts.
func askedForms(text string) [][]nameWord {
	typed := wordsOf(text)
	expanded, differs := slices.Clone(typed), false
	for i, w := range typed {
		x, other := transliterateDigraphs(w.fold)
		expanded[i].fold, differs = x, differs || other
	}
	if differs {
		return [][]nameWord{typed, expanded}
	}
	return [][]nameWord{typed}
}

// is reports whether the text is one of the names: every word of the text a
// word of it, in any order, and every word of it said, but for those that join
// others and, for a Gemeinde, what its official name adds. A place on a
// motorway may be asked with it ("Hamburg-Nord (A7)").
func (n rowNaming) is(text string) bool {
	if n.road != "" && askedJunctionRoad(text) == n.road {
		text = askedRoad.ReplaceAllString(text, "")
	}
	return n.said(text, n.gemeinde, nil)
}

// isIn reports whether a text names the row inside a place: by the row's name
// less the words of that place's ("Dellbrück" for Köln Dellbrück), whose
// further words may go unsaid as a Gemeinde's do ("Messe" for Köln
// Messe/Deutz). A Kreis or a Land lies in no place it holds.
func (n rowNaming) isIn(part string, place []string) bool {
	return !n.holds && n.said(part, true, place)
}

func (n rowNaming) said(text string, further bool, place []string) bool {
	if n.small && namesContainer(text) {
		return false
	}
	for _, asked := range askedForms(text) {
		if slices.ContainsFunc(n.names, func(name []nameWord) bool { return says(asked, name, further, place) }) {
			return true
		}
	}
	return false
}

// says matches the words of a text with those of one name, each with one of
// its own: a name that says a word twice (Baden-Baden) is not named by it once.
func says(asked, name []nameWord, further bool, place []string) bool {
	taken := make([]bool, len(name))
	take := func(fits func(nameWord) bool) bool {
		for i, w := range name {
			if !taken[i] && fits(w) {
				taken[i] = true
				return true
			}
		}
		return false
	}
	// A joining word written short is one of the name's; where the name tells
	// its place in brackets instead ("Frankfurt (Oder)") it has none.
	unjoined, told := false, false
	whole := 0
	var rest []nameWord
	for i, a := range asked {
		switch {
		case i+1 < len(asked) && a.joins():
			unjoined = !take(func(w nameWord) bool { return w.joiner && strings.HasPrefix(w.fold, a.fold) }) || unjoined
		case take(func(w nameWord) bool {
			told = told || w.fold == a.fold && w.tells && !w.joiner
			return w.fold == a.fold
		}):
			if !a.joiner {
				whole++
			}
		case !a.joiner || i+1 == len(asked) && runeLen(a.fold) == 1:
			// A letter at the end joins none: the "D." of "Mülheim/D.".
			rest = append(rest, a)
		}
	}
	for _, a := range rest {
		if !take(func(w nameWord) bool {
			fits := !w.joiner && a.abbreviates(w, further)
			told = told || fits && w.tells
			return fits
		}) {
			return false
		}
	}
	if whole == 0 || unjoined && !told {
		return false
	}
	return unsaidMayBe(asked, name, taken, further, place)
}

// unsaidMayBe reports whether the words of a name a text leaves out may go
// unsaid.
func unsaidMayBe(asked, name []nameWord, taken []bool, further bool, place []string) bool {
	inPlace := func(w nameWord) bool {
		return slices.ContainsFunc(append(townStems(w.fold), w.fold), func(s string) bool { return slices.Contains(place, s) })
	}
	var said, unsaid []nameWord
	tail := false // a word said after one that was not
	qualified, station := false, true
	for i, w := range name {
		switch {
		case taken[i]:
			tail = tail || len(unsaid) > 0
			said, qualified = append(said, w), qualified || w.bracketed
		case w.joiner || runeLen(w.fold) == 1 && !unicode.IsDigit([]rune(w.fold)[0]) || inPlace(w) && !slices.ContainsFunc(asked, func(a nameWord) bool { return a.fold == w.fold }):
		case further && len(said) == 0 && len(unsaid) == 0 && len(name) > 1 && slices.Contains(PrefixQualifierWords, w.fold):
			// "Homburg" for Bad Homburg.
		default:
			unsaid, station = append(unsaid, w), station && (w.fold == "hbf" || w.fold == "bf")
		}
	}
	if len(unsaid) == 0 {
		return true
	}
	// "Münster (Westf)" is said of its main station.
	if qualified && station {
		return true
	}
	return further && !tail && !slices.ContainsFunc(unsaid, func(u nameWord) bool {
		return slices.ContainsFunc(said, func(w nameWord) bool { return w.fold == u.fold })
	})
}

// anyNaming reports whether test holds for what a point is called, or for
// one of the options of a list.
func (r Resolution) anyNaming(test func(rowNaming) bool) bool {
	if r.Kind == ResolvedCandidates {
		return slices.ContainsFunc(r.Options, func(o Option) bool { return test(o.names) })
	}
	return test(r.names)
}

func (r Resolution) isNamed(text string) bool {
	return r.anyNaming(func(n rowNaming) bool { return n.is(text) })
}

// isPartOf reports whether a part of the text names what is given inside the
// place the rest of the text names.
func (r Resolution) isPartOf(part string, place ...string) bool {
	var words []string
	for _, p := range place {
		for _, w := range wordsOf(p) {
			words = append(words, w.fold)
		}
	}
	return r.anyNaming(func(n rowNaming) bool { return n.isIn(part, words) })
}

// ofPart judges a resolution inside the town the text names: it is what was
// asked for when it is called by the rest of the text, or by all of it.
func (r Resolution) ofPart(part, whole string, place ...string) Resolution {
	rest := wordsOf(whole)
	for _, w := range wordsOf(part) {
		if i := slices.IndexFunc(rest, func(x nameWord) bool { return x.fold == w.fold }); i >= 0 {
			rest = slices.Delete(rest, i, i+1)
		}
	}
	for _, w := range rest {
		place = append(place, w.fold)
	}
	r.similar = !r.isPartOf(part, place...) && !r.isNamed(whole)
	return r
}

// ofPoiPart judges places of interest found in the town the text names: one
// of the kind asked for ("Apotheke, Rostock") is what was asked too, whatever
// it is called.
func (r Resolution) ofPoiPart(part, whole string, best PoiHit) Resolution {
	r = r.ofPart(part, whole)
	r.similar = r.similar && best.Tier < categoryTier
	return r
}

// ofPoiName judges places of interest found by a name alone.
func (r Resolution) ofPoiName(query string) Resolution {
	r.similar = !slices.ContainsFunc(append([]string{query}, castleVariants(query)...), r.isNamed)
	return r
}

// answered is what is said of a text: the resolution when the text names it;
// else no answer, what was found standing apart as suggestions.
func (r Resolution) answered(asked, lang string) Resolution {
	if r.Kind != ResolvedNone && !r.similar {
		if r.Kind == ResolvedCandidates {
			r.Suggestions = r.Options
		}
		return r
	}
	if (r.Kind != ResolvedNone || r.Reason == "not_found") && meansAbroad(asked) {
		return unresolved("outside_germany", asked)
	}
	if r.Kind == ResolvedNone {
		return r
	}
	out := unresolved("not_found", asked)
	if head, tail, ok := strings.Cut(asked, ","); ok && !asksThing(head) && ofThePart(r, head) == nil &&
		!r.anyNaming(func(n rowNaming) bool { return n.lived && n.is(tail) }) {
		// Nothing resembles what stands before the comma, and what does behind
		// it is no town it could lie in: "London, England" is not asked back as
		// one of the hamlets called England.
		return out
	}
	out.Suggestions, out.SourceIDs = r.suggested(lang), r.SourceIDs
	return out
}

// asksThing reports whether a text is the word for a thing a town may hold (a
// landmark, a shop, a street, its centre), and no name of a place.
func asksThing(text string) bool {
	ws := words(normalizeName(text))
	k := kindOf(ws)
	return k != nil && k.pure || landmarkKindOf(text) != nil || centreWords.MatchString(strings.TrimSpace(text)) || townPartWords.MatchString(strings.TrimSpace(text)) || saysStreet(text)
}

// saysStreet reports whether a text says it is a street.
func saysStreet(text string) bool {
	return slices.ContainsFunc(words(normalizeName(text)), func(w string) bool { return strings.HasSuffix(w, "strasse") || strings.HasSuffix(w, "str") })
}

// suggested are the places of a resolution, as suggestions.
func (r Resolution) suggested(lang string) []Option {
	if r.Kind == ResolvedCandidates {
		return r.Options
	}
	kind := r.PlaceKind
	if kind == "" {
		kind = r.Via
	}
	return append([]Option{{Label: ChosenName(r, lang), Kind: kind, Lat: r.Lat, Lon: r.Lon, AGS: r.AGS, ExtentKm: r.ExtentKm, PoiKey: r.PoiKey}}, r.Alternatives...)
}
