//go:build integration

package store_test

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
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
		// One subtest a question, each a leaf within the 2 s bound (TST-012).
		t.Run(r.name, func(t *testing.T) {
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
		})
	}
}

// partsOfAWorks are the motorway operator's newest sweep of A991, a jam and six
// parts of works, and the access point's messages of the same works: listed
// apart (win-alone, whose number no part has), behind the operator's part
// (win-same), and beside it as they say more: win-graver closes the road by its type
// and number 6 by its words (number 7 a lane alone),
// win-begun is in force before the operator's part begins.
var partsOfAWorks = []string{
	`select vf_test.ensure_day('public.autobahn_events', now())`,
	`insert into public.autobahn_roads (road) values ('A991') on conflict do nothing`,
	`insert into public.autobahn_events (observed_at, road, kind, ext_id, title, abnormal_traffic_type, geom, raw, raw_hash, source, land_code)
	 select now() - interval '1 minute', 'A991', v.k, v.x, 'A991 | ' || v.x, v.t, e.location::geography,
	        jsonb_build_object('isBlocked', 'false', 'future', 'false', 'startTimestamp', to_char((now() + v.f::interval) at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')),
	        decode(md5(v.x), 'hex'), 'autobahn', null
	   from vf_seed.traffic_event e, (values ('warning', 'jam-now', 'STATIONARY_TRAFFIC', '-1 hour'), ('roadworks', '2026-000001--p.1', null, '-1 day'), ('roadworks', '2026-000001--p.2', null, '-1 day'),
	                ('roadworks', '2026-000002--p.1', null, '-1 day'), ('roadworks', '2026-000003--p.1', null, '3 days'),
	                ('roadworks', '2026-000006--p.1', null, '-1 day'), ('roadworks', '2026-000007--p.1', null, '-1 day')) v(k, x, t, f)
	  where e.event_id = '` + fixtures.PlantedEvent("ev-u-kind") + `'`,
	`insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, geom, overall_start, overall_end, source_feed, first_seen_at, updated_at, last_seen_at, land_code)
	 select '` + fixtures.PlannedWorksFamily + `', 's', v.id, 1, ` + saidRecord + `, v.t, 'A991', e.location, now() + v.f::interval, now() + v.u::interval,
	        '` + fixtures.PlannedWorksFamily + `', now(), now(), now(), contract_junction_land(e.location::geography)
	   from vf_seed.traffic_event e, (values ('2026-000001#1', 'MaintenanceWorks', '-2 days', '40 days', null, null), ('2026-000002#1', 'roadClosure', '-2 days', '40 days', null, null),
	                ('2026-000003#1', 'MaintenanceWorks', '-2 days', '40 days', null, null), ('2026-000004#1', 'MaintenanceWorks', '-2 days', '40 days', null, null),
	                ('acc-now', 'Accident', '-1 hour', null, null, null), ('works-open', 'MaintenanceWorks', '-1 day', null, null, null),
	                ('works-ahead', 'MaintenanceWorks', '22 days', null, null, null), ('works-after', 'MaintenanceWorks', '40 days', null, null, null),
	                ('2026-000006#1', 'MaintenanceWorks', '-2 days', '40 days', 'Die Strecke ist gesperrt.', null), ('2026-000007#1', 'MaintenanceWorks', '-2 days', '40 days', 'Der Standstreifen ist gesperrt.', null)) v(id, t, f, u, said, management)
	  where e.event_id = '` + fixtures.PlantedEvent("ev-u-kind") + `'`,
	`update public.road_events set valid_windows = tstzmultirange(tstzrange(now() - interval '1 day', now() - interval '18 hours'), tstzrange(now() + interval '23 days', now() + interval '24 days'))
	  where publication_id = '2026-000004#1'`,
}

