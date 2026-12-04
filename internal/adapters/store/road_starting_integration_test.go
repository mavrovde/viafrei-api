//go:build integration

package store_test

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/fixtures"
)

// TestALandKeepsTheWorksStartingInTheWindowAsked (viafrei-web#100): with
// starting, the Land list over a week keeps a works whose start is ahead
// and inside the week, and a night works between its windows, shown from
// its next window; it leaves out one already begun and one whose next
// window opens past the week. Without starting it keeps every works the
// week holds.
func TestALandKeepsTheWorksStartingInTheWindowAsked(t *testing.T) {
	st, _ := private(t, `insert into vf_seed.traffic_event (event_id, event_kind, road_ref, road_class, location, valid_from, valid_to, source_ref,
    origin_key, published_at, recorded_at, changed_at)
  select v.id, 'roadworks', 'L 1027', 'state', e.location, now() + v.f::interval, now() + interval '20 days',
    e.source_ref, substr(v.id, 11), now() - interval '1 minute', now() - interval '1 minute', now() - interval '1 minute'
  from vf_seed.traffic_event e,
    (values ('`+fixtures.PlantedEvent("ev-sw-soon")+`', '2 hours'),
            ('`+fixtures.PlantedEvent("ev-sw-begun")+`', '-2 hours'),
            ('`+fixtures.PlantedEvent("ev-sw-night")+`', '-1 day'),
            ('`+fixtures.PlantedEvent("ev-sw-later")+`', '-1 day')) v(id, f)
  where e.event_id = '`+fixtures.PlantedEvent("ev-u-kind")+`'`,
		`update public.road_events set valid_windows = tstzmultirange(tstzrange(now() - interval '1 day', now() - interval '20 hours'),
    tstzrange(now() + interval '5 hours', now() + interval '6 hours'))
  where publication_id = 'ev-sw-night'`,
		`update public.road_events set valid_windows = tstzmultirange(tstzrange(now() - interval '1 day', now() - interval '20 hours'),
    tstzrange(now() + interval '9 days', now() + interval '10 days'))
  where publication_id = 'ev-sw-later'`)
	fams := roads.Families{Roads: families(t, st, "roads")}
	read := func(starting bool) []string {
		now := time.Now()
		p, err := st.SituationsNear(bounded(t), roads.AreaQuery{State: "de",
			Filter: roads.Filter{Kinds: []roads.Kind{roads.KindRoadworks}, MinSeverity: roads.SeverityInfo, From: now, Until: now.Add(7 * 24 * time.Hour), Ahead: true},
			Limit:  10000, Starting: starting}, fams, now)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, id := range ids(p.Items) {
			if strings.Contains(id, "ev-sw-") {
				out = append(out, id[strings.Index(id, "ev-sw-"):])
			}
		}
		slices.Sort(out)
		return out
	}
	if got := read(true); !slices.Equal(got, []string{"ev-sw-night", "ev-sw-soon"}) {
		t.Errorf("starting keeps %v, want the night works and the soon one", got)
	}
	if got := read(false); !slices.Equal(got, []string{"ev-sw-begun", "ev-sw-later", "ev-sw-night", "ev-sw-soon"}) {
		t.Errorf("without starting keeps %v, want all four", got)
	}
	// A window that opens later (from a day ahead): the soon works starts
	// before it and runs into it, and is not kept; the night works' next
	// window opens before it too.
	now := time.Now()
	p, err := st.SituationsNear(bounded(t), roads.AreaQuery{State: "de",
		Filter: roads.Filter{Kinds: []roads.Kind{roads.KindRoadworks}, MinSeverity: roads.SeverityInfo, From: now.Add(2 * 24 * time.Hour), Until: now.Add(7 * 24 * time.Hour), Ahead: true},
		Limit:  10000, Starting: true}, fams, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids(p.Items) {
		if strings.Contains(id, "ev-sw-") {
			t.Errorf("a later window keeps %s, which starts before it", id)
		}
	}
}

// TestALandsElsewhereCountsKeepOnlyTheWorksStarting: a Land's per-road
// counts outside it follow the starting filter as its list does: the whole
// country's starting works on the road less the Land's own.
func TestALandsElsewhereCountsKeepOnlyTheWorksStarting(t *testing.T) {
	st := seeded(t)
	now, _ := busiest(t)
	fams := roads.Families{Roads: families(t, st, "roads")}
	byRoad := func(state string, starting bool) (map[string]int, roads.Page) {
		p, err := st.SituationsNear(bounded(t), roads.AreaQuery{State: state,
			Filter: roads.Filter{Kinds: []roads.Kind{roads.KindRoadworks}, MinSeverity: roads.SeverityInfo, From: now, Until: now.Add(7 * 24 * time.Hour), Ahead: true},
			Limit:  10000, Starting: starting}, fams, now)
		if err != nil {
			t.Fatal(err)
		}
		n := map[string]int{}
		for _, s := range p.Items {
			if s.Road != nil {
				n[strings.ToUpper(strings.ReplaceAll(*s.Road, " ", ""))]++
			}
		}
		return n, p
	}
	all, _ := byRoad("de", true)
	allAhead, _ := byRoad("de", false)
	// starting must change some Land's counts outside it: a subquery that
	// ignored the filter would count the works already begun there.
	differs := false
	for l := 1; l <= 16; l++ {
		state := fmt.Sprintf("%02d", l)
		in, p := byRoad(state, true)
		want := map[string]int{}
		for r, n := range in {
			if all[r] > n {
				want[r] = all[r] - n
			}
		}
		if p.Elsewhere == nil || !maps.Equal(p.Elsewhere, want) {
			t.Errorf("%s: starting elsewhere %v, want %v", state, p.Elsewhere, want)
		}
		_, q := byRoad(state, false)
		differs = differs || !maps.Equal(p.Elsewhere, q.Elsewhere)
	}
	if !differs || maps.Equal(all, allAhead) {
		t.Errorf("the seed proves nothing: starting changed the elsewhere counts %t, the list %t", differs, !maps.Equal(all, allAhead))
	}
}

// TestALandListsAPlanningFamilysRowsStartingAsWorks (viafrei-api#382): with
// starting, a Land's list of works keeps a row of a planning family whose
// next window opens in 3 days, shown from that window's start, whatever its
// record type (a plan typed as lane management is listed as a works); a
// works in force now is not kept. Not told the planning families, the lane
// management row is no works.
func TestALandListsAPlanningFamilysRowsStartingAsWorks(t *testing.T) {
	st, _ := private(t, `insert into vf_seed.traffic_event (event_id, event_kind, road_ref, road_class, location, valid_from, valid_to, source_ref,
    origin_key, published_at, recorded_at, changed_at)
  select v.id, v.k, 'A 1', 'motorway', e.location, now() + v.f::interval, now() + interval '20 days',
    e.source_ref, substr(v.id, 11), now() - interval '1 minute', now() - interval '1 minute', now() - interval '1 minute'
  from vf_seed.traffic_event e,
    (values ('`+fixtures.PlantedEvent("ev-pl-lane")+`', 'restriction', '-1 day'),
            ('`+fixtures.PlantedEvent("ev-pl-works")+`', 'roadworks', '-1 day'),
            ('`+fixtures.PlantedEvent("ev-pl-now")+`', 'roadworks', '-2 hours')) v(id, k, f)
  where e.event_id = '`+fixtures.PlantedEvent("ev-u-kind")+`'`,
		`update public.road_events set event_type = 'roadOrCarriagewayOrLaneManagement' where publication_id = 'ev-pl-lane'`,
		`update public.road_events set valid_windows = tstzmultirange(tstzrange(now() - interval '1 day', now() - interval '20 hours'),
    tstzrange(date_trunc('minute', now()) + interval '3 days', date_trunc('minute', now()) + interval '3 days 6 hours'))
  where publication_id in ('ev-pl-lane', 'ev-pl-works')`)
	roadsFams := families(t, st, "roads")
	read := func(planned []string) map[string]roads.Situation {
		now := time.Now()
		p, err := st.SituationsNear(bounded(t), roads.AreaQuery{State: "de", Classes: []roads.Class{roads.ClassMotorway},
			Filter: roads.Filter{Kinds: []roads.Kind{roads.KindRoadworks}, MinSeverity: roads.SeverityInfo, From: now, Until: now.Add(7 * 24 * time.Hour), Ahead: true},
			Limit:  10000, Starting: true}, roads.Families{Roads: roadsFams, Planned: planned}, now)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]roads.Situation{}
		for _, s := range p.Items {
			if i := strings.Index(s.ID, "ev-pl-"); i >= 0 {
				out[s.ID[i:]] = s
			}
		}
		return out
	}
	got := read(roadsFams)
	if len(got) != 2 {
		t.Fatalf("with the planning families starting keeps %v, want the lane management plan and the works", slices.Sorted(maps.Keys(got)))
	}
	opens := time.Now().Truncate(time.Minute).Add(3 * 24 * time.Hour)
	for id, s := range got {
		if s.Kind != roads.KindRoadworks {
			t.Errorf("%s is listed as %s, want a works", id, s.Kind)
		}
		if d := s.From.Sub(opens); d < -time.Minute || d > time.Minute {
			t.Errorf("%s is shown from %v, want its next window's start %v", id, s.From, opens)
		}
	}
	if got := read(nil); len(got) != 1 || got["ev-pl-works"].ID == "" {
		t.Errorf("without the planning families starting keeps %v, want the works alone", slices.Sorted(maps.Keys(got)))
	}
}
