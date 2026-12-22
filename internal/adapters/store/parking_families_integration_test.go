//go:build integration

package store_test

import (
	"context"
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// firstRuleGives is what the parking reads' rule means, spelt out: the
// families of $1 whose first rule by priority is found and judged for each,
// for an own key when $2.
const firstRuleGives = `select coalesce(array_agg(x.f), '{}') from unnest($1::text[]) x(f)
  left join lateral (select k.excluded, k.display_class, k.audience, k.hold_reason
    from contract_source_rules k where x.f ~ k.pattern order by k.priority limit 1) k on true
 where not coalesce(k.excluded, false) and coalesce(k.display_class, 'open') <> 'withhold'
   and (coalesce(k.audience, 'public') = 'public' or $2) and k.hold_reason is null`

// The families a parking read keeps, whose first rule is looked for only
// when a rule that keeps rows back matches, are those the first rule of each
// gives: for every family the register holds, one no
// rule matches and those of planted rules that overlap in both orders; for a
// public key and an own one, and a read without the key's setting as for a
// public one.
func TestTheKeptParkingFamiliesAreThoseTheirFirstRuleGives(t *testing.T) {
	req.Covers(t, "LIC-010")
	_, cp := private(t)
	plantHeldRule(t, cp, -10, "^heldchk_d$", "own", "open", "")
	plantHeldRule(t, cp, -9, "^heldchk_a$", "public", "open", "pending review")
	plantHeldRule(t, cp, -8, "^heldchk_e", "public", "open", "")
	plantHeldRule(t, cp, -7, "^heldchk_", "public", "withhold", "")
	plantHeldRule(t, cp, -6, "^heldchk_b", "public", "open", "")
	ctx := bounded(t)
	conn, err := cp.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	var fams []string
	if err := conn.QueryRow(ctx, `select array_agg(f order by f) from (select source_ref f from public.contract_sources
	   union select unnest('{heldchk_a,heldchk_b,heldchk_c,heldchk_d,heldchk_e,heldfrei_f}'::text[])) x`).Scan(&fams); err != nil {
		t.Fatal(err)
	}
	for _, own := range []string{"", "off", "on"} {
		if own != "" {
			if _, err := conn.Exec(ctx, `select set_config('viafrei_api.own_key', $1, false)`, own); err != nil {
				t.Fatal(err)
			}
		}
		var got, want []string
		if err := conn.QueryRow(ctx, store.ShownFamilies("$1::text[]"), fams).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if err := conn.QueryRow(ctx, firstRuleGives, fams, own == "on").Scan(&want); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("own key %q: of %d families kept %v, want %v", own, len(fams), got, want)
		}
		planted := []string{"heldchk_e", "heldfrei_f"}
		if own == "on" {
			planted = []string{"heldchk_d", "heldchk_e", "heldfrei_f"}
		}
		if p := slices.DeleteFunc(slices.Clone(got), func(f string) bool { return len(f) < 5 || f[:4] != "held" }); !slices.Equal(p, planted) {
			t.Errorf("own key %q: of the planted families kept %v, want %v", own, p, planted)
		}
	}
}
