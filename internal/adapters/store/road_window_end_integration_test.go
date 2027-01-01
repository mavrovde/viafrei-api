//go:build integration

package store_test

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/fixtures"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// endsAt is the town of a city's works, where every situation of endsSeed lies.
var endsAt = geo.Point{Lat: 51.4818, Lon: 7.2162}

// endsStarts are the starts of endsSeed's situations, from now.
var endsStarts = map[string]string{"now": "-1 day", "soon": "12 hours", "week": "3 days", "later": "30 days"}

// endsForms are the ways a source states a start: the operator's messages as a
// time (op-time), marked as future with the start in words (op-words), by the
// validity windows they list, one of them past (op-nights), and marked as
// future with no start to read (op-open, later only); an access point's as the
// whole validity (msg-time) and by its windows (msg-nights); and a city's works
// (city).
var endsForms = []string{"op-time", "op-words", "op-nights", "msg-time", "msg-nights", "city"}

// endsSeed plants on A991 and beside it one situation for each form and start,
// its key the form and the start.
func endsSeed() []string {
	out := domainSeed(
		`select vf_test.ensure_day('public.autobahn_events', now())`,
		`insert into public.autobahn_roads (road) values ('A991') on conflict do nothing`,
		// The town, by which a situation's Land is told.
		fmt.Sprintf(`insert into public.gazetteer_places (kind, name, name_norm, admin_code, population, source_id, external_id, geom, first_seen_at, last_seen_at)
			values ('city', 'Musterstadt', 'musterstadt', '05911000', 300000, 'bkg_gvisys', '05911000-ends', st_setsrid(st_makepoint(%g, %g), 4326)::geography, now(), now())`, endsAt.Lon, endsAt.Lat))
	berlin := func(at, form string) string {
		return `to_char((` + at + `) at time zone 'Europe/Berlin', '` + form + `')`
	}
	// One sweep: a road's messages are those of its newest.
	sweep := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	operator := func(key, ts, future, lines string, n int) string {
		return fmt.Sprintf(`insert into public.autobahn_events (observed_at, road, kind, ext_id, title, geom, raw, raw_hash, source, land_code)
			select '%[7]s'::timestamptz, 'A991', 'roadworks', '%[1]s', 'A991 | %[1]s', st_setsrid(st_makepoint(%[5]g, %[6]g), 4326)::geography,
			       jsonb_strip_nulls(jsonb_build_object('isBlocked', 'false', 'future', '%[3]s', 'startTimestamp', %[2]s, 'description', %[4]s)), decode(md5('%[1]s'), 'hex'), 'autobahn', '05'`,
			key, ts, future, lines, endsAt.Lon+float64(n)*0.0001, endsAt.Lat, sweep)
	}
	message := func(key, windows, start string, n int) string {
		return fmt.Sprintf(`insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, geom, overall_start, overall_end, valid_windows, source_feed, first_seen_at, updated_at, last_seen_at, land_code)
			values ('%[1]s', 's', '%[2]s', 1, '{"situationRecord": [{}]}', 'MaintenanceWorks', 'A991', st_setsrid(st_makepoint(%[5]g, %[6]g), 4326), %[4]s, now() + interval '300 days', %[3]s, '%[1]s', now(), now(), now(), '05')`,
			fixtures.PlannedWorksFamily, key, windows, start, endsAt.Lon+float64(n)*0.0001, endsAt.Lat+0.001)
	}
	n := 0
	for _, when := range slices.Sorted(maps.Keys(endsStarts)) {
		n++
		at := `now() + interval '` + endsStarts[when] + `'`
		future := fmt.Sprint(when != "now")
		words := `jsonb_build_array('A991: Bauarbeiten', 'Beginn: ' || ` + berlin(at, "DD.MM.YY") + ` || ' um ' || ` + berlin(at, "HH24:MI") + ` || ' Uhr')`
		span := func(from, to string) string {
			return berlin(from, "DD.MM.YYYY") + ` || ', um ' || ` + berlin(from, "HH24:MI") + ` || ' Uhr bis ' || ` + berlin(to, "DD.MM.YYYY") + ` || ', um ' || ` + berlin(to, "HH24:MI") + ` || ' Uhr'`
		}
		nights := `jsonb_build_array('In folgenden Zeiträumen gültig:', ` + span("now() - interval '9 days'", "now() - interval '8 days'") + `, ` + span(at, at+" + interval '2 days'") + `)`
		out = append(out,
			operator("op-time-"+when, `to_char((`+at+`) at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')`, future, `null::text`, n),
			operator("op-words-"+when, `null::text`, future, words, n+10),
			operator("op-nights-"+when, `null::text`, "false", nights, n+20),
			message("msg-time-"+when, "null", at, n),
			message("msg-nights-"+when, `tstzmultirange(tstzrange(now() - interval '9 days', now() - interval '8 days'), tstzrange(`+at+`, `+at+` + interval '2 days'))`, `now() - interval '9 days'`, n+10),
			work("bochum-baustellen", "city-"+when, "Straße "+when, "restricted", fmt.Sprint(endsAt.Lon+0.005*float64(n)), fmt.Sprint(endsAt.Lat+0.005), at, "now() + interval '300 days'", "", ""),
		)
	}
	return append(out, operator("op-open-later", "null::text", "true", "null::text", 40))
}