// TestALaterWindowHoldsWhatIsStatedToLast: a window of the days 20 to 27 lists
// what states that it lasts until then and what begins before it ends. A jam and
// an accident reported now with no end are not of it, nor is a works that has
// begun and states none, whichever source they are of.
//
// The operator's parts of a works stand for the access point's message of it,
// on the road, in the Land and in the country, and the count of the road's
// situations is the length of its list, windows and copies included.
func TestALaterWindowHoldsWhatIsStatedToLast(t *testing.T) {
	store.UnknownToThePlatform(t)
	req.Covers(t, "FR-ROAD-001", "FR-ROAD-003", "FR-ROAD-006")
	wordsSayClosures(t, fixtures.PlannedWorksFamily, "plan")
	st, _ := private(t, partsOfAWorks...)
	now := time.Now()
	fams := roads.Families{Roads: []string{roads.MotorwayFamily, fixtures.PlannedWorksFamily}}
	short := func(p roads.Page) []string {
		var out []string
		for _, v := range p.Items {
			if v.Road != nil && *v.Road == "A991" {
				out = append(out, v.OriginKey)
			}
		}
		slices.Sort(out)
		return out
	}
	info := roads.Filter{MinSeverity: roads.SeverityInfo}
	later := info
	later.From, later.Until, later.Ahead = now.Add(20*24*time.Hour), now.Add(27*24*time.Hour), true
	road := func(f roads.Filter) (roads.Page, error) {
		return st.SituationsOnRoad(bounded(t), roads.CorridorQuery{Road: "A991", Direction: roads.DirectionBoth, Unregistered: true, Class: roads.ClassMotorway, Filter: f, Limit: 100}, fams, now)
	}
	country, err := st.SituationsNear(bounded(t), roads.AreaQuery{State: "de", Filter: info, Limit: 10000}, fams, now)
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(country.Items, func(v roads.Situation) bool { return v.OriginKey == "acc-now" })
	if at < 0 || country.Items[at].State == nil {
		t.Fatalf("the accident now is in no Land: %d of %d", at, len(country.Items))
	}
	here := country.Items[at]
	for name, ask := range map[string]func(roads.Filter) (roads.Page, error){
		"the road": road,
		"the Land": func(f roads.Filter) (roads.Page, error) {
			return st.SituationsNear(bounded(t), roads.AreaQuery{State: *here.State, Filter: f, Limit: 10000}, fams, now)
		},
		"Germany": func(f roads.Filter) (roads.Page, error) {
			return st.SituationsNear(bounded(t), roads.AreaQuery{State: "de", Filter: f, Limit: 10000}, fams, now)
		},
		"a place": func(f roads.Filter) (roads.Page, error) {
			return st.SituationsNear(bounded(t), roads.AreaQuery{At: *here.Location, RadiusM: 3000, Filter: f, Limit: 100}, fams, now)
		},
	} {
		p, err := ask(later)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got, want := short(p), []string{"2026-000001#1", "2026-000002#1", "2026-000003#1", "2026-000003--p.1", "2026-000004#1", "2026-000006#1", "2026-000007#1", "works-ahead"}; !slices.Equal(got, want) {
			t.Errorf("%s in the days 20 to 27 lists %v, want %v", name, got, want)
		}
		if p, err = ask(info); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got, want := short(p), []string{"2026-000001--p.1", "2026-000001--p.2", "2026-000002#1", "2026-000002--p.1", "2026-000003#1", "2026-000006#1", "2026-000006--p.1", "2026-000007--p.1", "acc-now", "jam-now", "works-open"}; !slices.Equal(got, want) {
			t.Errorf("%s now lists %v, want %v", name, got, want)
		}
		for _, v := range p.Items {
			if folds := v.OriginKey == "2026-000001--p.1" || v.OriginKey == "2026-000001--p.2" || v.OriginKey == "2026-000007--p.1"; folds != slices.Contains(v.AlsoFrom, fixtures.PlannedWorksFamily) {
				t.Errorf("%s: %s is also from %v", name, v.OriginKey, v.AlsoFrom)
			}
		}
	}
	p, err := road(info)
	if err != nil {
		t.Fatal(err)
	}
	ms, _, _, err := st.Motorways(bounded(t), roads.CatalogueQuery{Road: "A991", Limit: 1}, fams.Roads, now)
	if err != nil || len(ms) != 1 || ms[0].Situations != len(p.Items) {
		t.Errorf("the catalogue counts %+v, the road lists %d: %v", ms, len(p.Items), err)
	}
}

// TestANightsWorkIsListedOnTheDayBeforeByItsNextWindow: a works of several
// nights, asked about eight hours before the next of them as a town's card asks
// (the coming day), is listed with that night's start and not with the works'
// own, so a reader sees that it is not in force; asked about now it is no row,
// and what is in force now stands beside it with a start that is past.
func TestANightsWorkIsListedOnTheDayBeforeByItsNextWindow(t *testing.T) {
	req.Covers(t, "FR-ROAD-003", "FR-ROAD-006")
	const works = "MaintenanceWorks"
	st, _ := private(t, planned(fixtures.PlannedWorksFamily, "nights", works, 54.3250, "10 days"), planned(fixtures.PlannedWorksFamily, "lasting", works, 54.3251, "10 days"),
		`update public.road_events set valid_windows = tstzmultirange(tstzrange(now() - interval '16 hours', now() - interval '8 hours'), tstzrange(now() + interval '8 hours', now() + interval '16 hours'))
		  where publication_id = 'nights'`)
	now := time.Now()
	for days, want := range map[int]map[string]time.Duration{0: {"lasting": -24 * time.Hour}, 1: {"lasting": -24 * time.Hour, "nights": 8 * time.Hour}} {
		f := roads.Filter{MinSeverity: roads.SeverityInfo}
		if days > 0 {
			f.Horizon = time.Duration(days) * 24 * time.Hour
			f.From, f.Until, f.Ahead = now, now.Add(f.Horizon), true
		}
		p, err := st.SituationsNear(bounded(t), roads.AreaQuery{At: geo.Point{Lat: 54.3250, Lon: 10.1200}, RadiusM: 5000, Filter: f, Limit: 20}, roads.Families{Roads: []string{fixtures.PlannedWorksFamily}}, now)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]time.Duration{}
		for _, v := range p.Items {
			if _, ok := map[string]bool{"nights": true, "lasting": true}[v.OriginKey]; ok {
				got[v.OriginKey] = v.From.Sub(now).Round(time.Hour)
			}
		}
		if !maps.Equal(got, want) {
			t.Errorf("over %d days the works start %v from now, want %v", days, got, want)
		}
	}
}
