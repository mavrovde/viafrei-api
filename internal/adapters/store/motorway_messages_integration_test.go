//go:build integration

package store_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/pgtest"
)

// toState moves the road operator's messages as a writer of state has them:
// one row of road_events for each message, its entry whole, closed at the first
// reading of its road that lacks it, and in road_event_ticks what it said at
// each reading.
// What a planted snapshot holds beside its entry, or instead of one, the entry
// says, as the publisher does.
var toState = []string{
	`create temp table moved as
	 select e.*, 'autobahn:' || e.road || ':' || e.kind source_id, (select min(n.observed_at) from autobahn_events n where n.road = e.road and n.observed_at > e.last_at + interval '30 seconds') closed,
	        min(e.observed_at) over (partition by e.road, e.kind, e.ext_id) first_at,
	        coalesce(autobahn_raw_resolve(e.raw, e.raw_hash, e.ext_id, e.observed_at), '{}') || jsonb_strip_nulls(jsonb_build_object(
	          'identifier', e.ext_id, 'title', e.title, 'subtitle', ' ' || e.subtitle, 'abnormalTrafficType', e.abnormal_traffic_type,
	          'delayTimeValue', (e.delay_s / 60.0)::text, 'extent', e.extent, 'future', case when e.derived_future then true end)) entry
	   from (select x.*, max(x.observed_at) over (partition by x.road, x.kind, x.ext_id) last_at from autobahn_events x) e`,
	`insert into road_events (feed_key, source_feed, source_id, publication_id, version, publisher, event_type, road_number, geom, overall_start, valid_windows, payload,
	                          first_seen_at, last_seen_at, updated_at, closed_at)
	 select distinct on (m.source_id, m.ext_id) 'autobahn', 'autobahn', m.source_id, m.ext_id, 1, 'Autobahn GmbH des Bundes', m.kind, m.road, m.geom::geometry,
	        coalesce(m.derived_starts_at, (autobahn_starts_at(m.entry)).starts_at),
	        case when m.validity_at_write is not null and m.entry->'description' is null then tstzmultirange(case when m.validity_at_write then tstzrange(m.observed_at, m.validity_next_change)
	          else tstzrange(m.validity_next_change, m.validity_next_change + interval '1 hour') end) end, m.entry, m.first_at, m.observed_at, m.observed_at, m.closed
	   from moved m where m.source = 'autobahn' order by m.source_id, m.ext_id, m.observed_at desc`,
	`select vf_test.ensure_day('public.road_event_ticks', d.observed_at) from (select distinct observed_at from moved) d`,
	`insert into road_event_ticks (observed_at, feed_key, source_id, publication_id, version, payload)
	 select distinct on (m.source_id, m.ext_id, m.observed_at) m.observed_at, 'autobahn', m.source_id, m.ext_id, 1, m.entry from moved m where m.source = 'autobahn'`,
	`drop table moved`,
	`delete from autobahn_events where source = 'autobahn'`,
	`delete from autobahn_sweeps`,
}

// inEitherTable runs check over the planted rows as they are, the snapshots,
// and with the road operator's messages moved to road_events.
func inEitherTable(t *testing.T, rows []string, check func(*testing.T, *store.Store, *pgtest.DB)) {
	t.Helper()
	for name, all := range map[string][]string{"snapshots": rows, "state": slices.Concat(rows, toState)} {
		t.Run(name, func(t *testing.T) {
			st, db := private(t, all...)
			check(t, st, db)
		})
	}
}

