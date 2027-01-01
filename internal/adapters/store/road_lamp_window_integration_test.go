//go:build integration

package store_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/fixtures"
)

// windowAt is the instant the window tests read at: an hour into the
// planted situations' day.
var windowAt = time.Date(2102, 1, 1, 1, 0, 0, 0, time.UTC)

// A traffic message gives the lamp a reason only while one of its validity
// windows holds the read's instant: a night closure read at noon is no message and not
// among the situations in force, and a question over the coming day lists it,
// shown from its next window (not a past one); the window's first instant
// is in force, the minute after its end is not, and the page's next change
// is the window's start. A message typed abnormal traffic is a jam only when
// a record of it states a jam's traffic type; without one (a long roadwork,
// a standing traffic order) it is a restriction, in the national picture
// too.
func TestATrafficMessageCountsOnlyWithinItsWindowsAndIsAJamByItsType(t *testing.T) {
	st, pdb := private(t, `insert into vf_seed.traffic_event (event_id, event_kind, road_ref, road_class, location, valid_from,
    headline, source_ref, origin_key, published_at, recorded_at, changed_at)
  select '`+fixtures.PlantedEvent("")+`' || v.id, v.kind, 'A101', 'motorway', e.location, '2102-01-01T00:00:00Z',
    v.headline, e.source_ref, v.id, '2102-01-01T00:00:00Z', '2102-01-01T00:00:00Z', '2102-01-01T00:00:00Z'
  from vf_seed.traffic_event e,
    (values ('ev-w-night', 'closure', 'Nachtsperrung'), ('ev-w-works', 'jam', 'AbnormalTraffic'), ('ev-w-jam', 'jam', 'AbnormalTraffic')) v(id, kind, headline)
  where e.event_id = '`+fixtures.PlantedEvent("ev-u-kind")+`'`,
		`update public.road_events set valid_windows = tstzmultirange(tstzrange('2020-01-01T02:00:00Z', '2020-01-01T03:00:00Z'), tstzrange('2102-01-01T02:00:00Z', '2102-01-01T03:00:00Z'))
  where publication_id = 'ev-w-night'`,
		`update public.road_events set payload = '{"situationRecord": [{"abnormalTrafficType": [{"#text": "other"}]}]}'
  where publication_id = 'ev-w-works'`,
		`update public.road_events set payload = '{"situationRecord": [{"abnormalTrafficType": [{"#text": "other"}]}, {"abnormalTrafficType": [{"#text": "stationaryTraffic"}]}]}'
  where publication_id = 'ev-w-jam'`)
	fams := onRoads(families(t, st, "roads"))
	q := roads.CorridorQuery{Road: "A101", Direction: roads.DirectionBoth, Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 100}
	read := func(at time.Time) roads.Page {
		t.Helper()
		p, err := st.SituationsOnRoad(bounded(t), q, fams, at)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	item := func(p roads.Page, id string) roads.Situation {
		t.Helper()
		i := slices.IndexFunc(p.Items, func(s roads.Situation) bool { return s.ID == fixtures.PlantedEvent(id) })
		if i < 0 {
			t.Fatalf("%s is not listed: %v", id, ids(p.Items))
		}
		return p.Items[i]
	}
	closure := func(p roads.Page) bool {
		return slices.ContainsFunc(p.Messages, func(m roads.Message) bool { return m.Headline == "Nachtsperrung" })
	}

	p := read(windowAt)
	if closure(p) {
		t.Error("a closure outside its window is a message")
	}
	if slices.Contains(ids(p.Items), fixtures.PlantedEvent("ev-w-night")) {
		t.Error("a closure outside its window is listed as in force")
	}
	day := q
	day.Horizon, day.From, day.Until, day.Ahead = 24*time.Hour, windowAt, windowAt.Add(24*time.Hour), true
	ahead, err := st.SituationsOnRoad(bounded(t), day, fams, windowAt)
	if err != nil {
		t.Fatal(err)
	}
	if s := item(ahead, "ev-w-night"); s.Kind != roads.KindClosure || !s.From.Equal(windowAt.Add(time.Hour)) {
		t.Errorf("the night closure is listed as %s from %s, want closure from its window's start", s.Kind, s.From)
	}
	if p.NextChange == nil || !p.NextChange.Equal(windowAt.Add(time.Hour)) {
		t.Errorf("next change %v, want the window's start", p.NextChange)
	}
	if s := item(p, "ev-w-works"); s.Kind != roads.KindRestriction {
		t.Errorf("abnormal traffic with no jam type is %s, want a restriction", s.Kind)
	}
	if s := item(p, "ev-w-jam"); s.Kind != roads.KindJam {
		t.Errorf("abnormal traffic with a jam type is %s, want a jam", s.Kind)
	}
	for _, c := range []struct {
		name string
		at   time.Time
		want bool
	}{
		{"the window's first instant", windowAt.Add(time.Hour), true},
		{"within the window", windowAt.Add(90 * time.Minute), true},
		{"a minute after the window", windowAt.Add(2*time.Hour + time.Minute), false},
	} {
		if got := closure(read(c.at)); got != c.want {
			t.Errorf("%s: the closure is a message %v, want %v", c.name, got, c.want)
		}
	}
	jams := func() (jam, restriction int) {
		t.Helper()
		read, err := st.National(bounded(t), "roads", fams.Roads, windowAt, time.Hour)
		rows := read.Rows
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			switch {
			case r.Section == "situations" && r.Key == string(roads.KindJam):
				jam += r.N
			case r.Section == "situations" && r.Key == string(roads.KindRestriction):
				restriction += r.N
			}
		}
		return jam, restriction
	}
	jam, restriction := jams()
	ctx := bounded(t)
	conn, err := pgx.Connect(ctx, pdb.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	if _, err := conn.Exec(ctx, `update public.road_events set payload = '{"situationRecord": [{"abnormalTrafficType": [{"#text": "queuingTraffic"}]}]}' where publication_id = 'ev-w-works'`); err != nil {
		t.Fatal(err)
	}
	if j, r := jams(); j != jam+1 || r != restriction-1 {
		t.Errorf("national jams %d and restrictions %d once the works state a jam type, want %d and %d", j, r, jam+1, restriction-1)
	}
}

// An Autobahn message that is not in force and states a start ahead is no
// entry of a list about now; a list that reaches its start shows it from that
// start, so a closure announced for a later night reads as planned. One in
// force keeps the start it was published with. The announced message is no lamp
// reason.
func TestAnAnnouncedAutobahnClosureIsShownFromItsStatedStart(t *testing.T) {
	st, _ := private(t, `insert into vf_seed.traffic_event (event_id, event_kind, road_ref, road_class, location, valid_from, headline, description, source_ref, origin_key, recorded_at, changed_at)
  select v.id, 'closure', 'A974', 'motorway', e.location, date_trunc('milliseconds', now()) - interval '2 hours', v.headline, v.description, 'autobahn', substr(v.id, 10),
         date_trunc('milliseconds', now()) - interval '1 minute', date_trunc('milliseconds', now()) - interval '1 minute'
  from vf_seed.traffic_event e,
    (values ('autobahn:ev-ann-planned', 'Geplant', E'Die Baustelle ist zu folgenden Zeiträumen gültig:\n03.12.99 20:00 bis zum 04.12.99 05:00 Uhr.'),
            ('autobahn:ev-ann-current', 'Jetzt', E'Die Baustelle ist zu folgenden Zeiträumen gültig:\n03.12.20 20:00 bis zum 04.12.99 05:00 Uhr.'))
    v(id, headline, description)
  where e.event_id = '`+fixtures.PlantedEvent("ev-u-kind")+`'`)
	p, err := st.SituationsOnRoad(bounded(t), roads.CorridorQuery{Road: "A974", Direction: roads.DirectionBoth, Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 100},
		roads.Families{Roads: []string{"autobahn"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(p.Items, func(s roads.Situation) bool { return s.ID == "autobahn:ev-ann-planned" }) {
		t.Error("the announced closure is listed now")
	}
	now := time.Now()
	ahead, err := st.SituationsOnRoad(bounded(t), roads.CorridorQuery{Road: "A974", Direction: roads.DirectionBoth,
		Filter: roads.Filter{MinSeverity: roads.SeverityInfo, From: now, Until: now.AddDate(80, 0, 0)}, Limit: 100}, roads.Families{Roads: []string{"autobahn"}}, now)
	if err != nil {
		t.Fatal(err)
	}
	from := map[string]time.Time{}
	for _, s := range ahead.Items {
		from[s.ID] = s.From
	}
	berlin, _ := time.LoadLocation("Europe/Berlin")
	if want := time.Date(2099, 12, 3, 20, 0, 0, 0, berlin); !from["autobahn:ev-ann-planned"].Equal(want) {
		t.Errorf("the announced closure is shown from %s, want %s", from["autobahn:ev-ann-planned"], want)
	}
	if got, ok := from["autobahn:ev-ann-current"]; !ok || !got.Before(time.Now()) {
		t.Errorf("the closure in force is shown from %s (listed %v), want its published start", got, ok)
	}
	if slices.ContainsFunc(p.Messages, func(m roads.Message) bool { return m.Headline == "Geplant" }) {
		t.Error("the announced closure is a lamp message")
	}
	if !slices.ContainsFunc(p.Messages, func(m roads.Message) bool { return m.Headline == "Jetzt" }) {
		t.Error("the closure in force is no lamp message")
	}
}

// TestAJamIsAJamByItsType: the lamp's jams and the road status's location
// filter share one set of abnormal traffic types (jamTypes): stationary,
// queuing, slow and heavy traffic are jams, any other type and a message
// with none are not.
func TestAJamIsAJamByItsType(t *testing.T) {
	for typ, want := range map[string]bool{
		"stationaryTraffic": true, "queuingTraffic": true, "slowTraffic": true, "heavyTraffic": true,
		"unspecifiedAbnormalTraffic": false, "stationaryTrafficAhead": false, "": false,
	} {
		payload := `{"situationRecord": [{"abnormalTrafficType": [{"#text": "` + typ + `"}]}]}`
		if typ == "" {
			payload = `{"situationRecord": [{"roadMaintenanceType": [{"#text": "roadworks"}]}]}`
		}
		var got bool
		owner(t, fmt.Sprintf(`select %s from (select '%s'::jsonb payload) e`, store.JamShaped, payload), &got)
		if got != want {
			t.Errorf("%q: a jam %v, want %v", typ, got, want)
		}
	}
}
