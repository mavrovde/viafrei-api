package parking_test

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// ruleNo is the number of the name rule for a group or vehicle.
func ruleNo(t *testing.T, word string) int {
	t.Helper()
	i := slices.IndexFunc(parking.OSMNameRules, func(r parking.OSMNameRule) bool { return r.Who == word || r.Vehicle == word })
	if i < 0 {
		t.Fatalf("no rule for %s", word)
	}
	return i + 1
}

func TestRuleOfReadsTheTagAndTheName(t *testing.T) {
	req.Covers(t, "FR-PARK-002")
	for name, c := range map[string]struct {
		access            *string
		names             []string
		who, vehicles, by []string
	}{
		"nothing stated":                 {},
		"an empty tag":                   {access: sp(" ; ")},
		"a value that names nobody":      {access: sp("designated;unknown")},
		"one value":                      {access: sp("customers"), who: []string{"customers"}, by: []string{"access"}},
		"several, in the list's order":   {access: sp("Private; customers"), who: []string{"customers", "private"}, by: []string{"access"}},
		"a vehicle":                      {access: sp("hgv"), vehicles: []string{"lorry"}, by: []string{"access"}},
		"the name alone":                 {names: []string{"residents"}, who: []string{"residents"}, by: []string{"name"}},
		"the name over a tag for all":    {access: sp("yes"), names: []string{"employees"}, who: []string{"employees"}, by: []string{"access", "name"}},
		"visitors do not close a tag":    {access: sp("yes"), names: []string{"visitors"}, who: []string{"public", "visitors"}, by: []string{"access", "name"}},
		"privat says who owns it":        {access: sp("customers"), names: []string{"private"}, who: []string{"customers"}, by: []string{"access"}},
		"privat where nothing else does": {names: []string{"private"}, who: []string{"private"}, by: []string{"name"}},
		"privat over an unread value":    {access: sp("designated;foo"), names: []string{"private"}, who: []string{"private"}, by: []string{"name"}},
		"a public lorry park":            {access: sp("yes"), names: []string{"lorry"}, who: []string{"public"}, vehicles: []string{"lorry"}, by: []string{"access", "name"}},
	} {
		var numbers []int
		for _, w := range c.names {
			numbers = append(numbers, ruleNo(t, w))
		}
		got := parking.RuleOf(c.access, numbers, true)
		if !slices.Equal(got.Who, c.who) || !slices.Equal(got.Vehicles, c.vehicles) || !slices.Equal(got.StatedBy, c.by) || !got.Closed {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// Every value and word read is in the closed lists an answer names.
func TestTheRulesNameTheClosedListsAlone(t *testing.T) {
	check := func(who, vehicle string) {
		if (who == "") == (vehicle == "") || (who != "" && !slices.Contains(parking.WhoMayPark, who)) || (vehicle != "" && !slices.Contains(parking.ForVehicles, vehicle)) {
			t.Errorf("%q %q is not one word of a closed list", who, vehicle)
		}
	}
	for _, v := range slices.Sorted(maps.Keys(parking.OSMAccessValues)) {
		check(parking.OSMAccessValues[v].Who, parking.OSMAccessValues[v].Vehicle)
	}
	for _, r := range parking.OSMNameRules {
		check(r.Who, r.Vehicle)
		for _, w := range r.Stems() {
			if w == "" || w != strings.ToLower(w) || strings.ContainsFunc(w, func(c rune) bool { return !unicode.IsLetter(c) }) {
				t.Errorf("%s: the stem %q is no plain word", r.Pattern, w)
			}
		}
	}
}