// stretchSeed is, beside motorwaySeed and autobahnListSeed, what the readers
// tell a message by: a title that names another road than the one it is filed
// under, validity windows in words that hold now and that do not, a start to
// come, one marked as future without a start, no position and no entry.
var stretchSeed = []string{
	`insert into public.autobahn_roads (road) values ('A8') on conflict do nothing`,
	`insert into public.autobahn_events (observed_at, road, kind, ext_id, title, subtitle, abnormal_traffic_type, delay_s, geom, extent, raw, raw_hash, source)
	 select now() - interval '1 minute', r, k, x, t, 'Nord -> Süd', a, d, case when x <> 'n1' then 'SRID=4326;POINT(11.65 48.15)'::geography end, null, p, decode(md5(x), 'hex'), 'autobahn'
	   from (values
	     ('A8', 'warning', 'f1', 'A8 / A99 | Kreuz', 'SLOW_TRAFFIC', 120, jsonb_build_object('isBlocked', 'false')),
	     ('A8', 'closure', 'f2', 'A99 | Ausfahrt', null, null, jsonb_build_object('isBlocked', 'true')),
	     ('A99', 'roadworks', 'v1', 'A99 | Nachts', null, null, jsonb_build_object('description', jsonb_build_array('Die Maßnahme ist in folgenden Zeiträumen gültig:',
	        'Jeden Tag zwischen dem ' || to_char(now() - interval '9 days', 'DD.MM.YY') || ' und dem ' || to_char(now() + interval '9 days', 'DD.MM.YY') || ' von 00:00 bis 23:59'))),
	     ('A99', 'closure', 'v2', 'A99 | Später', null, null, jsonb_build_object('description', jsonb_build_array('Die Maßnahme ist in folgenden Zeiträumen gültig:',
	        'Jeden Tag zwischen dem ' || to_char(now() + interval '5 days', 'DD.MM.YY') || ' und dem ' || to_char(now() + interval '9 days', 'DD.MM.YY') || ' von 08:00 bis 17:00'))),
	     ('A99', 'roadworks', 'u1', 'A99 | Künftig', null, null, jsonb_build_object('future', true)),
	     ('A99', 'closure', 'n1', 'A99 | Ohne Ort', null, null, jsonb_build_object('isBlocked', 'true')),
	     ('A99', 'warning', 'n2', 'A99 | Gefahr', null, null, '{}'::jsonb)) v(r, k, x, t, a, d, p)`,
	`insert into public.autobahn_jam_hours (hour_start, road, jam_titles, jam_subtitles)
	 values (date_trunc('hour', now() - interval '1 minute', 'UTC'), 'A99', array['A99 | AS Musterau - AS Testheim'], array['München -> Salzburg']) on conflict do nothing`,
}

// oneReading makes the newest snapshots, planted a moment apart, one reading.
var oneReading = []string{
	`update autobahn_events e set observed_at = m.at from (select max(observed_at) at from autobahn_events) m where e.observed_at > m.at - interval '30 seconds'`,
	`delete from autobahn_sweeps`,
	`insert into autobahn_sweeps (road, kind, observed_at) select road, kind, max(observed_at) from autobahn_events group by road, kind`,
}

// motorwayAnswers are what the readers of the road operator's messages answer
// at at, each as JSON, by name.
func motorwayAnswers(t *testing.T, st *store.Store, at time.Time) map[string]string {
	t.Helper()
	fams, out := families(t, st, "roads"), map[string]string{}
	keep := func(name string, v any, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		out[name] = string(b)
	}
	for _, road := range []string{"A99", "A8", "A991"} {
		q, _ := roads.MotorwayQueryOf(road, 50, at, fams)
		m, err := st.MotorwayAt(bounded(t), q)
		// A jam's readings are the snapshots themselves, or every five minutes of
		// it (TestAJamOfStateHasItsReadings).
		m.JamTicks = nil
		keep("motorway "+road, m, err)
		s, err := st.RoadStatusAt(bounded(t), roads.RoadStatusQuery{Road: road, Now: at, WindowEnd: at.Add(72 * time.Hour), Open: fams, Limit: 50})
		keep("road status "+road, s, err)
		e, err := st.MotorwayExit(bounded(t), road, at, time.Hour, true)
		keep("motorway page "+road, e, err)
		p, err := st.SituationsOnRoad(bounded(t), roads.CorridorQuery{Road: road, Direction: roads.DirectionBoth, Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 50}, onRoads(fams), at)
		keep("situations on "+road, p, err)
		c, err := st.MotorwayCrossings(bounded(t), road, onRoads(fams), at)
		keep("crossings "+road, c, err)
	}
	for _, later := range []time.Duration{20 * time.Minute, 2 * time.Hour} {
		e, err := st.MotorwayExit(bounded(t), "A97", at.Add(later), time.Hour, true)
		keep("page of a motorway without a message "+later.String(), e, err)
	}
	near := roads.AreaQuery{At: geo.Point{Lat: 48.1, Lon: 11.6}, RadiusM: 30000, Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 100}
	a, err := st.SituationsNear(bounded(t), near, onRoads(fams), at)
	keep("situations near", a, err)
	de, err := st.SituationsNear(bounded(t), roads.AreaQuery{State: "de", Limit: 1000,
		Filter: roads.Filter{MinSeverity: roads.SeverityInfo, From: at, Until: at.Add(10 * 24 * time.Hour)}}, onRoads(fams), at)
	keep("situations of Germany", de, err)
	n, err := st.National(bounded(t), "roads", fams, at, time.Hour)
	n.ReadAt = time.Time{}
	keep("national", n, err)
	j, err := st.NowJamsMotorway(bounded(t), []string{now.JamMotorwayFamily}, at)
	keep("jams near the cities", j, err)
	r, err := st.NowReports(bounded(t), fams, at)
	keep("reports", r, err)
	ms, counted, _, err := st.Motorways(bounded(t), roads.CatalogueQuery{Limit: 200}, fams, at)
	keep("motorways", []any{ms, counted}, err)
	h, err := st.LandJamHours(bounded(t), at, 50000)
	keep("jams of the day", h, err)
	for _, ago := range []time.Duration{0, 15 * time.Minute} {
		f, err := st.MotorwayFrameAt(bounded(t), []string{"A99", "A8", "A991"}, at.Add(-ago), time.Now)
		keep("map frame "+ago.String(), f, err)
	}
	return out
}

