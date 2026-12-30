package places

import (
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/mavrovde/viafrei-api/internal/domain/germany"
)

// What a text may say of a place besides its name: the Land it lies in, its
// postcode, what it is, and its country. Each is believed only where it is
// true of the place (rowNaming's rule, naming.go).

// qualified text: name is what is left of it, the rest what it says of the
// place. lands are the keys of the Länder its Land may be, nil when it names
// none.
type qualifiedText struct {
	name     string
	lands    []string
	postcode string
	kind     string
	// titleLand is the only Land the title it names the place by is borne in;
	// "" for one borne in several.
	titleLand string
	// short is set when it says something in a short form: a Land's, the
	// country's code. What is said in full is an area's name too, and is read
	// as one ("Mitte, Berlin").
	short bool
}

func (q qualifiedText) qualifies() bool { return q.short || q.postcode != "" || q.kind != "" }

var (
	postcodeWord = regexp.MustCompile(`(?i)(?:^|[\s,(]+)(?:DE?[\s-]*)?(\d{5})(?:[\s,)]+|$)`)
	homeCode     = regexp.MustCompile(`^(.*\S)(?:\s*,\s*(?i:de|d|deu|ger)\.?|\s+(?:DE|D|DEU|GER)|\s*\((?i:de|d|deu|ger)\.?\))$`)
	joined       = regexp.MustCompile(`(?i)\s(?:a|am|an|d|der|in|i)\.?$`)
	lastSegment  = regexp.MustCompile(`^(.*[^\s,(])\s*(?:,\s*([^,()]+)|\(([^()]+)\))$`)
)

// readQualifiers takes what a text says of a place off it, from its ends.
func readQualifiers(text string) qualifiedText {
	q := qualifiedText{name: strings.TrimSpace(text)}
	for q.takeOne() {
		q.name = strings.Trim(q.name, " ,\t\n")
	}
	return q
}

// takeOne takes one qualifier off; false when none is left, or nothing would
// be.
func (q *qualifiedText) takeOne() bool {
	keep := func(rest string) bool {
		// The word for a kind of area alone is no name ("Land Bayern").
		if kind, _ := titleOf(rest); kind != "" || normalizeName(rest) == "" {
			return false
		}
		q.name = rest
		return true
	}
	if rest, ok := withoutHome(q.name); ok && keep(rest) {
		return true
	}
	// Behind a joining word a letter is a word of the name ("Neustadt a. D").
	if m := homeCode.FindStringSubmatch(q.name); m != nil && !joined.MatchString(m[1]) && keep(m[1]) {
		q.short = true
		return true
	}
	if q.postcode == "" {
		if at := postcodeWord.FindStringSubmatchIndex(q.name); at != nil {
			code, rest := q.name[at[2]:at[3]], q.name[:at[0]]+" "+q.name[at[1]:]
			if !strings.ContainsAny(rest, "0123456789") && keep(rest) {
				q.postcode = code
				return true
			}
		}
	}
	if q.lands == nil {
		if m := lastSegment.FindStringSubmatch(q.name); m != nil {
			if lands, short := landsNamed(m[2]+m[3], true); lands != nil && keep(m[1]) {
				q.lands, q.short = lands, q.short || short
				return true
			}
		}
		ws := strings.Fields(q.name)
		for i := max(1, len(ws)-3); i < len(ws); i++ {
			if lands, short := landsNamed(strings.Join(ws[i:], " "), false); lands != nil && keep(strings.Join(ws[:i], " ")) {
				q.lands, q.short = lands, q.short || short
				return true
			}
		}
	}
	if q.kind == "" {
		ws := strings.Fields(q.name)
		for n := min(titleWords, len(ws)-1); n > 0; n-- {
			for _, at := range []int{0, len(ws) - n} {
				kind, land := titleOf(strings.Join(ws[at:at+n], " "))
				if kind != "" && keep(strings.Join(slices.Delete(slices.Clone(ws), at, at+n), " ")) {
					q.kind, q.titleLand = kind, land
					return true
				}
			}
		}
	}
	return false
}

// titleWords is the most words a title has.
var titleWords = func() int {
	most := 1
	for _, t := range germany.Titles {
		most = max(most, len(strings.Fields(t.Words)))
	}
	return most
}()

// titleOf is the kind of area a text is a title of ("Insel", "Stadt", "Freie
// Hansestadt"), "" for none, and the key of the only Land it is borne in.
func titleOf(text string) (kind, land string) {
	fold := normalizeName(text)
	for _, t := range germany.Titles {
		if t.Words == fold {
			return t.Kind, t.Land
		}
	}
	for kind := range areaKinds {
		if isKindWord(fold, kind) {
			return kind, ""
		}
	}
	return "", ""
}

