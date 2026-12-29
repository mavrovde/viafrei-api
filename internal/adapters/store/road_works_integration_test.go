//go:build integration

package store_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
)

// roadWorkSeed are city roadworks on L9921, B9922 and L9923 by a Gemeinde of
// the Land 01, and messages of two sources on the same roads.
var roadWorkSeed = append(roadPageSource("vfx_works", "now()"),
	`insert into public.gazetteer_places (source_id, external_id, kind, name, name_norm, admin_code, geom) values
  ('bkg_gvisys', 'vfx-1', 'city', 'Dorf', 'dorf', '01990021', 'SRID=4326;POINT(3.1 57.1)')`,
	`insert into public.opendata_roadworks (source_feed, source_publisher, site_id, kind, title, detail_text, place_text, props, geom, anchor, content_hash, first_seen_at, last_seen_at,
    road_number, starts_at, ends_at, closed_at, answerable, affects_traffic, closure, closure_starts_at, closure_ends_at)
  select v.source, 'Synthetic', v.id, v.kind, coalesce(v.title, 'Leitungsarbeiten'), v.detail, 'Hauptstraße', '{}', v.g, st_pointonsurface(v.g), md5(v.id), now() - interval '20 days', now(),
         v.road, now() + v.starts, now() + v.ends, v.closed, v.told, v.affects, v.closure, now() + v.c_from, now() + v.c_to
  from (values
    ('vfx_works', 'open',      'roadworks', null::text, 'Halbseitig, Bauherr: Erika Mustermann', 'L 9921', interval '-2 days', interval '2 days', null::timestamptz, true, true, false, null::interval, null::interval, 'SRID=4326;POINT(3.1 57.1)'::geometry),
    ('vfx_works', 'nodates',   'event',     null, null, 'L9921', null, null, null, true, true, true, null, null, 'SRID=4326;POINT(3.1 57.1)'),
    ('vfx_works', 'soon',      'message',   null, null, 'L9921', interval '3 days', interval '9 days', null, true, true, true, interval '3 days', interval '4 days', 'SRID=4326;POINT(3.1 57.1)'),
    ('vfx_works', 'notyet',    'roadworks', null, null, 'L9921', interval '-3 days', interval '9 days', null, true, true, true, interval '1 hour', interval '4 days', 'SRID=4326;POINT(3.1 57.1)'),
    ('vfx_works', 'reopened',  'roadworks', null, null, 'L9921', interval '-4 days', interval '9 days', null, true, true, true, interval '-4 days', interval '-1 days', 'SRID=4326;POINT(3.1 57.1)'),
    ('vfx_works', 'over',      'roadworks', null, null, 'L9921', interval '-5 days', interval '-1 days', null, true, true, false, null, null, 'SRID=4326;POINT(3.1 57.1)'),
    ('vfx_works', 'withdrawn', 'roadworks', null, null, 'L9921', interval '-5 days', null, now(), true, true, false, null, null, 'SRID=4326;POINT(3.1 57.1)'),
    ('vfx_works', 'withheld',  'roadworks', null, null, 'L9921', null, null, null, false, true, false, null, null, 'SRID=4326;POINT(3.1 57.1)'),
    ('vfx_works', 'beside',    'roadworks', null, null, 'L9921', null, null, null, true, false, false, null, null, 'SRID=4326;POINT(3.1 57.1)'),
    ('vfx_works', 'nowhere',   'roadworks', null, null, 'L9921', null, null, null, true, true, false, null, null, 'SRID=4326;POINT(1.1 55.1)'),
    ('vfx_other', 'other',     'roadworks', null, null, 'L9921', null, null, null, true, true, false, null, null, 'SRID=4326;POINT(3.1 57.1)'),
    ('vfx_works', 'beside-2',  'roadworks', null, null, 'L9923', null, null, null, true, false, false, null, null, 'SRID=4326;POINT(3.1 57.1)'),
    ('vfx_works', 'told',      'roadworks', 'Brückeninstandsetzung', null, 'B9922', interval '-2 days', interval '20 days', null, true, true, false, null, null, 'SRID=4326;LINESTRING(3.1 57.1, 3.11 57.1)'),
    ('vfx_works', 'untold',    'roadworks', 'Deckenerneuerung', null, 'B9922', interval '-2 days', interval '20 days', null, true, true, false, null, null, 'SRID=4326;POINT(3.1 57.1)'),
    ('vfx_works', 'afar',      'roadworks', 'Brückeninstandsetzung', null, 'B9922', interval '-2 days', interval '20 days', null, true, true, false, null, null, 'SRID=4326;POINT(3.2 57.1)')
  ) v(source, id, kind, title, detail, road, starts, ends, closed, told, affects, closure, c_from, c_to, g)`,
	roadWorkMessage("m1", "B 9922", "Brückeninstandsetzung an der Hauptstraße", "3.105 57.1005"),
	roadWorkMessage("m2", "B 9924", "Brückeninstandsetzung", "3.105 57.1005"),
)

