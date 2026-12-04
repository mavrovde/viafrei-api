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
}
