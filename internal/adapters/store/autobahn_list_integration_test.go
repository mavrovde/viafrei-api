//go:build integration

package store_test

import (
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// autobahnListSeed: the road operator's newest sweep of A991 lists six
// closures of the carriageway, a ramp closure, two warnings and a
// roadworks it marks blocked, and a warning it does not.
var autobahnListSeed = []string{
	`select vf_test.ensure_day('public.autobahn_events', now())`,
	`insert into public.autobahn_roads (road) values ('A991') on conflict do nothing`,
	`insert into public.autobahn_events (observed_at, road, kind, ext_id, title, subtitle, abnormal_traffic_type, delay_s, geom, extent, raw, raw_hash, source)
	 select now() - interval '1 minute', 'A991', k, x, 'A991 | ' || x, 'Nord -> Süd', null, null,
	        st_setsrid(st_makepoint(7.7, 47.6 + n * 0.01), 4326)::geography, null,
	        jsonb_build_object('description', jsonb_build_array('A991: Nord -> Süd, Stelle ' || x), 'isBlocked', b, 'future', 'false'),
	        decode(md5(x), 'hex'), 'autobahn'
	   from (values
	     ('closure', 'c1', 'true', 1), ('closure', 'c2', 'true', 2), ('closure', 'c3', 'true', 3),
	     ('closure', 'c4', 'true', 4), ('closure', 'c5', 'true', 5), ('closure', 'c6', 'true', 6),
	     ('closure_entry_exit', 'r1', 'false', 7),
	     ('warning', 'b1', 'true', 8), ('warning', 'b2', 'true', 9), ('roadworks', 'b3', 'true', 10),
	     ('warning', 'w1', 'false', 11)
	   ) v(k, x, b, n)`,
}

// TestEveryMotorwaySituationNamesItsAutobahnList: each of the road
// operator's situations names the list the operator published it in, so a
// card of the closures counts as roadWide.closures does: the six items of
// the closure list, not the warnings and roadworks the publisher marks
// blocked, which are shown closed all the same.
func TestEveryMotorwaySituationNamesItsAutobahnList(t *testing.T) {
	st, _ := private(t, autobahnListSeed...)
	now := time.Now()
	m, err := st.Motorway(bounded(t), roads.MotorwayQuery{Road: "A991", Now: now, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	wide := roads.CountsOf(m.Counts).Closures
	p, err := st.SituationsOnRoad(bounded(t), roads.CorridorQuery{Road: "A991", Direction: roads.DirectionBoth,
		Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 50}, onRoads([]string{"autobahn"}), now)
	if err != nil {
		t.Fatal(err)
	}
	lists := map[string]int{}
	closedElsewhere := 0
	for _, s := range p.Items {
		if s.AutobahnList == nil {
			t.Fatalf("%s names no list", s.ID)
		}
		lists[*s.AutobahnList]++
		if *s.AutobahnList != "closure" && s.Severity == roads.SeverityRoadClosed {
			closedElsewhere++
		}
	}
	if wide != 6 || lists["closure"] != wide || lists["closure_entry_exit"] != 1 || lists["warning"] != 3 || lists["roadworks"] != 1 || closedElsewhere != 3 {
		t.Errorf("roadWide.closures %d, the lists %v, closed outside the closure list %d", wide, lists, closedElsewhere)
	}
	// Another publisher's situation names none.
	all, err := st.SituationsNear(bounded(t), roads.AreaQuery{State: "de", Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 10000},
		roads.Families{Roads: families(t, st, "roads")}, now)
	if err != nil {
		t.Fatal(err)
	}
	others := 0
	for _, s := range all.Items {
		if (s.Family == roads.MotorwayFamily) != (s.AutobahnList != nil) {
			t.Errorf("%s of %s: list %v", s.ID, s.Family, s.AutobahnList)
		}
		if s.Family != roads.MotorwayFamily {
			others++
		}
	}
	if others == 0 {
		t.Error("the fixture holds no other publisher's situation")
	}
}
