package spot

import (
	"math"
	"slices"
	"testing"
)

// The cases are the platform's own spot rule tests, ported.

func sp(s string) *string { return &s }
func ip(n int) *int       { return &n }

func c(k Kind, key string, metres float64, category *int) Candidate {
	return Candidate{Kind: k, Key: key, Metres: metres, Category: category}
}

func radius(t *testing.T, r Rule, acc float64) any {
	t.Helper()
	m, ok := Radius(r, acc)
	if !ok {
		return nil
	}
	return m
}

// TestRadiusIsBasePlusAccuracyCappedAndNoneBeyondTheLimit.
func TestRadiusIsBasePlusAccuracyCappedAndNoneBeyondTheLimit(t *testing.T) {
	for _, x := range []struct {
		r    Rule
		acc  float64
		want any
	}{
		{rules.Fuel, 0, 40.0}, {rules.Fuel, 10, 50.0}, {rules.Fuel, 75, 75.0}, {rules.Fuel, 76, nil},
		{rules.Charging, 10, 35.0}, {rules.Charging, 50, 50.0}, {rules.Charging, 51, nil},
		{rules.Rest, 150, 300.0}, {rules.Rest, math.NaN(), nil}, {rules.Rest, -1, nil},
	} {
		if got := radius(t, x.r, x.acc); got != x.want {
			t.Errorf("%+v at %v: %v, want %v", x.r, x.acc, got, x.want)
		}
	}
}

// TestStationRuleFollowsTheCategory: 1 to 2 hubs, 3 to 4 mid, the rest
// and a station of no category halts.
// rules are the service's default reach (spot.* settings), as the tests
// read them.
var rules = Rules{
	Fuel:       Rule{Base: 40, Cap: 75, MaxAcc: 75},
	Charging:   Rule{Base: 25, Cap: 50, MaxAcc: 50},
	StationHub: Rule{Base: 250, Cap: 300, MaxAcc: 150}, StationMid: Rule{Base: 150, Cap: 200, MaxAcc: 150},
	StationHalt: Rule{Base: 80, Cap: 120, MaxAcc: 150},
	Rest:        Rule{Base: 200, Cap: 300, MaxAcc: 150},
	PerKind:     3,
}

func TestStationRuleFollowsTheCategory(t *testing.T) {
	for _, x := range []struct {
		cat  *int
		want Rule
	}{{ip(1), rules.StationHub}, {ip(2), rules.StationHub}, {ip(3), rules.StationMid}, {ip(4), rules.StationMid}, {ip(5), rules.StationHalt}, {ip(7), rules.StationHalt}, {nil, rules.StationHalt}} {
		if got := rules.Station(x.cat); got != x.want {
			t.Errorf("%v: %+v", x.cat, got)
		}
	}
	if rules.MaxAcc() != 150 || rules.ReadM(Fuel) != 75 || rules.ReadM(Charging) != 50 || rules.ReadM(Station) != 300 || rules.ReadM(Rest) != 300 {
		t.Error("the bounds moved")
	}
	// The read reaches the largest station cap, whichever category holds it.
	wide := rules
	wide.StationHalt.Cap = 400
	if wide.ReadM(Station) != 400 || (Rules{Fuel: Rule{MaxAcc: 9}, Rest: Rule{MaxAcc: 12}}).MaxAcc() != 12 {
		t.Error("the bounds moved")
	}
}

// TestChooseTakesOnlyACandidateInsideItsRadius.
func TestChooseTakesOnlyACandidateInsideItsRadius(t *testing.T) {
	if _, ok := rules.Choose([]Candidate{c(Fuel, "a", 51, nil)}, 10); ok {
		t.Error("51 m at acc 10")
	}
	if got, ok := rules.Choose([]Candidate{c(Fuel, "a", 50, nil)}, 10); !ok || got.Key != "a" {
		t.Error("50 m at acc 10")
	}
	if got, ok := rules.Choose([]Candidate{c(Station, "s", 259, ip(2))}, 10); !ok || got.Key != "s" {
		t.Error("hub at 259 m")
	}
	if _, ok := rules.Choose([]Candidate{c(Station, "s", 259, ip(6)), c(Fuel, "n", math.NaN(), nil)}, 10); ok {
		t.Error("halt at 259 m or a NaN distance")
	}
}

