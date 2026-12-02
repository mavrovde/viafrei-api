//go:build integration

package store_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/fixtures"
)

// TestALandKeepsTheLongSituationsAsked: with a least duration of 24 hours
// the Land list keeps a closure whose stated end lies 24 hours or more
// after the earlier of its start and now, and leaves out a shorter one, an
// open end and the publishers' 2099 sentinel; without one it keeps all.
func TestALandKeepsTheLongSituationsAsked(t *testing.T) {
	st, _ := private(t, `insert into vf_seed.traffic_event (event_id, event_kind, road_ref, road_class, location, valid_from, valid_to, source_ref,
    origin_key, published_at, recorded_at, changed_at)
  select v.id, 'closure', 'L 1027', 'state', e.location, now() + v.f::interval, case when v.u = 'sentinel' then '2099-06-01T00:00:00Z'::timestamptz else now() + v.u::interval end,
    e.source_ref, substr(v.id, 11), now() - interval '1 minute', now() - interval '1 minute', now() - interval '1 minute'
  from vf_seed.traffic_event e,
    (values ('`+fixtures.PlantedEvent("ev-md-long")+`', '-2 hours', '30 hours'),
            ('`+fixtures.PlantedEvent("ev-md-exact")+`', '-2 hours', '22 hours'),
            ('`+fixtures.PlantedEvent("ev-md-begun")+`', '-30 hours', '1 hour'),
            ('`+fixtures.PlantedEvent("ev-md-short")+`', '-2 hours', '10 hours'),
            ('`+fixtures.PlantedEvent("ev-md-open")+`', '-2 hours', null),
            ('`+fixtures.PlantedEvent("ev-md-sentinel")+`', '-2 hours', 'sentinel')) v(id, f, u)
  where e.event_id = '`+fixtures.PlantedEvent("ev-u-kind")+`'`)
	fams := roads.Families{Roads: families(t, st, "roads")}
	read := func(least time.Duration) []string {
		p, err := st.SituationsNear(bounded(t), roads.AreaQuery{State: "de", Filter: roads.Filter{Kinds: []roads.Kind{roads.KindClosure}, MinSeverity: roads.SeverityInfo},
			Limit: 10000, MinDuration: least}, fams, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, id := range ids(p.Items) {
			if strings.Contains(id, "ev-md-") {
				out = append(out, id[strings.Index(id, "ev-md-"):])
			}
		}
		slices.Sort(out)
		return out
	}
	if got := read(24 * time.Hour); !slices.Equal(got, []string{"ev-md-begun", "ev-md-exact", "ev-md-long"}) {
		t.Errorf("24 hours keeps %v", got)
	}
	if got := read(0); len(got) != 6 {
		t.Errorf("no least duration keeps %v, want all six", got)
	}
}

// TestALandKeepsTheOldSituationsAsked: with a least age of 24 hours the
// Land list keeps a closure whose stated start lies 24 hours or more before
// now and leaves out a younger one; without one it keeps both.
func TestALandKeepsTheOldSituationsAsked(t *testing.T) {
	st, _ := private(t, `insert into vf_seed.traffic_event (event_id, event_kind, road_ref, road_class, location, valid_from, valid_to, source_ref,
    origin_key, published_at, recorded_at, changed_at)
  select v.id, 'closure', 'L 1027', 'state', e.location, now() + v.f::interval, now() + interval '2 days',
    e.source_ref, substr(v.id, 11), now() - interval '1 minute', now() - interval '1 minute', now() - interval '1 minute'
  from vf_seed.traffic_event e,
    (values ('`+fixtures.PlantedEvent("ev-ma-old")+`', '-30 hours'),
            ('`+fixtures.PlantedEvent("ev-ma-day")+`', '-24 hours -1 minute'),
            ('`+fixtures.PlantedEvent("ev-ma-young")+`', '-2 hours')) v(id, f)
  where e.event_id = '`+fixtures.PlantedEvent("ev-u-kind")+`'`)
	fams := roads.Families{Roads: families(t, st, "roads")}
	read := func(least time.Duration) []string {
		p, err := st.SituationsNear(bounded(t), roads.AreaQuery{State: "de", Filter: roads.Filter{Kinds: []roads.Kind{roads.KindClosure}, MinSeverity: roads.SeverityInfo},
			Limit: 10000, MinAge: least}, fams, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, id := range ids(p.Items) {
			if strings.Contains(id, "ev-ma-") {
				out = append(out, id[strings.Index(id, "ev-ma-"):])
			}
		}
		slices.Sort(out)
		return out
	}
	if got := read(24 * time.Hour); !slices.Equal(got, []string{"ev-ma-day", "ev-ma-old"}) {
		t.Errorf("24 hours keeps %v", got)
	}
	if got := read(0); len(got) != 3 {
		t.Errorf("no least age keeps %v, want all three", got)
	}
}
