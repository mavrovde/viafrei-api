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
// time (op-time), marked as future with the start in words (op-words), in words
// alone, with no mark (op-said), by the
// validity windows they list, one of them past (op-nights), and marked as
// future with no start to read (op-open, later only); an access point's as the
// whole validity (msg-time) and by its windows (msg-nights); and a city's works
// (city).
var endsForms = []string{"op-time", "op-words", "op-said", "op-nights", "msg-time", "msg-nights", "city"}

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
			operator("op-said-"+when, `null::text`, "false", words, n+30),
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
				shownAsTheyBegin(t, p.Items, now, r.window(days).Ahead)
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

// shownAsTheyBegin: each situation is shown from the start it has next, a works
// by its windows too, however many are past; those to come, and the one that
// states no start to read, stand in a list ahead after all in force.
func shownAsTheyBegin(t *testing.T, items []roads.Situation, now time.Time, ahead bool) {
	t.Helper()
	after := map[string]time.Duration{"soon": 12 * time.Hour, "week": 3 * 24 * time.Hour, "later": 30 * 24 * time.Hour}
	toCome := false
	for _, v := range items {
		i := strings.LastIndex(v.OriginKey, "-")
		if i < 0 || !strings.HasPrefix(v.OriginKey, "op-") && !strings.HasPrefix(v.OriginKey, "msg-") {
			continue
		}
		form, when := v.OriginKey[:i], v.OriginKey[i+1:]
		if v.StartUnknown != (form == "op-open") {
			t.Errorf("%s: start not known %v", v.OriginKey, v.StartUnknown)
		}
		in, later := after[when]
		if later && form != "op-open" {
			// The words state minutes.
			if d := v.From.Sub(now.Add(in)); d < -2*time.Minute || d > 2*time.Minute {
				t.Errorf("%s is shown from %s, want %s", v.OriginKey, v.From, now.Add(in))
			}
		}
		if ahead && toCome && !later {
			t.Errorf("%s, in force, stands after one to come", v.OriginKey)
		}
		toCome = toCome || later
	}
}

// TestWhatBeginsInALaterWindow: a window that begins after now holds the
// operator's works by any of the validity windows they list, also of one in
// force now and of one whose first is past, beside those that begin sooner and
// state no end; and a list of what starts holds the nights that come next.
func TestWhatBeginsInALaterWindow(t *testing.T) {
	store.UnknownToThePlatform(t)
	req.Covers(t, "FR-ROAD-001", "FR-ROAD-006")
	seed := endsSeed()
	berlin := func(at string) string {
		return `to_char((now() + interval '` + at + `') at time zone 'Europe/Berlin', 'DD.MM.YYYY, "um" HH24:MI "Uhr"')`
	}
	// In force now and again in three days.
	seed = append(seed, `insert into public.autobahn_events (observed_at, road, kind, ext_id, title, geom, raw, raw_hash, source, land_code)
		select observed_at, road, kind, 'op-again', title, geom, jsonb_build_object('isBlocked', 'false', 'future', 'false', 'description',
		       jsonb_build_array('In folgenden Zeiträumen gültig:', `+berlin("-1 hour")+` || ' bis ' || `+berlin("5 hours")+`, `+berlin("72 hours")+` || ' bis ' || `+berlin("80 hours")+`)),
		       decode(md5('op-again'), 'hex'), source, land_code from public.autobahn_events where ext_id = 'op-nights-now'`)
	// A start to come beside windows: the first is shut on that day until later,
	// the other open on it.
	for key, windows := range map[string]string{"at-window": berlin("60 hours") + ` || ' bis ' || ` + berlin("65 hours"), "at-stated": berlin("40 hours") + ` || ' bis ' || ` + berlin("50 hours")} {
		seed = append(seed, `insert into public.autobahn_events (observed_at, road, kind, ext_id, title, geom, raw, raw_hash, source, land_code)
		select observed_at, road, kind, '`+key+`', title, geom, jsonb_build_object('isBlocked', 'false', 'future', 'true', 'description',
		       jsonb_build_array('Beginn: ' || to_char((now() + interval '48 hours') at time zone 'Europe/Berlin', 'DD.MM.YY "um" HH24:MI "Uhr"'), 'In folgenden Zeiträumen gültig:', `+windows+`)),
		       decode(md5('`+key+`'), 'hex'), source, land_code from public.autobahn_events where ext_id = 'op-nights-now'`)
	}
	st, _ := private(t, seed...)
	now := time.Now()
	fams := roads.Families{Roads: []string{roads.MotorwayFamily}}
	keys := func(p roads.Page) []string {
		var out []string
		for _, v := range p.Items {
			if strings.HasPrefix(v.OriginKey, "op-") {
				out = append(out, v.OriginKey)
			}
		}
		slices.Sort(out)
		return out
	}
	later := roads.Filter{MinSeverity: roads.SeverityInfo, From: now.Add(70 * time.Hour), Until: now.Add(90 * time.Hour), Ahead: true}
	p, err := st.SituationsOnRoad(bounded(t), roads.CorridorQuery{Road: "A991", Direction: roads.DirectionBoth, Class: roads.ClassMotorway, Filter: later, Limit: 200}, fams, now)
	if got, want := keys(p), []string{"op-again", "op-nights-week", "op-said-soon", "op-said-week", "op-time-soon", "op-time-week", "op-words-soon", "op-words-week"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("a later window: %v, want %v: %v", got, want, err)
	}
	week := roads.Filter{MinSeverity: roads.SeverityInfo, From: now, Until: now.Add(7 * 24 * time.Hour), Ahead: true}
	p, err = st.SituationsNear(bounded(t), roads.AreaQuery{State: "de", Starting: true, Filter: week, Limit: 10000}, fams, now)
	if got, want := keys(p), []string{"op-nights-soon", "op-nights-week", "op-said-soon", "op-said-week", "op-time-soon", "op-time-week", "op-words-soon", "op-words-week"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("what starts in the week: %v, want %v: %v", got, want, err)
	}
	for key, in := range map[string]time.Duration{"at-window": 60 * time.Hour, "at-stated": 48 * time.Hour} {
		i := slices.IndexFunc(p.Items, func(v roads.Situation) bool { return v.OriginKey == key })
		if i < 0 {
			t.Errorf("%s does not start in the week", key)
		} else if d := p.Items[i].From.Sub(now.Add(in)); d.Abs() > 2*time.Minute {
			t.Errorf("%s is shown from %s, want %s", key, p.Items[i].From, now.Add(in))
		}
	}
}

