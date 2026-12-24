package features_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// first is the answer of an answer and its fake.
func first(a features.Answer[parking.Site], _ *fake) features.Answer[parking.Site] { return a }

// TestParkingNamesASwitchedOffFamilyAsUnavailable (api#111 K5, B9): with the
// family whose terms need accepting switched off on the instance, no key
// gets its report, whatever the request accepts: the site keeps the report
// of another family, the switched-off one is neither credited nor offered,
// and the answer names it as unavailable. Without the switch nothing is.
func TestParkingNamesASwitchedOffFamilyAsUnavailable(t *testing.T) {
	req.Covers(t, "FR-PARK-003", "SEC-030")
	accepted := access.WithAccepted(context.Background(), []string{"p2-terms-1"})
	ask := func(disabled []string, k access.Record, gatedOff ...bool) (features.Answer[parking.Site], *fake) {
		t.Helper()
		f := &fake{parks: []parking.Site{{ID: "a", Family: "p1", Occupancy: free(3, "p1")}}}
		svc := features.New(features.Repositories{Register: f, Charging: f, Parking: f, Places: f},
			features.Settings{Language: "en", PartDeadline: 50 * time.Millisecond, Disabled: disabled, TermsGatedOff: len(gatedOff) > 0},
			func() time.Time { return now })
		a, err := svc.Parking(accepted, k, parking.Query{})
		if err != nil {
			t.Fatal(err)
		}
		return a, f
	}
	for _, k := range []access.Record{ownKey("commercial", allScopes, everything...), key("commercial", allScopes, everything...)} {
		a, f := ask([]string{"p2"}, k)
		if !slices.Equal(a.Unavailable, []string{"p2"}) || a.Partial || !a.Unanswered {
			t.Errorf("%s key: unavailable %v, partial %v", k.Audience, a.Unavailable, a.Partial)
		}
		if slices.Contains(f.gotListed, "p2") || slices.Contains(f.gotOccupancy, "p2") || a.Terms != nil || len(a.Withheld) != 0 || !slices.Equal(names(a.Families), []string{"p1"}) {
			t.Errorf("%s key: listed %v, reports of %v, terms %+v, withheld %v, credited %v", k.Audience, f.gotListed, f.gotOccupancy, a.Terms, a.Withheld, names(a.Families))
		}
	}
	// The one switch (sources.terms_gated_off) does the same without naming
	// the family.
	if a, f := ask(nil, ownKey("commercial", allScopes, everything...), true); !slices.Equal(a.Unavailable, []string{"p2"}) || a.Partial || !a.Unanswered || slices.Contains(f.gotListed, "p2") || a.Terms != nil {
		t.Errorf("the switch: unavailable %v, partial %v, listed %v, terms %+v", a.Unavailable, a.Partial, f.gotListed, a.Terms)
	}
	// A key whose plan does not carry the family (api#111 A3) is told
	// nothing of the switch, by name or by the one switch: it is answered
	// as it is without the switch.
	plain, _ := ask(nil, ownKey("commercial", allScopes, "e1", "p1", "pl"))
	for _, a := range []features.Answer[parking.Site]{
		first(ask([]string{"p2"}, ownKey("commercial", allScopes, "e1", "p1", "pl"))),
		first(ask(nil, ownKey("commercial", allScopes, "e1", "p1", "pl"), true)),
	} {
		if len(a.Unavailable) != 0 || a.Unanswered || a.Partial != plain.Partial || len(a.Items) != 1 || !slices.Equal(names(a.Families), []string{"p1"}) {
			t.Errorf("a plan without the family: unavailable %v, partial %v (%v without the switch), items %+v", a.Unavailable, a.Partial, plain.Partial, a.Items)
		}
	}
	if a, _ := ask(nil, ownKey("commercial", allScopes, everything...)); len(a.Unavailable) != 0 || a.Partial {
		t.Errorf("nothing switched off: unavailable %v, partial %v", a.Unavailable, a.Partial)
	}
	// A public key is refused the family by its audience, which is not the
	// instance's switch: nothing is named unavailable, and no terms are
	// offered to a key that cannot accept them.
	if a, f := ask(nil, key("commercial", allScopes, everything...)); len(a.Unavailable) != 0 || a.Unanswered || !a.Partial || slices.Contains(f.gotListed, "p2") || a.Terms != nil {
		t.Errorf("a public key: unavailable %v, partial %v, listed %v, terms %+v", a.Unavailable, a.Partial, f.gotListed, a.Terms)
	}
}

// TestNearbySaysThatItsParkingIsUnavailable: what is around a position tells a
// parking family switched off on the instance from one withheld from the key.
func TestNearbySaysThatItsParkingIsUnavailable(t *testing.T) {
	req.Covers(t, "FR-PARK-003", "SEC-033")
	for name, c := range map[string]struct {
		disabled             []string
		key                  access.Record
		withheld, unanswered bool
	}{
		"all read":     {nil, ownKey("commercial", allScopes, everything...), false, false},
		"switched off": {[]string{"p2"}, ownKey("commercial", allScopes, everything...), false, true},
		"withheld":     {nil, key("commercial", allScopes, everything...), true, false},
	} {
		f := &fake{parks: []parking.Site{{ID: "a", Family: "p1", Occupancy: free(3, "p1")}}}
		svc := features.New(features.Repositories{Register: f, Charging: f, Parking: f, Places: f},
			features.Settings{Language: "en", PartDeadline: time.Second, Disabled: c.disabled}, func() time.Time { return now })
		a, err := svc.Nearby(access.WithAccepted(context.Background(), []string{"p2-terms-1"}), c.key, features.NearbyQuery{Categories: []string{"parking"}})
		if err != nil || a.Meta.Partial != c.withheld || a.Meta.Unanswered != c.unanswered {
			t.Errorf("%s: withheld %v, unanswered %v, %v", name, a.Meta.Partial, a.Meta.Unanswered, err)
		}
	}
}
