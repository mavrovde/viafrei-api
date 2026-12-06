package energy_test

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

func TestTownOfLinksTheNearestGemeindeTheTownNames(t *testing.T) {
	ptr := func(s string) *string { return &s }
	cands := []energy.TownCandidate{
		{AGS: "06412000", Name: "Frankfurt am Main", Slug: ptr("frankfurt-am-main"), DistanceM: 900},
		{AGS: "06438001", Name: "Offenbach", DistanceM: 5000},
	}
	for name, c := range map[string]struct {
		city  *string
		cands []energy.TownCandidate
		want  string
	}{
		"no town":                              {nil, cands, ""},
		"a town of no letters":                 {ptr("--"), cands, ""},
		"the town starts the Gemeinde's name":  {ptr("Frankfurt"), cands, "06412000"},
		"the Gemeinde's name starts the town":  {ptr("Berlin-Charlottenburg"), []energy.TownCandidate{{AGS: "11000000", Name: "Berlin", DistanceM: 10}}, "11000000"},
		"umlauts fold as a slug":               {ptr("Muenchen"), []energy.TownCandidate{{AGS: "09162000", Name: "München", DistanceM: 10}}, "09162000"},
		"not at a word boundary":               {ptr("Frank"), cands, ""},
		"a later candidate":                    {ptr("Offenbach"), cands, "06438001"},
		"too far, whatever its name":           {ptr("Offenbach"), []energy.TownCandidate{{AGS: "06438001", Name: "Offenbach", DistanceM: energy.SiteTownMaxM + 1}}, ""},
		"exactly at the limit":                 {ptr("Offenbach"), []energy.TownCandidate{{AGS: "06438001", Name: "Offenbach", DistanceM: energy.SiteTownMaxM}}, "06438001"},
		"a Verbandsgemeinde key is no page":    {ptr("Offenbach"), []energy.TownCandidate{{AGS: "064380", Name: "Offenbach", DistanceM: 1}}, ""},
		"a candidate of no letters is skipped": {ptr("Offenbach"), []energy.TownCandidate{{AGS: "06438002", Name: "-", DistanceM: 1}, cands[1]}, "06438001"},
	} {
		got := energy.TownOf(c.city, c.cands)
		if (got == nil) != (c.want == "") || (got != nil && got.AGS != c.want) {
			t.Errorf("%s: %+v, want %q", name, got, c.want)
		}
	}
	if got := energy.TownOf(ptr("Frankfurt"), cands); got.Name != "Frankfurt am Main" || got.Slug == nil || *got.Slug != "frankfurt-am-main" {
		t.Errorf("the town's fields: %+v", got)
	}
}

func TestASiteExitsSlugIsItsExitPage(t *testing.T) {
	no := "68"
	if got := (energy.SiteExit{Road: "A5", JunctionNo: &no, Name: "Weil am Rhein"}).Slug(); got != "exit-68-weil-am-rhein" {
		t.Errorf("numbered: %s", got)
	}
	if got := (energy.SiteExit{Road: "A7", Name: "Hamburg-Elbinsel"}).Slug(); got != "exit-hamburg-elbinsel" {
		t.Errorf("unnumbered: %s", got)
	}
}
