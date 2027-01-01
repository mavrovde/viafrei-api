package places

import (
	"regexp"
	"strings"
)

// A motorway junction by its everyday name. Our sources write one junction in
// one of two ways, "Kreuz Aachen" or "Frankfurter Kreuz", and people say
// either of any: "Aachener Kreuz", "AK Frankfurt". The two forms are one name,
// told by how German makes the one of the other, and whether there is such a
// junction is judged by our own junctions' names alone: a text whose other
// form is no name of ours is read as it is written.

var (
	// everydayName is the fold of an everyday name: the town's adjective, the
	// side of the town and the sort.
	everydayName = regexp.MustCompile(`^(.*\pL{2})er (?:autobahn)?((?:nord|sud)?(?:ost|west)?)(kreuz|dreieck)$`)
	// wordedName is the fold of the other form: the sort, then the town and a
	// side of it.
	wordedName = regexp.MustCompile(`^(?:autobahn)?(kreuz|dreieck|ak|ad) (.*?\pL{3})(?: ((?:nord|sud)?(?:ost|west)?))?$`)
)

// junctionSortWords are the words our sources put before a name for each sort
// of interchange, by the word a text says it with.
var junctionSortWords = map[string][]string{
	"kreuz": {"kreuz", "autobahnkreuz", "ak"}, "dreieck": {"dreieck", "autobahndreieck", "ad"},
	"ak": {"kreuz"}, "ad": {"dreieck"},
}

// otherJunctionNames are the folded names of the junction a text calls in the
// other form than it does, a road number behind it left out; none for a text
// that calls no interchange after a place.
func otherJunctionNames(text string) []string {
	fold := strings.TrimSpace(trailingRoadFold.ReplaceAllString(normalizeName(text), ""))
	var out []string
	if m := everydayName.FindStringSubmatch(fold); m != nil {
		for _, sort := range junctionSortWords[m[3]] {
			for _, town := range townsOfAdjective(m[1]) {
				out = append(out, strings.TrimSpace(sort+" "+town+" "+m[2]))
			}
		}
		return out
	}
	if m := wordedName.FindStringSubmatch(fold); m != nil {
		for _, stem := range adjectiveStems(m[2]) {
			out = append(out, stem+"er "+m[3]+junctionSortWords[m[1]][0])
		}
	}
	return out
}

// townsOfAdjective are the folded names whose adjective is stem + "er":
// Aachen-er, Karlsruhe-r, Brem(en)-er, and with the e of "-en" dropped
// Münch(e)n-er.
func townsOfAdjective(stem string) []string {
	out := []string{stem, stem + "e", stem + "en"}
	if short, ok := strings.CutSuffix(stem, "n"); ok {
		out = append(out, short+"en")
	}
	return out
}

// adjectiveStems is townsOfAdjective the other way: what stands before the
// "er" in the adjective of a folded town.
func adjectiveStems(town string) []string {
	out := []string{town}
	if short, ok := strings.CutSuffix(town, "e"); ok {
		out = append(out, short)
	}
	if short, ok := strings.CutSuffix(town, "en"); ok {
		out = append(out, short, short+"n")
	}
	return out
}

// resolveJunctionCalled answers a text that calls a junction of ours in the
// other form than our sources write it, on the road the text names; nil for
// none.
func (rv *resolver) resolveJunctionCalled(text string) (*Resolution, error) {
	names := otherJunctionNames(text)
	if len(names) == 0 {
		return nil, nil
	}
	own, err := rv.reads.JunctionOfNames(rv.ctx, names)
	if err != nil || own == "" {
		return nil, err
	}
	core, _ := junctionCoreOf(own)
	if road := askedJunctionRoad(text); road != "" {
		own += " (" + road + ")"
	}
	return rv.resolveJunction(core, own)
}
