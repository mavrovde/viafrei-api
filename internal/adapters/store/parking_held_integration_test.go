//go:build integration

package store_test

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/testkit/pgtest"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// plantHeldRule puts a source rule of priority prio before the platform's,
// with its audience, display class and hold.
func plantHeldRule(t *testing.T, cp *pgtest.DB, prio int, pattern, audience, display, hold string) {
	t.Helper()
	ctx := bounded(t)
	conn, err := cp.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	var def string
	if err := conn.QueryRow(ctx, `select pg_get_viewdef('public.contract_source_rules'::regclass)`).Scan(&def); err != nil {
		t.Fatal(err)
	}
	def = strings.TrimSuffix(strings.TrimSpace(def), ";")
	held := "null::text"
	if hold != "" {
		held = "'" + hold + "'::text"
	}
	if _, err := conn.Exec(ctx, `create or replace view public.contract_source_rules as
select * from (values (`+strconv.Itoa(prio)+`, '`+pattern+`', false, '`+audience+`', '`+display+`', null::text, `+held+`, null::text))
  t(priority, pattern, excluded, audience, display_class, terms_gate, hold_reason, origin_restriction)
union all `+def); err != nil {
		t.Fatal(err)
	}
}

// A parking read lists a family's sites when the first source rule its
// family matches, by priority, gives them to the key and holds nothing
// back, and that rule alone: a held family is not listed, a family the
// first of two rules withholds is not, one no rule matches is, and one
// given to ViaFrei's own keys is listed to them alone.
func TestAParkingFamilyIsListedByItsFirstRuleAndItsHold(t *testing.T) {
	req.Covers(t, "FR-PARK-002", "LIC-010")
	st, cp := private(t,
		exitPark("990001", "heldchk_a", "Gehalten", "8.000"),
		exitPark("990002", "heldchk_b", "Zurueck", "8.001"),
		exitPark("990003", "heldfrei_c", "Frei", "8.002"),
		exitPark("990004", "heldchk_d", "Eigen", "8.003"))
	plantHeldRule(t, cp, -10, "^heldchk_d$", "own", "open", "")
	plantHeldRule(t, cp, -9, "^heldchk_a$", "public", "open", "pending review")
	plantHeldRule(t, cp, -8, "^heldchk_", "public", "withhold", "")
	plantHeldRule(t, cp, -7, "^heldchk_b", "public", "open", "")
	fams := []string{"heldchk_a", "heldchk_b", "heldfrei_c", "heldchk_d"}
	read := func(ctx context.Context) []string {
		t.Helper()
		sites, _, _, err := st.ParkingNear(ctx, parking.Query{At: geo.Point{Lat: 47.501, Lon: 8.0015}, RadiusM: 2000, Limit: 50}, fams, fams, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range sites {
			got = append(got, s.Family)
		}
		return slices.Sorted(slices.Values(got))
	}
	if got := read(bounded(t)); !slices.Equal(got, []string{"heldfrei_c"}) {
		t.Errorf("a public key reads the families %v, want [heldfrei_c]", got)
	}
	if got := read(access.WithAudience(bounded(t), access.AudienceOwn)); !slices.Equal(got, []string{"heldchk_d", "heldfrei_c"}) {
		t.Errorf("an own key reads the families %v, want [heldchk_d heldfrei_c]", got)
	}
}