// TestChooseOrdersKindsThenDistanceThenKey.
func TestChooseOrdersKindsThenDistanceThenKey(t *testing.T) {
	if !slices.Equal(Order, []Kind{Fuel, Station, Charging, Rest}) {
		t.Errorf("order %v", Order)
	}
	all := []Candidate{c(Rest, "r", 1, nil), c(Charging, "c", 2, nil), c(Station, "s", 3, ip(2)), c(Fuel, "f", 40, nil)}
	for n, want := range map[int]Kind{4: Fuel, 3: Station, 2: Charging, 1: Rest} {
		if got, _ := rules.Choose(all[:n], 0); got.Kind != want {
			t.Errorf("%d: %s, want %s", n, got.Kind, want)
		}
	}
	for _, x := range []struct {
		in   []Candidate
		want string
	}{
		{[]Candidate{c(Fuel, "b", 20, nil), c(Fuel, "a", 30, nil)}, "b"},
		{[]Candidate{c(Fuel, "b", 20, nil), c(Fuel, "a", 20, nil)}, "a"},
		{[]Candidate{c(Fuel, "a", 20, nil), c(Fuel, "b", 20, nil)}, "a"},
	} {
		if got, _ := rules.Choose(x.in, 0); got.Key != x.want {
			t.Errorf("%v: %s", x.in, got.Key)
		}
	}
}

// TestAskIsInGermanyAndValidUpTo150.
func TestAskIsInGermanyAndValidUpTo150(t *testing.T) {
	for _, x := range []struct {
		a             Ask
		inDE, matches bool
	}{
		{Ask{50.95, 6.92, 12}, true, true},
		{Ask{50.95, 6.92, 150}, true, true},
		{Ask{50.95, 6.92, 151}, true, false},
		{Ask{48.85, 2.35, 10}, false, false},
		{Ask{50.95, math.Inf(1), 10}, false, false},
		{Ask{50.95, 6.92, -1}, false, false},
	} {
		if x.a.InGermany() != x.inDE || x.a.Valid(rules) != x.matches {
			t.Errorf("%+v: %v %v", x.a, x.a.InGermany(), x.a.Valid(rules))
		}
	}
}

// TestHitOfNamesThePageAndItsLabel: the slug and label of each kind as the
// platform's spot service builds them; a stored slug kept, the keyed one
// when none is stored; a row that cannot name its page is no hit.
func TestHitOfNamesThePageAndItsLabel(t *testing.T) {
	for _, x := range []struct {
		c    Candidate
		want Hit
	}{
		{Candidate{Kind: Fuel, Key: "a2", Who: sp("ARAL"), Name: sp("Aral Köln"), Street: sp(" Ring 1 "), Slug: sp("aral-koeln-ring")}, Hit{Kind: Fuel, Slug: "aral-koeln-ring", Label: "ARAL, Ring 1"}},
		{Candidate{Kind: Fuel, Key: "a2", Who: sp(""), Name: sp("Freie Tankstelle"), City: sp("aral")}, Hit{Kind: Fuel, Slug: "freie-tankstelle-aral-fjldnharpw", Label: "Freie Tankstelle"}},
		{Candidate{Kind: Charging, Key: "ocpi_x:S-1", Family: "ocpi_x", Site: sp("S-1"), Name: sp("Parkhaus Zentrum"), Street: sp("Ölweg")}, Hit{Kind: Charging, Slug: "parkhaus-zentrum-oelweg-cdejtgrdhj", Label: "Parkhaus Zentrum, Ölweg"}},
		{Candidate{Kind: Charging, Family: "f", Site: sp("1"), Who: sp("EnBW"), Slug: sp("enbw-ulm")}, Hit{Kind: Charging, Slug: "enbw-ulm", Label: "EnBW"}},
		{Candidate{Kind: Station, Name: sp(" Köln Hbf "), Slug: sp("koeln-hbf")}, Hit{Kind: Station, Slug: "koeln-hbf", Label: "Köln Hbf"}},
		{Candidate{Kind: Rest, Name: sp("Allertal"), Road: sp("A7")}, Hit{Kind: Rest, Slug: "a7", Road: sp("A7"), Label: "Allertal, A7"}},
	} {
		got, ok := HitOf(x.c)
		if !ok || got.Kind != x.want.Kind || got.Slug != x.want.Slug || got.Label != x.want.Label || (got.Road == nil) != (x.want.Road == nil) || (got.Road != nil && *got.Road != *x.want.Road) {
			t.Errorf("%+v: %+v %v, want %+v", x.c, got, ok, x.want)
		}
	}
	for _, none := range []Candidate{{Kind: Charging, Family: "f"}, {Kind: Station, Slug: sp(" ")}, {Kind: Rest}} {
		if _, ok := HitOf(none); ok {
			t.Errorf("%+v named a page", none)
		}
	}
}
