package answers_test

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// The kinds of places a source's facts name are read one by one: what is not
// of its form is left out and said, and takes nothing else with it.
func TestTheKindsOfPlacesASourceNames(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	for name, c := range map[string]struct {
		stated string
		want   []string // word, German name
		radius []int
		wrong  bool
	}{
		"none":                 {},
		"an empty list":        {stated: `[]`},
		"two, one with radius": {stated: `[{"kind": "invented_rank", "names": {"de": "Stand"}, "radius_m": 300}, {"kind": "pump", "names": {"de": "Pumpe", "en": "Pump"}}]`, want: []string{"invented_rank Stand", "pump Pumpe"}, radius: []int{300, 0}},
		"the bounds":           {stated: `[{"kind": "a1", "names": {"de": "x"}, "radius_m": 50}, {"kind": "a2", "names": {"de": "x"}, "radius_m": 50000}]`, want: []string{"a1 x", "a2 x"}, radius: []int{50, 50000}},
		"too near":             {stated: `[{"kind": "a1", "names": {"de": "x"}, "radius_m": 49}]`, want: []string{"a1 x"}, radius: []int{0}, wrong: true},
		"too far":              {stated: `[{"kind": "a1", "names": {"de": "x"}, "radius_m": 50001}]`, want: []string{"a1 x"}, radius: []int{0}, wrong: true},
		"a radius in words":    {stated: `[{"kind": "a1", "names": {"de": "x"}, "radius_m": "300"}]`, want: []string{"a1 x"}, radius: []int{0}, wrong: true},
		"part of a metre":      {stated: `[{"kind": "a1", "names": {"de": "x"}, "radius_m": 300.5}]`, want: []string{"a1 x"}, radius: []int{0}, wrong: true},
		"no word, no name":     {stated: `[{"kind": "Not a word", "names": {"de": "x"}}, {"kind": "a1", "names": {"de": " "}}, {"kind": "a2", "names": {"de": "x"}}]`, want: []string{"a2 x"}, radius: []int{0}, wrong: true},
		"no list":              {stated: `"kinds"`, wrong: true},
	} {
		r := answers.Registered{Source: "s"}
		if c.stated != "" {
			r.Kinds = []byte(c.stated)
		}
		set, wrong := answers.NewSet([]answers.Registered{r})
		var got []string
		var radius []int
		for _, k := range set.PlaceKinds("s") {
			got, radius = append(got, k.Kind+" "+k.Names["de"]), append(radius, k.RadiusM)
		}
		if !slices.Equal(got, c.want) || !slices.Equal(radius, c.radius) || slices.Contains(wrong["s"], "kinds") != c.wrong {
			t.Errorf("%s: %q %v, wrong %v", name, got, radius, wrong)
		}
	}
	named, _ := answers.NewSet([]answers.Registered{{Source: "s", Kinds: []byte(`[{"kind": "a1", "names": {"de": "x", "uk": "y"}}]`)}})
	if !named.NamesKindsIn("de") || !named.NamesKindsIn("uk") || named.NamesKindsIn("fr") {
		t.Error("the languages kinds are named in")
	}
	set, _ := answers.NewSet(nil)
	if set.PlaceKinds("nobody") != nil {
		t.Error("a source nobody registered has kinds")
	}
}