// TestNoListHoldsWhatBeginsAfterItsWindow: every question about road
// situations, asked about now, a day and a week ahead, lists what is in force
// and what begins in its window, and nothing that begins after it, however the
// source states the start; and so do the counts of what is in force.
//
// An entry marked as future whose start cannot be read is of no list about now
// and, as announced, of every one about the days ahead.
func TestNoListHoldsWhatBeginsAfterItsWindow(t *testing.T) {
	store.UnknownToThePlatform(t)
	req.Covers(t, "FR-ROAD-001", "FR-ROAD-003", "FR-ROAD-006")
	st, db := private(t, endsSeed()...)
	now := time.Now()
	fams := roads.Families{Roads: []string{roads.MotorwayFamily, fixtures.PlannedWorksFamily, "bochum-baustellen"}}
	// The Land the test world places the town in.
	country, err := st.SituationsNear(bounded(t), roads.AreaQuery{State: "de", Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 10000}, fams, now)
	if err != nil {
		t.Fatal(err)
	}
	here := slices.IndexFunc(country.Items, func(v roads.Situation) bool { return v.OriginKey == "op-time-now" })
	if here < 0 || country.Items[here].State == nil {
		t.Fatalf("the works now are in no Land: %d of %d", here, len(country.Items))
	}
	land := *country.Items[here].State
	inForce := 0
	windowOf := func(days int) roads.Filter {
		f := roads.Filter{MinSeverity: roads.SeverityInfo}
		if days > 0 {
			f.Horizon = time.Duration(days) * 24 * time.Hour
			f.From, f.Until, f.Ahead = now, now.Add(f.Horizon), true
		}
		return f
	}
	watched := func(days int) roads.Filter {
		return roads.Filter{MinSeverity: roads.SeverityInfo, Until: now.Add(time.Duration(days) * 24 * time.Hour)}
	}
	road := func(unregistered bool) func(roads.Filter) (roads.Page, error) {
		return func(f roads.Filter) (roads.Page, error) {
			return st.SituationsOnRoad(bounded(t), roads.CorridorQuery{Road: "A991", Direction: roads.DirectionBoth, Unregistered: unregistered, Class: roads.ClassMotorway, Filter: f, Limit: 200}, fams, now)
		}
	}
	area := func(q roads.AreaQuery) func(roads.Filter) (roads.Page, error) {
		return func(f roads.Filter) (roads.Page, error) {
			q.Filter, q.Limit = f, 10000
			return st.SituationsNear(bounded(t), q, fams, now)
		}
	}
	kinds := func(ask func(roads.Filter) (roads.Page, error)) func(roads.Filter) (roads.Page, error) {
		return func(f roads.Filter) (roads.Page, error) {
			f.Kinds = []roads.Kind{roads.KindRoadworks}
			return ask(f)
		}
	}
	place := area(roads.AreaQuery{At: endsAt, RadiusM: 8000})
	for _, r := range []struct {
		name   string
		cities bool
		window func(int) roads.Filter
		ask    func(roads.Filter) (roads.Page, error)
	}{
		{"a motorway", false, windowOf, road(false)},
		{"a road", false, windowOf, road(true)},
		{"a place", true, windowOf, place},
		{"a place's roadworks", true, windowOf, kinds(place)},
		{"a Land", false, windowOf, area(roads.AreaQuery{State: land})},
		{"a Land's roadworks", false, windowOf, kinds(area(roads.AreaQuery{State: land}))},
		{"Germany", false, windowOf, area(roads.AreaQuery{State: "de"})},
		{"a road watched", false, watched, road(false)},
		{"a place watched", true, watched, place},
	} {
		t.Run(r.name, func(t *testing.T) {
			for days, starts := range map[int][]string{0: {"now"}, 1: {"now", "soon"}, 7: {"now", "soon", "week"}} {
				var want []string
				for _, form := range endsForms {
					for _, when := range starts {
						if form != "city" || r.cities {
							want = append(want, form+"-"+when)
						}
					}
				}
				if days > 0 {
					want = append(want, "op-open-later")
				}
				p, err := r.ask(r.window(days))
				if err != nil {
					t.Fatal(err)
				}
				var got []string
				for _, v := range p.Items {
					if strings.Count(v.OriginKey, "-") > 0 && slices.ContainsFunc(append([]string{"op-open"}, endsForms...), func(f string) bool { return strings.HasPrefix(v.OriginKey, f+"-") }) {
						got = append(got, v.OriginKey)
					}
				}
				slices.Sort(got)
				slices.Sort(want)
				if !slices.Equal(got, want) {
					t.Errorf("%d days ahead:\n got %v\nwant %v", days, got, want)
				}
				if r.name == "a motorway" && days == 0 {
					inForce = len(got)
				}
			}
		})
	}
	t.Run("the counts", func(t *testing.T) {
		ms, _, _, err := st.Motorways(bounded(t), roads.CatalogueQuery{Road: "A991", Limit: 1}, fams.Roads, now)
		if err != nil || len(ms) != 1 || ms[0].Situations != inForce {
			t.Errorf("the register counts %+v, the road lists %d now: %v", ms, inForce, err)
		}
		count := func() map[string]int {
			t.Helper()
			r, err := st.National(bounded(t), "roads", fams.Roads, now, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			out := map[string]int{}
			for _, v := range r.Rows {
				out[v.Section+" "+v.Key+" "+v.Family] = v.N
			}
			return out
		}
		all := count()
		conn, err := db.Owner(bounded(t))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close(bounded(t)) }()
		drop := func(sql string) {
			t.Helper()
			if _, err := conn.Exec(bounded(t), sql); err != nil {
				t.Fatal(err)
			}
		}
		drop(`delete from public.autobahn_events where road = 'A991' and ext_id ~ '-(soon|week|later)$'`)
		drop(`delete from public.road_events where road_number = 'A991' and publication_id ~ '-(soon|week|later)$'`)
		if without := count(); !maps.Equal(all, without) {
			t.Errorf("the national counts hold what is announced: %v, without it %v", all, without)
		}
		drop(`delete from public.autobahn_events where road = 'A991'`)
		if bare := count(); maps.Equal(all, bare) {
			t.Errorf("the national counts do not hold what is in force: %v", all)
		}
	})
}
