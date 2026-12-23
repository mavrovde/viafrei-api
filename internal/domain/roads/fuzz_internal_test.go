package roads

import (
	"strings"
	"testing"
)

// FuzzRawCodes (#105 B3): the words a raw code is looked for in are a
// publisher's. Whatever they are, no rule panics, and a text that writes
// no listed code in any spelling is neither left out nor changed.
// Seed corpus: testdata/fuzz/FuzzRawCodes (test/fuzz/targets.tsv).
func FuzzRawCodes(f *testing.F) {
	for _, s := range []string{"A8 roadClosed", "STATIONARY_TRAFFIC", "a__b foo_ _x", "https://example.org/a__b", "foo__bar@example.de", "ä_ö ICE", "A 9 | roadworks", ""} {
		f.Add(s)
	}
	listed := keysOf(rawCodeTerms)
	f.Fuzz(func(t *testing.T, s string) {
		has, out := HasRawCode(s) || HasRawCodeInEnglish(s), WithoutRawCodes(s)
		flat := strings.ToLower(strings.ReplaceAll(s, "_", ""))
		for _, c := range listed {
			if strings.Contains(flat, strings.ToLower(c)) {
				return
			}
		}
		if has || out != s {
			t.Fatalf("%q writes no code: left out %v, answered %q", s, has, out)
		}
	})
}

// FuzzBeforeParty: a city roadwork's title, description and place are a
// publisher's words. Whatever they are, the rules that end them before a
// person's label never panic.
// Seed corpus: testdata/fuzz/FuzzBeforeParty (test/fuzz/targets.tsv).
func FuzzBeforeParty(f *testing.F) {
	for _, s := range []string{"Hauptstr. 5, Auftraggeber: X", "Tel. 0234 12345", "a‑b c Bauherr", "ü a@b.de", "\xff Firma", ""} {
		f.Add(s)
	}
	f.Fuzz(func(_ *testing.T, s string) {
		unnamed(s)
		withoutParty(s)
	})
}
