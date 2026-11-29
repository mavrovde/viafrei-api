//go:build integration

package store_test

import (
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestAClosureSaysWhatItCloses (mcp #289): an Autobahn GmbH closure of a
// junction's entry or exit is a ramp closure, its closure of the road a
// carriageway one; a traffic message's closure and every other kind say
// none.
func TestAClosureSaysWhatItCloses(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	st, _ := private(t, `insert into vf_seed.traffic_event (event_id, event_kind, road_ref, road_class, location, valid_from, headline, source_ref, origin_key, recorded_at, changed_at)
  select v.id, 'closure', 'A975', 'motorway', e.location, date_trunc('milliseconds', now()) - interval '2 hours', v.headline, 'autobahn', substr(v.id, 10),
         date_trunc('milliseconds', now()) - interval '1 minute', date_trunc('milliseconds', now()) - interval '1 minute'
  from vf_seed.traffic_event e,
    (values ('autobahn:ev-cs-road', 'Vollsperrung'), ('autobahn:ev-cs-ramp', 'AS Mitte')) v(id, headline)
  where e.event_id = (select min(event_id) from vf_seed.traffic_event where location is not null)`,
		`update public.autobahn_events set kind = 'closure_entry_exit' where ext_id = 'ev-cs-ramp'`,
		// The ramp closure's sweep: the Autobahn GmbH lists each kind apart.
		`insert into public.autobahn_sweeps (road, kind, observed_at) select road, 'closure_entry_exit', observed_at
   from public.autobahn_sweeps where road = 'A975' and kind = 'closure'`)
	p, err := st.SituationsOnRoad(bounded(t), roads.CorridorQuery{Road: "A975", Unregistered: true, AnyMotorway: true, Class: roads.ClassMotorway,
		Direction: roads.DirectionBoth, Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 100}, roads.Families{Roads: []string{"autobahn"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]roads.ClosureScope{}
	for _, s := range p.Items {
		got[strings.TrimPrefix(s.ID, "autobahn:")] = s.ClosureScope
	}
	if got["ev-cs-road"] != roads.ClosureCarriageway || got["ev-cs-ramp"] != roads.ClosureRamp {
		t.Errorf("scopes %v", got)
	}
	all, err := st.SituationsNear(bounded(t), roads.AreaQuery{State: "de", Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 10000},
		roads.Families{Roads: families(t, st, "roads")}, time.Now())
	if err != nil || len(all.Items) == 0 {
		t.Fatalf("%d, %v", len(all.Items), err)
	}
	for _, s := range all.Items {
		if s.ClosureScope != "" && (s.Kind != roads.KindClosure || !strings.HasPrefix(s.ID, "autobahn:")) {
			t.Errorf("%s (%s) says %s", s.ID, s.Kind, s.ClosureScope)
		}
	}
}