// roadWorkMessage is a message of traffic_bw, a source for ViaFrei's own keys,
// on road at a point, over the days of the works on B9922.
func roadWorkMessage(id, road, words, point string) string {
	return typedWorkMessage(id, road, words, point, "constructionWorks", "now() + interval '20 days'")
}

// typedWorkMessage is roadWorkMessage of a record type, to an end (SQL).
func typedWorkMessage(id, road, words, point, eventType, end string) string {
	return roadPageEvent("traffic_bw", id, road, "'"+eventType+"'", `{"situationRecord": {"generalPublicComment": {"comment": {"values": {"value": {"#text": "`+words+`"}}}}}}`,
		"now() - interval '2 days'", end, "null", "'SRID=4326;POINT("+point+")'", "null", "null")
}

// The open roadworks on a road are read with their kind, words, dates, effect
// and Gemeinde: not one that is over, withdrawn, held back or beside the road,
// nor of a source not asked; a Land's road's in the Land of the Gemeinde
// nearest the work alone. A dated closure closes the road while it runs, or on
// the first day of a work to come. No name of a person is read.
func TestTheRoadworksOnARoadAreRead(t *testing.T) {
	st, pdb := private(t, roadWorkSeed...)
	at := time.Now()
	read := func(p catalogue.RoadPage, families ...string) []catalogue.RoadSituationRow {
		t.Helper()
		rows, err := st.RoadWorks(bounded(t), p, families, []string{"traffic_bw"}, at)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	rows := read(catalogue.RoadPage{Key: "L9921", Land: "01"}, "vfx_works")
	var got []string
	for _, r := range rows {
		got = append(got, fmt.Sprintf("%s %s closes=%t inForce=%t %s", r.PublicationID, r.WorkKind, r.Closes, r.InForce, r.Group(at)))
	}
	if want := []string{"soon other closes=true inForce=false soon", "open roadworks closes=false inForce=true now", "notyet roadworks closes=false inForce=true now",
		"reopened roadworks closes=false inForce=true now", "nodates restriction closes=true inForce=true now"}; !slices.Equal(got, want) {
		t.Fatalf("read\n%q\nwant\n%q", got, want)
	}
	if r := rows[1]; r.Family != "vfx_works" || r.SourceID != "vfx_works" || *r.PlaceText != "Hauptstraße" || *r.DetailText != "Leitungsarbeiten · Halbseitig" ||
		*r.GemAGS != "01990021" || *r.GemName != "Dorf" || *r.Lat != 57.1 || *r.Lon != 3.1 || r.Start == nil || r.End == nil || r.EventType != nil || r.Twin != nil {
		t.Errorf("the open one: %+v", r)
	}
	if rows := read(catalogue.RoadPage{Key: "L9921", Land: "12"}, "vfx_works"); len(rows) != 0 {
		t.Errorf("in another Land: %+v", rows)
	}
	if rows := read(catalogue.RoadPage{Key: "L9921", Land: "01"}, "another"); len(rows) != 0 {
		t.Errorf("of a source not asked: %+v", rows)
	}
	ownerExec(t, pdb, `update control.feed_state set last_success_at = now() - interval '1 day' where key = 'vfx_works'`)
	if rows := read(catalogue.RoadPage{Key: "L9921", Land: "01"}, "vfx_works"); len(rows) != 5 || rows[1].Fresh || rows[1].Group(at) != "" {
		t.Errorf("of a source not read in time: %+v", rows)
	}
}

// A message on the same road beside the work, over the same days and naming the
// same works, is the work's other telling: read for a key that may read the
// message alone. The same words farther off, or other words, are another work.
func TestAMessageThatTellsTheRoadworkIsRead(t *testing.T) {
	st, _ := private(t, roadWorkSeed...)
	for audience, want := range map[access.Audience][]string{access.AudienceOwn: {"told"}, access.AudiencePublic: nil} {
		rows, err := st.RoadWorks(access.WithAudience(bounded(t), audience), catalogue.RoadPage{Key: "B9922"}, []string{"vfx_works"}, []string{"traffic_bw"}, time.Now())
		if err != nil || len(rows) != 3 {
			t.Fatalf("%s: %d read, %v", audience, len(rows), err)
		}
		var told []string
		for _, r := range rows {
			if r.Twin != nil {
				told = append(told, r.PublicationID)
				if *r.Twin != (catalogue.RoadTwin{Family: "traffic_bw", PublicationID: "m1"}) {
					t.Errorf("%s: told by %+v", r.PublicationID, r.Twin)
				}
			}
		}
		if !slices.Equal(told, want) {
			t.Errorf("%s: told by a message %v, want %v", audience, told, want)
		}
	}
}

// sameWork is a city roadwork of the last two days and the next twenty, by its
// title and point; closed is when its source took it off (SQL). The dates are
// whole days, the same on every row, as a publisher writes them.
func sameWork(id, road, title, point, closed string) string {
	return `insert into public.opendata_roadworks (source_feed, source_publisher, site_id, kind, title, props, geom, anchor, content_hash, first_seen_at, last_seen_at, road_number, starts_at, ends_at, closed_at)
  values ('vfx_works', 'Synthetic', '` + id + `', 'roadworks', '` + title + `', '{}', 'SRID=4326;POINT(` + point + `)', 'SRID=4326;POINT(` + point + `)', md5('` + id + `'), now() - interval '20 days', now(), '` + road + `',
          date_trunc('day', now()) - interval '2 days', date_trunc('day', now()) + interval '20 days', ` + closed + `)`
}

// A message tells a road's work by the rule of a place's list: not one that is
// over, nor one of another kind than works, closures and restrictions, nor one
// two different works would have. A work its source draws twice at one spot is
// one, and has its message.
func TestAMessageTellsARoadworkByTheRuleOfAPlacesList(t *testing.T) {
	const at, title = "3.1 57.1", "Brückeninstandsetzung"
	st, _ := private(t, append(slices.Clone(roadWorkSeed),
		sameWork("a-over", "B9931", title, at, "null"), typedWorkMessage("a", "B9931", title, at, "constructionWorks", "now() - interval '1 day'"),
		sameWork("e-accident", "B9932", title, at, "null"), typedWorkMessage("e", "B9932", title, at, "accident", "now() + interval '20 days'"),
		sameWork("e-closure", "B9933", title, at, "null"), typedWorkMessage("ec", "B9933", title, at, "roadClosure", "now() + interval '20 days'"),
		sameWork("e-restriction", "B9934", title, at, "null"), typedWorkMessage("er", "B9934", title, at, "roadOrCarriagewayOrLaneManagement", "now() + interval '20 days'"),
		sameWork("d-one", "B9935", title, at, "null"), sameWork("d-two", "B9935", title+" Nord", at, "null"), roadWorkMessage("d", "B9935", title+" Nord", at),
		sameWork("s-one", "B9936", title, at, "null"), sameWork("s-two", "B9936", title, "3.1005 57.1", "null"), roadWorkMessage("s", "B9936", title, at),
	)...)
	for key, want := range map[string][]string{
		"B9931": {"a-over -"}, "B9932": {"e-accident -"}, "B9933": {"e-closure ec"}, "B9934": {"e-restriction er"},
		"B9935": {"d-one -", "d-two -"}, "B9936": {"s-one s"},
	} {
		rows, err := st.RoadWorks(access.WithAudience(bounded(t), access.AudienceOwn), catalogue.RoadPage{Key: key}, []string{"vfx_works"}, []string{"traffic_bw"}, time.Now())
		var got []string
		for _, r := range rows {
			twin := "-"
			if r.Twin != nil {
				twin = r.Twin.PublicationID
			}
			got = append(got, r.PublicationID+" "+twin)
		}
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %q %v, want %q", key, got, err, want)
		}
	}
}