// TestTheMotorwayAnswersAreTheSameFromEitherTable: every reader of the road
// operator's messages answers the same when they are the snapshots of
// autobahn_events and when they are rows of road_events, and while both hold
// them: none twice, none missing.
func TestTheMotorwayAnswersAreTheSameFromEitherTable(t *testing.T) {
	st, db := private(t, slices.Concat(motorwaySeed, autobahnListSeed, stretchSeed, oneReading)...)
	at := time.Now()
	snapshots := motorwayAnswers(t, st, at)
	for name, rows := range map[string]string{
		"motorway A99": `"j1.de1"`, "road status A99": `"n1"`, "motorway page A99": `"n2"`, "situations on A99": `autobahn:n1`,
		"situations near": `autobahn:f1`, "situations of Germany": `autobahn:c1`, "reports": `"j1.de1"`, "jams of the day": `A99`,
	} {
		if !strings.Contains(snapshots[name], rows) {
			t.Errorf("%s: no %s to compare: %s", name, rows, snapshots[name])
		}
	}
	compare := func(state string) {
		t.Helper()
		for name, got := range motorwayAnswers(t, st, at) {
			if want := snapshots[name]; got != want {
				i := 0
				for i < min(len(got), len(want)) && got[i] == want[i] {
					i++
				}
				i = max(0, i-200)
				t.Errorf("%s, %s, where they part:\n%.500s\nof the snapshots:\n%.500s", name, state, got[i:], want[i:])
			}
		}
	}
	exec := func(sql ...string) {
		t.Helper()
		conn, err := db.Owner(bounded(t))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close(context.Background()) }()
		for _, s := range sql {
			if _, err := conn.Exec(bounded(t), s); err != nil {
				t.Fatalf("%s: %v", s, err)
			}
		}
	}
	exec(toState[:len(toState)-2]...)
	compare("both tables filled, the snapshots still written")
	exec(`update autobahn_sweeps set observed_at = observed_at - interval '11 minutes'`)
	compare("both tables filled, the snapshots written no more")
	exec(toState[len(toState)-2:]...)
	compare("road_events alone")
}

// onRoadAt are the road operator's messages listed on road at at, each with
// whether it is in force, by its public id.
func onRoadAt(t *testing.T, st *store.Store, road string, at time.Time) []string {
	t.Helper()
	p, err := st.SituationsOnRoad(bounded(t), roads.CorridorQuery{Road: road, Direction: roads.DirectionBoth,
		Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 50}, onRoads(families(t, st, "roads")), at)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, s := range p.Items {
		out = append(out, strings.TrimPrefix(s.ID, "autobahn:"))
	}
	slices.Sort(out)
	return out
}

