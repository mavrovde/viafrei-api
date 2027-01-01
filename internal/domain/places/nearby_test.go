package places_test

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func near(ms ...int) []places.NeedPlace {
	out := make([]places.NeedPlace, len(ms))
	for i, m := range ms {
		out[i] = places.NeedPlace{Name: new(string(rune('z' - i))), DistanceM: m}
	}
	return out
}

func TestPickNeedWidensAsThePlatformsCards(t *testing.T) {
	req.Covers(t, "FR-PLACE-001")
	for name, c := range map[string]struct {
		need    string
		found   []places.NeedPlace
		radius  int
		widened bool
		shown   int
	}{
		"enough inside the first radius": {"food", near(900, 100, 500, 1200), 1000, false, 3},
		"widened to the third's km":      {"food", near(300, 1500, 2100, 4000), 3000, true, 3},
		"never beyond the widest":        {"health", near(4900, 4950, 4990), 5000, true, 3},
		"fewer than enough":              {"police", near(100), 5000, true, 1},
		"none":                           {"toilets", nil, 5000, true, 0},
		"at most five":                   {"groceries", near(1, 2, 3, 4, 5, 6), 1000, false, 5},
		"the base when the third is in":  {"lodging", near(100, 200, 1900), 2000, false, 3},
	} {
		p := places.PickNeed(c.need, places.NeedFound{Places: c.found})
		if p.RadiusM != c.radius || p.Widened != c.widened || len(p.Places) != c.shown || p.Need != c.need || p.Total < len(p.Places) {
			t.Errorf("%s: %+v", name, p)
		}
	}
	p := places.PickNeed("food", places.NeedFound{Places: []places.NeedPlace{{Name: new("b"), DistanceM: 5}, {Name: new("a"), DistanceM: 5}}})
	if *p.Places[0].Name != "a" {
		t.Errorf("a tie goes by name: %+v", p.Places)
	}
}

// A need's total is every place within the radius picked, of which at most
// five are listed (mcp #294: "5 of 41"): the count at that whole kilometre,
// never fewer than the places read inside it.
func TestANeedsTotalCountsEveryPlaceInsideItsRadius(t *testing.T) {
	req.Covers(t, "FR-PLACE-001")
	p := places.PickNeed("food", places.NeedFound{Places: near(1, 2, 3, 4, 5, 6), CountedM: 1000, Total: 41})
	if p.RadiusM != 1000 || len(p.Places) != 5 || p.Total != 41 {
		t.Errorf("listed %d of %d within %d m", len(p.Places), p.Total, p.RadiusM)
	}
	p = places.PickNeed("food", places.NeedFound{Places: near(300, 1500, 2100), CountedM: 3000, Total: 4})
	if p.RadiusM != 3000 || p.Total != 4 {
		t.Errorf("widened: listed %d of %d within %d m", len(p.Places), p.Total, p.RadiusM)
	}
	// A count in another radius is not this radius's.
	if p = places.PickNeed("food", places.NeedFound{Places: near(300, 1500, 2100), CountedM: 5000, Total: 9}); p.Total != 3 {
		t.Errorf("a count of another radius: total %d", p.Total)
	}
	if places.NeedBaseM("health") != 2000 || places.NeedBaseM("no_such_need") != 0 {
		t.Error("the first radii")
	}
	if p = places.PickNeed("police", places.NeedFound{Places: near(100, 200)}); p.Total != 2 {
		t.Errorf("no count read: total %d", p.Total)
	}
}

func TestRestAreasAreNoJunctions(t *testing.T) {
	req.Covers(t, "FR-PLACE-001")
	for name, want := range map[string]bool{"Rastplatz Hammerbach": true, "Tank und Rastanlage Köln": true, "Raststätte Nord": true,
		"Parkplatz": true, "Köln-Ost": false, "Autohofstraße": false} {
		if got := places.IsRestAreaName(name); got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// TestTheNarrowNeedsArePartsOfTheirNeeds: pharmacy and cash_machine (mcp
// #294 B3) are needs of their own, each with the radius of the need whose
// kinds hold all of its own (places.NeedWithin), read over that need's
// index.
func TestTheNarrowNeedsArePartsOfTheirNeeds(t *testing.T) {
	want := map[string][]string{"pharmacy": {"amenity=pharmacy", "healthcare=pharmacy"}, "cash_machine": {"amenity=atm"}}
	for need, kinds := range want {
		if !slices.Contains(places.Needs, need) || !slices.Equal(places.NeedKinds[need], kinds) {
			t.Errorf("%s: kinds %v, want %v (listed %v)", need, places.NeedKinds[need], kinds, slices.Contains(places.Needs, need))
		}
		within := places.NeedWithin[need]
		for _, k := range kinds {
			if !slices.Contains(places.NeedKinds[within], k) {
				t.Errorf("%s: %s is no kind of %q", need, k, within)
			}
		}
		if places.NeedBaseM(need) != places.NeedBaseM(within) {
			t.Errorf("%s: radius %d, %s's %d", need, places.NeedBaseM(need), within, places.NeedBaseM(within))
		}
	}
	if len(places.NeedWithin) != len(want) {
		t.Errorf("narrow needs %v", places.NeedWithin)
	}
}
