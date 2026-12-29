package places

import (
	"regexp"
	"slices"
	"strings"
)

// Whether a text IS a name of a place, the one rule the resolver and the
// place search answer by: a place is the answer only when the text is one of
// its names. A name that merely looks like the text (Wienhausen for Wien) is
// a suggestion, said as one.

// rowNaming is what a row is called: the folds of its names (its own, its
// English one, a brand), and whether it is a Gemeinde, whose official name
// may carry more than the name a person says.
type rowNaming struct {
	folds    []string
	gemeinde bool
	road     string
}

var inBrackets = regexp.MustCompile(`\([^()]*\)`)

func namingOfNames(gemeinde bool, names ...string) rowNaming {
	n := rowNaming{gemeinde: gemeinde}
	for _, name := range names {
		// What stands in brackets tells a stop from its namesakes and is no
		// part of what it is called: "Frankfurt (Main) Hbf", "Hörnum(Sylt)".
		for _, f := range []string{normalizeName(name), FoldQuery(name), FoldQuery(inBrackets.ReplaceAllString(name, " "))} {
			if f != "" && !slices.Contains(n.folds, f) {
				n.folds = append(n.folds, f)
			}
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
	return n
}

func poiNaming(h PoiHit) rowNaming {
	names := []string{h.Name, legalCore(normalizeName(h.Name))}
	if h.Brand != nil {
		names = append(names, strings.Split(*h.Brand, ";")...)
	}
	return namingOfNames(false, names...)
}

// askedForms are the folds a text is compared by: as it is typed, and with
// oe, ue and ae read as umlauts.
func askedForms(text string) []string {
	typed := []string{normalizeName(text), FoldQuery(text)}
	for _, t := range slices.Clone(typed) {
		if x, differs := transliterateDigraphs(t); differs {
			typed = append(typed, x)
		}
	}
	return typed
}

// is reports whether the text is one of the names: the same fold, the same
// words in another order or without the words that join them ("Frankfurt
// Main"), or, for a Gemeinde, the name its official one qualifies
// ("Frankfurt" for Frankfurt am Main, "Homburg" for Bad Homburg). A place on a
// motorway may be asked with it ("Hamburg-Nord (A7)").
func (n rowNaming) is(text string) bool {
	if n.road != "" && askedJunctionRoad(text) == n.road {
		text = askedRoad.ReplaceAllString(text, "")
	}
	for _, asked := range askedForms(text) {
		if asked == "" {
			continue
		}
		words := wordSet(strings.Join(nameWords(asked), " "))
		for _, name := range n.folds {
			if name == asked || words != "" && words == wordSet(strings.Join(nameWords(name), " ")) {
				return true
			}
			if n.gemeinde && (strings.HasPrefix(name, asked+" ") || slices.ContainsFunc(PrefixQualifierWords, func(w string) bool {
				return name == w+" "+asked || strings.HasPrefix(name, w+" "+asked+" ")
			})) {
				return true
			}
		}
	}
	return false
}

// holds reports whether one of the names holds every word of the text: how a
// thing is named once the text also names the town it is looked for in.
func (n rowNaming) holds(text string) bool {
	for _, asked := range askedForms(text) {
		words := nameWords(asked)
		if len(words) == 0 {
			continue
		}
		for _, name := range n.folds {
			have := nameWords(name)
			if !slices.ContainsFunc(words, func(w string) bool { return !slices.Contains(have, w) }) {
				return true
			}
		}
	}
	return false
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

func (r Resolution) holdsPart(part string) bool {
	return r.anyNaming(func(n rowNaming) bool { return n.is(part) || n.holds(part) })
}

// isOfKind reports whether a fold is the word of what a point is, or one of
// the places of its name beside it.
func (r Resolution) isOfKind(fold string) bool {
	return isKindWord(fold, r.PlaceKind) || slices.ContainsFunc(r.Alternatives, func(o Option) bool { return isKindWord(fold, o.Kind) })
}

// ofPart judges a resolution inside the town the text names: it is what was
// asked for when it is called by the rest of the text, or by all of it.
func (r Resolution) ofPart(part, whole string) Resolution {
	r.similar = !r.holdsPart(part) && !r.isNamed(whole)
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
	out.Suggestions, out.SourceIDs = r.suggested(lang), r.SourceIDs
	return out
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
	return append([]Option{{Label: ChosenName(r, lang), Kind: kind, Lat: r.Lat, Lon: r.Lon, AGS: r.AGS, ExtentKm: r.ExtentKm}}, r.Alternatives...)
}

// NamedBy reports whether a text of the place search is one of the place's
// names, by the rule the resolver answers by; false for a place that only
// starts with the text or holds it (Wienhausen for Wien). A postcode, a
// motorway asked by its number and a district asked by its id are what was
// asked for.
func (p Place) NamedBy(q Query) bool {
	if q.GeonameID != 0 || p.Postcode != nil || p.Kind == KindMotorway {
		return true
	}
	names := []string{p.Name}
	if p.NameEn != nil {
		names = append(names, *p.NameEn)
	}
	n := namingOfNames(p.Kind == "municipality" && p.OfficialKey != nil && eightDigits.MatchString(*p.OfficialKey), names...)
	texts := []string{q.Text}
	if spelled, _, ok := townStationSpellings(q.Text); ok {
		texts = append(texts, spelled...)
	}
	if slices.ContainsFunc(texts, n.is) {
		return true
	}
	if p.Kind != KindJunction {
		return false
	}
	asked, _ := junctionCoreOf(q.Text)
	own, _ := junctionCoreOf(p.Name)
	road := askedJunctionRoad(q.Text)
	return asked != "" && wordSet(asked) == wordSet(own) && (road == "" || road == askedJunctionRoad(p.Name))
}
