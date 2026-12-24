package roads_test

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

// A network credits the families of what it states, each once and sorted;
// covering the point and stating nothing, the city network credits the
// families that cover it and any other network its own families among the
// permitted; not covering it, nothing; an unknown network nothing.
func TestPlaceLorryCreditsWhatItStates(t *testing.T) {
	stated := roads.PlaceLorry{Network: "sevas", Groups: []roads.PlaceLorryGroup{{Families: []string{"b", "a"}}},
		Restrictions: []roads.PlaceLorryRestriction{{Family: "c", Families: []string{"a", ""}}}, Priority: []roads.PlaceLorryPriority{{Family: "d"}}}
	permitted := []string{"lorry_sevas_nrw", "lorry_ivm_vorrangnetz"}
	for _, c := range []struct {
		p    roads.PlaceLorry
		want []string
	}{
		{stated, []string{"a", "b", "c", "d"}},
		{roads.PlaceLorry{Network: "city", Covered: true, CoveredFamilies: []string{"lorry_hh_gst_netz"}}, []string{"lorry_hh_gst_netz"}},
		{roads.PlaceLorry{Network: "ivm", Covered: true}, []string{"lorry_ivm_vorrangnetz"}},
		{roads.PlaceLorry{Network: "hb", Covered: true}, []string{}},
		{roads.PlaceLorry{Network: "sevas"}, []string{}},
		{roads.PlaceLorry{Network: "other", Covered: true}, []string{}},
	} {
		if got := c.p.Credited(permitted); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.p.Network, got, c.want)
		}
	}
}

// The permit families among some families, in their order, each once.
func TestPermitFamiliesOfKeepsThePermitFamilies(t *testing.T) {
	if got := roads.PermitFamiliesOf([]string{"x", "koeln_baustellen", "koeln_baustellen"}); !slices.Equal(got, []string{"koeln_baustellen"}) {
		t.Errorf("%v", got)
	}
	if got := roads.PermitFamiliesOf(nil); got == nil || len(got) != 0 {
		t.Errorf("none: %v", got)
	}
}

// A network's families are those given that have rows in it, in their order;
// a source registered later is one of them with no change here.
func TestLorryFamiliesOfAreThoseWithRowsInTheNetwork(t *testing.T) {
	before := answers.Use(answerseed.Set(answers.Registered{Source: "new_city", Rows: []string{"lorry:city"}}, answers.Registered{Source: "new_hb", Rows: []string{"lorry:hb"}},
		answers.Registered{Source: "new_none"}, answers.Registered{Source: "new_both", Rows: []string{"lorry:hb", "lorry:city"}}))
	t.Cleanup(func() { answers.Use(before) })
	given := []string{"new_both", "new_hb", "new_none", "new_city", "unheard_of"}
	for network, want := range map[string][]string{roads.LorryCityNetwork: {"new_both", "new_city"}, "hb": {"new_both", "new_hb"}, "ivm": {}} {
		if got := roads.LorryFamiliesOf(network, given); got == nil || !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", network, got, want)
		}
	}
}