// A road's list and its counts tell a work drawn twice once, by one rule: rows
// that agree in every word and date at one spot. Farther off, in other words,
// or taken off by the source while the other is open, each is its own.
func TestTheListAndTheCountsTellAWorkOnce(t *testing.T) {
	const at = "3.1 57.1"
	st, _ := private(t, append(slices.Clone(roadWorkSeed),
		sameWork("w-1", "B9941", "Deckenerneuerung", at, "null"), sameWork("w-2", "B9941", "Deckenerneuerung", "3.1016 57.1", "null"), sameWork("w-3", "B9941", "Deckenerneuerung", "3.1032 57.1", "null"),
		sameWork("w-far", "B9941", "Deckenerneuerung", "3.12 57.1", "null"), sameWork("w-other", "B9941", "Kanalbau", at, "null"), sameWork("w-gone", "B9941", "Deckenerneuerung", at, "now()"),
	)...)
	page := catalogue.RoadPage{Key: "B9941"}
	rows, err := st.RoadWorks(bounded(t), page, []string{"vfx_works"}, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range rows {
		got = append(got, r.PublicationID)
	}
	if want := []string{"w-1", "w-far", "w-other"}; !slices.Equal(got, want) {
		t.Errorf("listed %v, want %v", got, want)
	}
	// The three open ones, and the one taken off.
	counts, err := st.RoadWorkCounts(bounded(t), page, []string{"vfx_works"})
	if err != nil || len(counts) != 1 || counts[0].Total != 4 {
		t.Errorf("counted %+v %v, want 4", counts, err)
	}
}

// What is stored on a road counts every roadwork that affects traffic, open or
// ended, by source and kind; a road of one that does not is held and counts none.
func TestTheRoadworksOnARoadAreCounted(t *testing.T) {
	st, _ := private(t, roadWorkSeed...)
	count := func(key string) string {
		t.Helper()
		ms, err := st.RoadWorkCounts(bounded(t), catalogue.RoadPage{Key: key, Land: "01"}, []string{"vfx_works"})
		if err != nil {
			t.Fatal(err)
		}
		out := ""
		for _, m := range ms {
			out += fmt.Sprintf("%s %s %d %t;", m.Family, m.WorkKind, m.Total, m.First.Before(m.Last))
		}
		return out
	}
	if got, want := count("L9921"), "vfx_works other 1 true;vfx_works restriction 1 true;vfx_works roadworks 5 true;"; got != want {
		t.Errorf("counted %q, want %q", got, want)
	}
	if got := count("L9923"); got != "" {
		t.Errorf("one beside the road counts %q", got)
	}
	if held, _, err := st.RoadHeld(bounded(t), catalogue.RoadPage{Key: "L9923", Land: "01"}, nil, []string{"vfx_works"}); err != nil || !held {
		t.Errorf("its road: held %v, %v", held, err)
	}
}

// A road only a message of a source for ViaFrei's own keys names is held for
// those and unknown to every other: the answer tells nobody else of the message.
func TestARoadOnlyARestrictedMessageNamesIsNotTold(t *testing.T) {
	st, _ := private(t, roadWorkSeed...)
	for audience, want := range map[access.Audience]bool{access.AudienceOwn: true, access.AudiencePublic: false} {
		held, loaded, err := st.RoadHeld(access.WithAudience(bounded(t), audience), catalogue.RoadPage{Key: "B9924"}, []string{"traffic_bw"}, []string{"vfx_works"})
		if err != nil || !loaded || held != want {
			t.Errorf("%s: held %v loaded %v %v, want held %v", audience, held, loaded, err, want)
		}
	}
}