// TestAMessageOfStateStandsWhileItIsOpenAndSeen: in road_events a road that is
// not read keeps its messages for half an hour and no other road's, a closed
// message is gone at once, and the app's next snapshot answers again alone.
func TestAMessageOfStateStandsWhileItIsOpenAndSeen(t *testing.T) {
	seed := slices.Concat(motorwaySeed, stretchSeed, oneReading, toState)
	for name, c := range map[string]struct {
		change  string
		a8, a99 bool
	}{
		"both read":                         {`select 1`, true, true},
		"one not read for 20 minutes":       {`update road_events set last_seen_at = now() - interval '20 minutes' where road_number = 'A8' and feed_key = 'autobahn'`, true, true},
		"one not read for 31 minutes":       {`update road_events set last_seen_at = now() - interval '31 minutes' where road_number = 'A8' and feed_key = 'autobahn'`, false, true},
		"all of one closed":                 {`update road_events set closed_at = now() where road_number = 'A8' and feed_key = 'autobahn'`, false, true},
		"a snapshot after them, of another": {`insert into autobahn_events (observed_at, road, kind, ext_id, title, source) values (now(), 'A8', 'closure', 'f2', 'A8 | Wieder', 'autobahn')`, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			st, _ := private(t, append(slices.Clone(seed), c.change)...)
			at := time.Now()
			a8, a99 := onRoadAt(t, st, "A8", at), onRoadAt(t, st, "A99", at)
			if slices.Contains(a8, "f2") != c.a8 || slices.Contains(a99, "n1") != c.a99 {
				t.Errorf("A8 %v, A99 %v", a8, a99)
			}
			if d := slices.Compact(slices.Clone(a99)); len(d) != len(a99) {
				t.Errorf("a message twice: %v", a99)
			}
			tick, err := st.MotorwayAt(bounded(t), roads.MotorwayQuery{Road: "A8", Limit: 5, Now: at})
			if err != nil || tick.Tick.IsZero() == c.a8 {
				t.Errorf("the reading of the A8: %v %v", tick.Tick, err)
			}
		})
	}
}

// TestTheTableIsLeftForOneSeenClearlyLater: a row of road_events beside the
// snapshots changes nothing while they are written, also when one is late; the
// operator's messages are read there once one was seen ten minutes after the
// newest snapshot, which stands until then, and here again with the next one.
func TestTheTableIsLeftForOneSeenClearlyLater(t *testing.T) {
	beside := func(age string) []string {
		return []string{
			`update autobahn_events set observed_at = now() - interval '` + age + `' where observed_at > now() - interval '2 minutes'`, `delete from autobahn_sweeps`, oneReading[2],
			`insert into road_events (feed_key, source_feed, source_id, publication_id, version, publisher, event_type, road_number, geom, overall_start, payload, first_seen_at, last_seen_at, updated_at)
			 values ('autobahn', 'autobahn', 'autobahn:A8:closure', 's1', 1, 'Autobahn GmbH des Bundes', 'closure', 'A8', 'SRID=4326;POINT(11.65 48.15)', now() - interval '1 day',
			         '{"identifier": "s1", "title": "A8 | Probe", "isBlocked": "true"}', now(), now(), now())`,
		}
	}
	again := `insert into autobahn_events (observed_at, road, kind, ext_id, title, source) values (now(), 'A8', 'closure', 'f9', 'A8 | Wieder', 'autobahn')`
	for name, c := range map[string]struct {
		rows []string
		want string
	}{
		"a sweep 5 minutes old":  {beside("5 minutes"), "f2"},
		"a sweep 9 minutes old":  {beside("9 minutes"), "f2"},
		"a sweep 11 minutes old": {beside("11 minutes"), "s1"},
		"the way back":           {append(beside("11 minutes"), again), "f9"},
	} {
		t.Run(name, func(t *testing.T) {
			st, _ := private(t, slices.Concat(motorwaySeed, stretchSeed, oneReading, c.rows)...)
			got := onRoadAt(t, st, "A8", time.Now())
			for _, id := range []string{"f2", "s1", "f9"} {
				if slices.Contains(got, id) != (id == c.want) {
					t.Errorf("the A8 has %v, want %s alone of the three", got, c.want)
				}
			}
		})
	}
}

