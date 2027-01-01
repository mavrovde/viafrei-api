package places

import (
	"slices"
	"strings"
)

// A register writes a stop's town in front ("Köln Neumarkt"), people write it
// behind ("Neumarkt Köln"): the same words, turned round where the town begins
// or ends. A stop or station that is stored under a turned form of the text is
// what the text names.

// turnedNames are the folds of text with its words turned round at each gap:
// "neumarkt koln" gives "koln neumarkt". None for a text of one word, or of
// more than a town and a stop have.
func turnedNames(text string) []string {
	ws := strings.Fields(normalizeName(text))
	if len(ws) < 2 || len(ws) > maxReadingWords+1 {
		return nil
	}
	var out []string
	for i := 1; i < len(ws); i++ {
		name := strings.Join(slices.Concat(ws[i:], ws[:i]), " ")
		bare, _ := transliterateDigraphs(name)
		for _, n := range []string{name, bare} {
			if !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	return out
}

// resolveTurned is the stop or station a turned form of the text names; nil
// where none bears one. A stop is called after its street, so a text that says a
// street of the town ("Bonner Straße, Alsdorf") is the street: one behind a
// comma, or one whose name says it is one.
func (rv *resolver) resolveTurned(query string, town *commaTown) (*Resolution, error) {
	names := turnedNames(query)
	if len(names) == 0 {
		return nil, nil
	}
	name, err := rv.reads.StopOfNames(rv.ctx, names)
	if err != nil || name == "" {
		return nil, err
	}
	found, err := rv.findCandidates(name, MaxCandidates, CandidateOptions{})
	if err != nil {
		return nil, err
	}
	found = slices.DeleteFunc(slices.Clone(found), func(c GazetteerRow) bool {
		return !transportKinds[c.Kind] || !slices.Contains(names, c.NameNorm)
	})
	j := judgeCandidates(found, name, rv.lang, nil, nil)
	if j == nil {
		return nil, nil
	}
	street, err := rv.resolveStreet(query)
	if err == nil && street == nil && town != nil && !strings.Contains(query, ",") && saysStreet(thingOf(*town)) {
		street, err = rv.streetInTown(thingOf(*town), *town)
	}
	if err != nil || street != nil {
		return street, err
	}
	r, err := rv.listedResolution(j, found, name)
	return &r, err
}