// landFolds are the folds of a Land's names: every one kept, in any language,
// and the words of its German one.
type landFolds struct {
	names map[string]bool
	words []string
}

// foldsOfLaender are the folds of each Land, by its key.
var foldsOfLaender = sync.OnceValue(func() map[string]landFolds {
	out := map[string]landFolds{}
	for _, l := range germany.Laender {
		f := landFolds{map[string]bool{normalizeName(l.NameEn): true}, strings.Fields(normalizeName(l.Name))}
		for _, n := range append([]string{l.Name}, l.Others...) {
			f.names[normalizeName(n)] = true
		}
		out[l.Key] = f
	}
	return out
})

// landsNamed are the keys of the Länder a text names: the one of that name, in
// any of the languages kept; else, short, the one of that ISO code or every one
// it is short for. A short form with no mark before it (apart false) counts
// only written as one, in capitals or with a full stop.
func landsNamed(text string, apart bool) (lands []string, short bool) {
	text = strings.TrimSpace(text)
	fold := normalizeName(text)
	folds := foldsOfLaender()
	if l, ok := germany.LandOf(func(l germany.Land) bool { return folds[l.Key].names[fold] }); ok {
		return []string{l.Key}, false
	}
	letters := strings.ReplaceAll(fold, " ", "")
	capitals := 0
	for _, r := range text {
		if unicode.IsUpper(r) {
			capitals++
		}
	}
	dotted := strings.Contains(text, ".")
	if !dotted && capitals < 2 && (!apart || len(letters) > 3) {
		return nil, false
	}
	if l, ok := germany.LandOf(func(l germany.Land) bool { return l.ISO == letters }); ok {
		return []string{l.Key}, true
	}
	for _, l := range germany.Laender {
		if shortensLand(letters, folds[l.Key].words) {
			lands = append(lands, l.Key)
		}
	}
	return lands, true
}

// shortensLand reports whether letters are short for a Land's name: some of
// its letters in their order, each word's first among them (NRW, BaWü), three
// at least of a name of one word (Nds.), and no more than half of all.
func shortensLand(letters string, name []string) bool {
	if len(name) == 1 && len(letters) < 3 || len(letters) < 2 || 2*len(letters) > len(strings.Join(name, ""))+1 {
		return false
	}
	rest := letters
	for i, word := range name {
		if rest == "" || rest[0] != word[0] {
			return false
		}
		next := ""
		if i+1 < len(name) {
			next = name[i+1][:1]
		}
		rest = rest[1:]
		for _, c := range []byte(word[1:]) {
			// The next word's first letter is left to it when nothing after
			// it is.
			if rest == "" || rest == next {
				break
			}
			if rest[0] == c {
				rest = rest[1:]
			}
		}
	}
	return rest == ""
}

// trueOfLand reports whether a place of an official key, or of a Land's, lies
// in the Land a text names.
func (q qualifiedText) trueOfLand(key string) bool {
	return strings.HasPrefix(key, q.titleLand) && (q.lands == nil || slices.ContainsFunc(q.lands, func(l string) bool { return strings.HasPrefix(key, l) }))
}

// spelledOut is a text without its abbreviated and its joining words, for the read of the
// names they may stand in; the text itself when nothing would be left.
func spelledOut(text string) string {
	// A bracket is a label's, not a person's: "(gemessen ab der ...)".
	if strings.Contains(text, "(") && !strings.ContainsAny(text, "./") {
		return text
	}
	var out []string
	for _, chunk := range strings.Fields(text) {
		chunk, _, _ = strings.Cut(chunk, "/")
		if strings.Contains(chunk, ".") {
			continue
		}
		if runeLen(normalizeName(chunk)) > 1 && !nameJoiners[normalizeName(chunk)] {
			out = append(out, chunk)
		}
	}
	if len(out) == 0 {
		return text
	}
	return strings.Join(out, " ")
}