// TestWhatTheWriterDerivedIsReadAsTheEntryItself: an operator's entry whose
// writer stored the start it states and what its validity windows say answers as
// the same entry without them, in the lists and in the national counts; and the
// stored ones are what is read while they stand.
func TestWhatTheWriterDerivedIsReadAsTheEntryItself(t *testing.T) {
	store.UnknownToThePlatform(t)
	req.Covers(t, "FR-ROAD-001", "FR-ROAD-003")
	st, db := private(t, endsSeed()...)
	now := time.Now()
	fams := roads.Families{Roads: []string{roads.MotorwayFamily}}
	conn, err := db.Owner(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(bounded(t)) }()
	write := func(sql string) {
		t.Helper()
		if _, err := conn.Exec(bounded(t), sql); err != nil {
			t.Fatal(err)
		}
	}
	read := func() (out []string) {
		t.Helper()
		for _, f := range []roads.Filter{{MinSeverity: roads.SeverityInfo}, {MinSeverity: roads.SeverityInfo, From: now, Until: now.Add(7 * 24 * time.Hour), Ahead: true}} {
			p, err := st.SituationsOnRoad(bounded(t), roads.CorridorQuery{Road: "A991", Direction: roads.DirectionBoth, Class: roads.ClassMotorway, Filter: f, Limit: 200}, fams, now)
			if err != nil {
				t.Fatal(err)
			}
			for _, v := range p.Items {
				out = append(out, fmt.Sprint(f.Ahead, " ", v.OriginKey, " ", v.From.UTC().Format(time.RFC3339), " ", v.StartUnknown))
			}
		}
		return out
	}
	entry := read()
	write(`update public.autobahn_events e set derived_starts_at = s.starts_at, derived_future = s.future,
		states_validity = v.holds is not null, validity_at_write = v.holds, validity_next_change = autobahn_validity_next_change(e.raw->'description', e.observed_at)
		from public.autobahn_events o cross join lateral autobahn_starts_at(o.raw) s
		cross join lateral (select autobahn_validity_overlaps(o.raw->'description', o.observed_at, o.observed_at) holds) v
		where o.ext_id = e.ext_id and o.observed_at = e.observed_at and e.road = 'A991'`)
	if written := read(); !slices.Equal(entry, written) || len(entry) < 10 {
		t.Errorf("with what the writer derived:\n%v\nwithout it:\n%v", written, entry)
	}
	write(`update public.autobahn_events set derived_starts_at = now() + interval '40 days' where ext_id = 'op-time-now'`)
	write(`update public.autobahn_events set validity_at_write = false, validity_next_change = now() + interval '40 days' where ext_id = 'op-nights-now'`)
	left := read()
	for _, key := range []string{"op-time-now", "op-nights-now"} {
		if slices.ContainsFunc(left, func(s string) bool { return strings.Contains(s, key) }) {
			t.Errorf("%s is listed against what its writer derived", key)
		}
	}
	// The verdict no longer stands: the entry is asked again.
	write(`update public.autobahn_events set validity_next_change = now() - interval '10 seconds' where ext_id = 'op-nights-now'`)
	if again := read(); !slices.ContainsFunc(again, func(s string) bool { return strings.Contains(s, "false op-nights-now ") }) {
		t.Errorf("a verdict that has run out is still read: %v", again)
	}
}
