//go:build integration

package store_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/fixtures"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestWhatIsInForceStandsBeforeWhatIsToCome: over the coming days a list of
// more rows than its limit leaves out what begins tomorrow, however grave, and
// nothing in force now: on a road, in a Land, in the country and around a
// place, as a town's card asks it.
func TestWhatIsInForceStandsBeforeWhatIsToCome(t *testing.T) {
	req.Covers(t, "FR-ROAD-001", "FR-ROAD-003", "FR-ROAD-006")
	st, _ := private(t,
		`insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, geom, overall_start, overall_end, source_feed, first_seen_at, updated_at, last_seen_at, land_code)
		 select '`+fixtures.PlannedWorksFamily+`', 's', v.id, 1, '{"situationRecord": [{}]}', v.kind, 'A991', e.location, now() + v.f, now() + interval '10 days',
		        '`+fixtures.PlannedWorksFamily+`', now(), now(), now(), contract_junction_land(e.location::geography)
		   from vf_seed.traffic_event e, (select 'first-now-' || lpad(n::text, 2, '0') id, 'MaintenanceWorks' kind, interval '-1 day' f from generate_series(1, 20) n
		         union all select 'first-tomorrow', 'roadClosure', interval '20 hours') v
		  where e.event_id = '`+fixtures.PlantedEvent("ev-u-kind")+`'`)
	now := time.Now()
	fams := roads.Families{Roads: []string{fixtures.PlannedWorksFamily}}
	f := roads.Filter{MinSeverity: roads.SeverityInfo, Horizon: 24 * time.Hour, From: now, Until: now.Add(24 * time.Hour), Ahead: true}
	area := func(q roads.AreaQuery) func(int) (roads.Page, error) {
		return func(n int) (roads.Page, error) {
			q.Filter, q.Limit = f, n
			return st.SituationsNear(bounded(t), q, fams, now)
		}
	}
	country, err := area(roads.AreaQuery{State: "de"})(10000)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(country.Items, func(v roads.Situation) bool { return v.OriginKey == "first-tomorrow" })
	if i < 0 || country.Items[i].State == nil {
		t.Fatalf("tomorrow's closure is in no Land: %d of %d", i, len(country.Items))
	}
	here := country.Items[i]
	for name, ask := range map[string]func(limit int) (roads.Page, error){
		"the road": func(n int) (roads.Page, error) {
			return st.SituationsOnRoad(bounded(t), roads.CorridorQuery{Road: "A991", Direction: roads.DirectionBoth, Unregistered: true, Class: roads.ClassMotorway, Filter: f, Limit: n}, fams, now)
		},
		"the Land": area(roads.AreaQuery{State: *here.State}),
		"Germany":  area(roads.AreaQuery{State: "de"}),
		"a place":  area(roads.AreaQuery{At: *here.Location, RadiusM: 5000}),
	} {
		whole, err := ask(10000)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		inForce, tomorrow := 0, false
		for i, v := range whole.Items {
			if !v.From.After(now) {
				if inForce++; inForce != i+1 {
					t.Errorf("%s: %s is in force and stands behind one to come", name, v.OriginKey)
				}
			}
			tomorrow = tomorrow || (v.OriginKey == "first-tomorrow" && v.Severity == roads.SeverityRoadClosed && v.From.After(now))
		}
		if inForce < 20 || !tomorrow {
			t.Fatalf("%s: %d in force, tomorrow's closure listed %t", name, inForce, tomorrow)
		}
		cut, err := ask(inForce)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(cut.Items) != inForce || slices.ContainsFunc(cut.Items, func(v roads.Situation) bool { return v.From.After(now) }) {
			t.Errorf("%s cut at %d lists %d, one of them to come", name, inForce, len(cut.Items))
		}
	}
}
