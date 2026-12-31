//go:build integration

package store_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/fixtures"
	"github.com/mavrovde/viafrei-api/internal/runtime/wire"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestAWindowHoldsWhatIsInForceNow: over the whole test world, a question over
// the next day or week, and one over the days from today on, answers every
// situation the same question answers now, on a motorway and a federal road,
// around a position, in a Land and in the country, for every kind and for one
// kind alone; the wider window answers what the narrower does.
//
// Among them lie a closed ramp, in force, of a source that plans nothing; a
// works whose validity windows open next in years, which is of no such window
// though its span holds them all; one whose next window opens in two days; and
// a lane management of the planning family, which roadworks over a window keep
// as a works and which stays a restriction where that is what is asked.
func TestAWindowHoldsWhatIsInForceNow(t *testing.T) {
	req.Covers(t, "FR-ROAD-003", "FR-ROAD-006")
	st, _ := private(t, `insert into vf_seed.traffic_event (event_id, event_kind, road_ref, road_class, location, valid_from, valid_to, source_ref,
    origin_key, published_at, recorded_at, changed_at)
  select v.id, v.kind, 'A101', 'motorway', e.location, now() - interval '1 day', now() + interval '9 years',
    v.src, substr(v.id, 11), now(), now(), now()
  from vf_seed.traffic_event e,
       (values ('`+fixtures.PlantedEvent("win-ramp")+`', 'closure', 'bemas_bw'),
               ('`+fixtures.PlantedEvent("win-years")+`', 'roadworks', '`+fixtures.PlannedWorksFamily+`'),
               ('`+fixtures.PlantedEvent("win-soon")+`', 'roadworks', '`+fixtures.PlannedWorksFamily+`'),
               ('`+fixtures.PlantedEvent("win-lanes")+`', 'restriction', '`+fixtures.PlannedWorksFamily+`')) v(id, kind, src)
  where e.event_id = '`+fixtures.PlantedEvent("ev-u-kind")+`'`,
		`update public.road_events set event_type = 'roadOrCarriagewayOrLaneManagement' where publication_id = 'win-lanes'`,
		`update public.road_events set valid_windows = tstzmultirange(tstzrange(now() - interval '1 day', now() - interval '18 hours'),
    tstzrange(now() + case publication_id when 'win-soon' then interval '2 days' else interval '5 years' end,
              now() + case publication_id when 'win-soon' then interval '2 days' else interval '5 years' end + interval '6 hours'))
  where publication_id in ('win-years', 'win-soon')`)
	reg, err := st.Register(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	var fams []string
	for _, r := range reg {
		fams = append(fams, r.Family)
	}
	k := access.Record{Plan: access.Plan{Name: "t", UseClass: "consumer", Tier: "standard", Sources: fams, Scopes: []access.Scope{"roads", "weather"}}}
	now := time.Now()
	svc := features.New(features.Repositories{Register: st, Roads: st}, wire.FeatureSettings(readerConfig(t)), func() time.Time { return now })
	days := func(n int) roads.Filter {
		f := roads.Filter{}
		if n > 0 {
			f.Horizon = time.Duration(n) * 24 * time.Hour
			f.From, f.Until, f.Ahead = now, now.Add(f.Horizon), true
		}
		return f
	}
	from, until, err := roads.DayWindow(now, 0, now.Format(time.DateOnly), "")
	if err != nil {
		t.Fatal(err)
	}
	windows := []struct {
		name string
		f    roads.Filter
	}{{"now", days(0)}, {"a day", days(1)}, {"a week", days(7)}, {"the days from today", roads.Filter{From: from, Until: until, Ahead: true}}}

	road := func(ref string) func(roads.Filter) (features.Conditions, error) {
		return func(f roads.Filter) (features.Conditions, error) {
			return svc.MotorwayConditions(bounded(t), k, roads.CorridorQuery{Road: ref, Direction: roads.DirectionBoth, Filter: f, Limit: 10000, SituationsOnly: true})
		}
	}
	area := func(q roads.AreaQuery) func(roads.Filter) (features.Conditions, error) {
		return func(f roads.Filter) (features.Conditions, error) {
			q.Filter, q.Limit = f, 10000
			return svc.RoadConditions(bounded(t), k, q)
		}
	}
	country, err := area(roads.AreaQuery{State: "de"})(roads.Filter{MinSeverity: roads.SeverityInfo})
	if err != nil {
		t.Fatal(err)
	}
	ramp, ok := planted(country.Items, "win-ramp")
	if !ok || ramp.State == nil || ramp.Location == nil {
		t.Fatalf("the ramp closed now is listed %t, in the Land %v at %v", ok, ramp.State, ramp.Location)
	}
	readers := []struct {
		name string
		ask  func(roads.Filter) (features.Conditions, error)
	}{
		{"A101", road("A101")}, {"B27", road("B27")},
		{"a place", area(roads.AreaQuery{At: *ramp.Location, RadiusM: 20000})},
		{"a Land", area(roads.AreaQuery{State: *ramp.State})}, {"Germany", area(roads.AreaQuery{State: "de"})},
	}
	for _, r := range readers {
		for _, kinds := range [][]roads.Kind{nil, {roads.KindClosure}, {roads.KindRoadworks}, {roads.KindRestriction}, {roads.KindClosure, roads.KindRoadworks}} {
			got := map[string][]string{}
			for _, w := range windows {
				f := w.f
				f.Kinds, f.MinSeverity = kinds, roads.SeverityInfo
				c, err := r.ask(f)
				if err != nil {
					t.Fatalf("%s over %s: %v", r.name, w.name, err)
				}
				got[w.name] = ids(c.Items)
			}
			for _, p := range [][2]string{{"now", "a day"}, {"a day", "a week"}, {"now", "the days from today"}} {
				for _, id := range got[p[0]] {
					if !slices.Contains(got[p[1]], id) {
						t.Errorf("%s, kinds %v: %s is listed over %s and not over %s", r.name, kinds, id, p[0], p[1])
					}
				}
			}
			if r.name == "B27" {
				continue
			}
			for _, w := range []struct {
				window, id string
				want       bool
			}{
				{"now", "win-ramp", kinds == nil || slices.Contains(kinds, roads.KindClosure)},
				{"a week", "win-ramp", kinds == nil || slices.Contains(kinds, roads.KindClosure)},
				{"now", "win-years", false}, {"a day", "win-years", false}, {"a week", "win-years", false},
				{"now", "win-soon", false}, {"a day", "win-soon", false},
				{"a week", "win-soon", kinds == nil || slices.Contains(kinds, roads.KindRoadworks)},
				{"a week", "win-lanes", kinds == nil || slices.Contains(kinds, roads.KindRestriction) || (r.name == "a place" && slices.Contains(kinds, roads.KindRoadworks))},
			} {
				if in := slices.Contains(got[w.window], fixtures.PlantedEvent(w.id)); in != w.want {
					t.Errorf("%s, kinds %v, over %s: %s listed %t, want %t", r.name, kinds, w.window, w.id, in, w.want)
				}
			}
		}
	}
}