// TestStoredValidityWindowsDecideAsTheWordsDo: a message of road_events is in
// force by its stored windows (valid_windows), whatever its words say, and
// without any by its words.
func TestStoredValidityWindowsDecideAsTheWordsDo(t *testing.T) {
	st, _ := private(t, append(slices.Concat(motorwaySeed, stretchSeed, oneReading, toState),
		`update road_events set valid_windows = tstzmultirange(tstzrange(now() + interval '1 hour', now() + interval '2 hours')) where publication_id = 'v1'`,
		`update road_events set valid_windows = tstzmultirange(tstzrange(now() - interval '1 hour', now() + interval '2 hours')) where publication_id = 'n2'`)...)
	at := time.Now()
	starts := map[string]time.Time{}
	p, err := st.SituationsNear(bounded(t), roads.AreaQuery{State: "de", Limit: 1000,
		Filter: roads.Filter{MinSeverity: roads.SeverityInfo, From: at, Until: at.Add(10 * 24 * time.Hour)}}, onRoads([]string{"autobahn"}), at)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range p.Items {
		starts[strings.TrimPrefix(s.ID, "autobahn:")] = s.From
	}
	if d := starts["v1"].Sub(at); d < 55*time.Minute || d > 65*time.Minute {
		t.Errorf("v1, its next stored window in an hour, starts %v", starts["v1"])
	}
	if d := starts["v2"].Sub(at); d < 4*24*time.Hour {
		t.Errorf("v2, by its words in five days, starts %v", starts["v2"])
	}
	if starts["n2"].After(at) {
		t.Errorf("n2, in its stored window, starts %v", starts["n2"])
	}
}

// TestAPastFrameHasWhatAMessageSaidThen: the live map's past frame counts a
// message of road_events by the content it had then, and not one that came or
// ended otherwise.
func TestAPastFrameHasWhatAMessageSaidThen(t *testing.T) {
	st, db := private(t, append(slices.Concat(motorwaySeed, toState),
		// a jam now, a warning that is none twenty minutes ago
		`update road_event_ticks set payload = payload - 'abnormalTrafficType' where publication_id = 'j1.de1' and observed_at < now() - interval '15 minutes'`,
		`update road_events set first_seen_at = now() - interval '1 hour', closed_at = now() - interval '5 minutes' where publication_id = 'r1.de1'`)...)
	at := time.Now()
	frame := func(ago time.Duration) roads.SituationCounts {
		f, err := st.MotorwayFrameAt(bounded(t), []string{"A99"}, at.Add(-ago), time.Now)
		if err != nil {
			t.Fatal(err)
		}
		return f["A99"]
	}
	if f := frame(0); f.Jams != 1 || f.Roadworks != 1 {
		t.Errorf("now: %+v", f)
	}
	// the A99 had messages then, whatever became of them
	if f, err := st.MotorwayFrameAt(bounded(t), []string{"A99"}, at.Add(-3*time.Hour), time.Now); err != nil || f != nil {
		t.Errorf("a frame from before any reading: %+v %v", f, err)
	}
	if f := frame(15 * time.Minute); f.Jams != 0 || f.Warnings != 1 || f.Roadworks != 1 {
		t.Errorf("15 minutes ago: %+v", f)
	}
	// The road is swept then though all its messages have ended since.
	ownerExec(t, db, `update road_events set closed_at = now() where feed_key = 'autobahn' and closed_at is null`)
	if f := frame(15*time.Minute + time.Millisecond); f.Warnings != 1 || f.Roadworks != 1 {
		t.Errorf("15 minutes ago, ended since: %+v", f)
	}
}

// TestAJamOfStateHasItsReadings: the last half hour of a jam of road_events is
// told every five minutes by what it said then, from its first reading on, so
// its trend is the one of the snapshots.
func TestAJamOfStateHasItsReadings(t *testing.T) {
	seed := slices.Concat(motorwaySeed, oneReading)
	for name, rows := range map[string][]string{"snapshots": seed, "state": slices.Concat(seed, toState)} {
		st, _ := private(t, rows...)
		m, err := st.MotorwayAt(bounded(t), roads.MotorwayQuery{Road: "A99", Limit: 5, Now: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
		n := len(m.JamTicks)
		if want := map[string]int{"snapshots": 3, "state": 5}[name]; n != want {
			t.Fatalf("%s: %d readings, not %d: %+v", name, n, want, m.JamTicks)
		}
		first, last := m.JamTicks[0], m.JamTicks[n-1]
		if *first.DelayS != 1200 || *last.DelayS != 2340 || !last.At.Equal(m.Tick) || *last.Extents[0] != "48.1,11.6,48.39,11.6" {
			t.Errorf("%s: from %+v to %+v, the reading of %v", name, first, last, m.Tick)
		}
	}
}
