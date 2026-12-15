//go:build integration

package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// ruleTown is the Gemeinde of the Land 16 the rule situations lie in.
const ruleTown = `insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, population, geom)
  values ('city', 'Regelort', 'regelort', 'bkg_gvisys', 'vfr-16999099', '16999099', 100, st_setsrid(st_makepoint(10.0, 50.0), 4326)::geography)`

// ruleEvent is a situation of the family fam at the point (10.0, 50.0) in
// the Land 16, a Gemeinde of which (ruleTown) lies there.
func ruleEvent(id, fam string) string {
	return `insert into vf_seed.traffic_event (event_id, event_kind, road_ref, road_class, location, valid_from,
    headline, source_ref, origin_key, recorded_at, changed_at, subtitle, delay_s, state_code)
  values ('autobahn:` + id + `', 'hazard', 'A9', 'motorway', st_setsrid(st_makepoint(10.0, 50.0), 4326), '2000-01-01T00:00:00Z',
          'Meldung', '` + fam + `', '` + id + `', '2102-01-01T00:00:00Z', '2102-01-01T00:00:00Z', 'Nord -> Süd', 0, '16')`
}

// Each situation takes the first source rule its family matches, by
// priority, and that rule alone, in the list near a point and in a Land's
// list: a family three rules match is given to ViaFrei's own keys by the
// first, withheld by the second and opened to the public by the third, so
// the own keys read it once and the public does not; a family only the
// second matches is withheld from both; a family no rule matches is open to
// both.
func TestEachSituationTakesTheFirstRuleItsFamilyMatches(t *testing.T) {
	_, cp := private(t, ruleTown, ruleEvent("rc-a", "rulecheck_a"), ruleEvent("rc-b", "rulecheck_b"), ruleEvent("rc-c", "regelfrei_c"))
	plantRule(t, cp, 1, "^rulecheck_a$", "own", "open")
	plantRule(t, cp, 2, "^rulecheck_", "public", "withhold")
	plantRule(t, cp, 3, "^rulecheck_a", "public", "open")
	st := storeWith(t, cp.ReaderURL)
	fams := roads.Families{Roads: []string{"rulecheck_a", "rulecheck_b", "regelfrei_c"}}
	every := roads.Filter{MinSeverity: roads.SeverityInfo}
	read := func(ctx context.Context, q roads.AreaQuery) []string {
		t.Helper()
		p, err := st.SituationsNear(ctx, q, fams, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range p.Items {
			got = append(got, s.Family)
		}
		slices.Sort(got)
		return got
	}
	for _, q := range []roads.AreaQuery{
		{At: geo.Point{Lat: 50.0, Lon: 10.0}, RadiusM: 2000, Filter: every, Limit: 20},
		{State: "16", Filter: every, Limit: 20},
	} {
		if got := read(bounded(t), q); !slices.Equal(got, []string{"regelfrei_c"}) {
			t.Errorf("%+v, the public: %v, want regelfrei_c", q, got)
		}
		if got := read(access.WithAudience(bounded(t), access.AudienceOwn), q); !slices.Equal(got, []string{"regelfrei_c", "rulecheck_a"}) {
			t.Errorf("%+v, an own key: %v, want rulecheck_a and regelfrei_c", q, got)
		}
	}
}