// namesake reads a text that says more of a place than its name ("Köln NRW",
// "10115 Berlin", "Insel Sylt") or abbreviates it ("Rothenburg o.d.T."): the
// places of the name of which all of that is true. nil for a text that does
// neither, or when there is none.
func (rv *resolver) namesake(query string) (*Resolution, error) {
	q := readQualifiers(query)
	core := spelledOut(q.name)
	if !q.qualifies() && core == q.name {
		return nil, nil
	}
	found, err := rv.findCandidates(core, partCandidates, CandidateOptions{})
	if err != nil {
		return nil, err
	}
	var named []located
	for _, c := range locate(found) {
		if (q.kind == "" || c.Kind == q.kind) && namingOf(c.GazetteerRow).is(q.name) {
			named = append(named, c)
		}
	}
	if named, err = rv.inLands(named, q); err != nil || len(named) == 0 {
		return nil, err
	}
	credits := []string{}
	if q.postcode != "" {
		p, err := rv.reads.PostcodeOf(rv.ctx, q.postcode)
		if err != nil || p == nil {
			return nil, err
		}
		named = slices.DeleteFunc(named, func(c located) bool { return !p.of(c) })
		credits = []string{p.Family, p.TownFamily}
	}
	if len(named) == 0 {
		return nil, nil
	}
	// All that is asked is true of these, the best of them as of an exact one.
	rows := make([]GazetteerRow, len(named))
	for i, c := range named {
		rows[i] = c.GazetteerRow
		rows[i].Score += 1 - named[0].Score
	}
	j := judgeCandidates(rows, core, rv.lang, nil, nil)
	r, err := rv.listedResolution(j, rows, core)
	if err != nil {
		return nil, err
	}
	r.similar = false
	r.SourceIDs = credit(append(r.SourceIDs, credits...)...)
	return &r, nil
}

// inLands keeps the rows of which the Land a text names is true, reading it
// for those whose key tells none.
func (rv *resolver) inLands(rows []located, q qualifiedText) ([]located, error) {
	if q.lands == nil && q.titleLand == "" || len(rows) == 0 {
		return rows, nil
	}
	lands, err := rv.landsOf(rows)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(rows, func(c located) bool {
		key := lands[c.ID]
		if key == "" && c.AdminCode != nil {
			key = *c.AdminCode
		}
		return !q.trueOfLand(key)
	}), nil
}

// of reports whether a postcode is one of a place's: the place bears the name
// of its town, or holds its centre.
func (p Postcode) of(c located) bool {
	return p.Town != nil && namingOf(c.GazetteerRow).is(*p.Town) || distanceKm(c.lat, c.lon, p.Location.Lat, p.Location.Lon) <= radiusOf(c)
}

// SearchText is the text a search is made by and the Land it is made in: the
// name alone, without the home country, which every place here lies in, and
// without the Land a text states apart from the name or in a short form
// ("München, Bayern", "Köln NRW"), "" when it states none.
func SearchText(text string) (name, land string) {
	q := readQualifiers(text)
	if len(q.lands) != 1 || q.postcode != "" || !q.short && !lastSegment.MatchString(strings.TrimSpace(text)) {
		if rest, ok := withoutHome(text); ok {
			return rest, ""
		}
		return text, ""
	}
	return q.name, q.lands[0]
}

// placeKinds are the kinds the search says an area kind as.
var placeKinds = map[string][]Kind{"city": {"municipality", "locality"}, "island": {"locality"}, "district": {"district"}, "admin": {"state", "region"}}

// NamedBy reports whether a text of the place search names the place, by the
// rule the resolver answers by; false for a place that only starts with the
// text or holds it (Wienhausen for Wien). A postcode, a motorway asked by its
// number and a district asked by its id are what was asked for.
func (p Place) NamedBy(q Query) bool {
	if q.GeonameID != 0 || p.Postcode != nil || p.Kind == KindMotorway {
		return true
	}
	asked := q.Asked
	if asked == "" {
		asked = q.Text
	}
	names := []string{p.Name}
	if p.NameEn != nil {
		names = append(names, *p.NameEn)
	}
	n := namingOfNames(p.Kind == "municipality" && p.OfficialKey != nil && eightDigits.MatchString(*p.OfficialKey), names...)
	texts := []string{asked}
	if spelled, _, ok := townStationSpellings(asked); ok {
		texts = append(texts, spelled...)
	}
	if slices.ContainsFunc(texts, n.is) {
		return true
	}
	// What the text says besides the name must be true of the place; a
	// postcode is not known of it here.
	if t := readQualifiers(asked); t.postcode == "" && (t.kind == "" || slices.Contains(placeKinds[t.kind], p.Kind)) &&
		t.trueOfLand(regionOf(p)) && n.is(t.name) {
		return true
	}
	if p.Kind != KindJunction {
		return false
	}
	junction, _ := junctionCoreOf(asked)
	own, _ := junctionCoreOf(p.Name)
	road := askedJunctionRoad(asked)
	return junction != "" && wordSet(junction) == wordSet(own) && (road == "" || road == askedJunctionRoad(p.Name))
}

func regionOf(p Place) string {
	if p.RegionCode == nil {
		return ""
	}
	return *p.RegionCode
}
