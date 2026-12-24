//go:build integration

package store_test

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestTheRulesReadOnceGiveTheSameFamilies (#566): the families of an array
// the source rules give to a key are the same whether each family is matched
// against each pattern or the rules that list whole names are read as lists,
// for the rules the database holds and for ones that cross: a list before and
// behind a pattern of the same family, two lists of one name, lists that are
// none (a sign with a meaning, a capital, one end open), an empty one, and a
// rule of ViaFrei's own keys.
func TestTheRulesReadOnceGiveTheSameFamilies(t *testing.T) {
	req.Covers(t, "SEC-030")
	_, cp := private(t)
	ownerExec(t, cp, `insert into public.contract_source_rules (priority, pattern, excluded, audience, display_class) values
	  (-9, '^(zz_a|zz_b)$', false, 'public', 'open'),
	  (-8, '^zz_', false, 'public', 'withhold'),
	  (-7, '^(zz_c|zz_d)$', false, 'public', 'open'),
	  (-6, '^(yy_a|yy_own)$', false, 'own', null),
	  (-5, '^(yy_a|yy_b)$', true, null, null),
	  (-4, '^(xx.a|xx_b)$', false, 'public', 'withhold'),
	  (-3, '^(Ww_a|ww_b)$', false, 'public', 'withhold'),
	  (-2, '^(vv_a|vv_b)', false, 'public', 'withhold'),
	  (-1, '^()$', true, null, null)`)
	ctx := bounded(t)
	conn, err := cp.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	all := []string{"zz_a", "zz_b", "zz_c", "zz_d", "zz_e", "yy_a", "yy_own", "yy_b", "yy_c", "xx.a", "xx-a", "xx_b", "Ww_a", "ww_a", "ww_b",
		"vv_a", "vv_ab", "vv_c", "", "unruled"}
	var held []string
	if err := conn.QueryRow(ctx, `select array_agg(distinct f) from (select source_ref f from contract_sources
	   union select regexp_split_to_table(btrim(pattern, '^()$'), '[|]') from contract_source_rules) x`).Scan(&held); err != nil || len(held) < 20 {
		t.Fatalf("%d families held, %v", len(held), err)
	}
	all = append(all, held...)
	given := map[string]int{}
	for _, own := range []string{"off", "on"} {
		if _, err := conn.Exec(ctx, `select set_config('viafrei_api.own_key', $1, false)`, own); err != nil {
			t.Fatal(err)
		}
		var each, once []string
		if err := conn.QueryRow(ctx, store.RuledFamilies("$1::text[]"), all).Scan(&each); err != nil {
			t.Fatal(err)
		}
		if err := conn.QueryRow(ctx, store.RuledFamiliesOnce("$1::text[]"), all).Scan(&once); err != nil {
			t.Fatal(err)
		}
		slices.Sort(each)
		slices.Sort(once)
		if !slices.Equal(each, once) || len(each) == 0 || len(each) == len(all) {
			only := func(a, b []string) []string {
				return slices.DeleteFunc(slices.Clone(a), func(f string) bool { return slices.Contains(b, f) })
			}
			t.Errorf("own key %s: %d and %d of %d families, only each %q, only once %q", own, len(each), len(once), len(all), only(each, once), only(once, each))
		}
		for _, f := range []string{"zz_a", "zz_c", "yy_own", "yy_b", "xx-a", "ww_b", "vv_ab", "unruled"} {
			if slices.Contains(once, f) {
				given[own+" "+f]++
			}
		}
	}
	for f, want := range map[string]int{"off zz_a": 1, "off zz_c": 0, "off yy_own": 0, "on yy_own": 1, "on yy_b": 0, "on xx-a": 0, "on ww_b": 0, "on vv_ab": 0, "on unruled": 1} {
		if given[f] != want {
			t.Errorf("%s: given %d times, want %d", f, given[f], want)
		}
	}
	var empty []string
	if err := conn.QueryRow(ctx, store.RuledFamiliesOnce("$1::text[]"), []string{}).Scan(&empty); err != nil || empty == nil || len(empty) != 0 {
		t.Errorf("no family: %v, %v", empty, err)
	}
}
