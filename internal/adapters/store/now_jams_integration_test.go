//go:build integration

package store_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
)

// jamPayload is a police message's record: a jam of kind, active by the
// publisher's own status, in the words text.
func jamPayload(kind, status, text string) string {
	return `jsonb_build_object('situationVersionTime', jsonb_build_object('#text', (now() - interval '5 minutes')::text),
	  'situationRecord', jsonb_build_array(jsonb_build_object(
	    'abnormalTrafficType', jsonb_build_array(jsonb_build_object('#text', '` + kind + `')),
	    'validity', jsonb_build_array(jsonb_build_object('validityStatus', jsonb_build_array(jsonb_build_object('#text', '` + status + `')))),
	    'generalPublicComment', jsonb_build_object('comment', jsonb_build_object('values', jsonb_build_object('value', jsonb_build_object('#text', '` + text + `')))))))`
}

// policeJam is the nationwide relay's message id at lon near Berlin.
func policeJam(id, lon, payload string) string {
	return `insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, geom,
	    overall_start, overall_end, source_feed, feed_ts, first_seen_at, updated_at, last_seen_at)
	  values ('nms_events', 'nms', '` + id + `', 1, ` + payload + `, 'AbnormalTraffic', 'A100',
	    st_setsrid(st_makepoint(` + lon + `, 52.51767), 4326), now() - interval '1 hour', null, 'nms_events', now(), now(), now(), now())`
}

// nowJamsSeed are the police and road operator jams TestNowReadsTheJamsAroundTheCities plants.
var nowJamsSeed = []string{
	`insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s)
	 select 'nms_events', 'p', 'nms_events', (select licence_id from public.feed_catalog limit 1), 300
	 on conflict (feed_key) do update set cadence_s = 300, closed_at = null`,
	`insert into control.feed_state (ledger, key, last_success_at, last_changed_at, updated_at) values ('feed', 'nms_events', now(), now(), now())
	 on conflict (ledger, key) do update set last_success_at = excluded.last_success_at`,
	`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom)
	 values ('city', 'Testberlin', 'testberlin', 'bkg_gvisys', 'p-11000000', '11000000', vf_test.point(null))`,
	policeJam("j1", "13.41", jamPayload("queuingTraffic", "active", "A100 Stadtring Richtung Wedding, 2 km Stau")),
	policeJam("j2", "13.42", jamPayload("queuingTraffic", "suspended", "A100 Stau")),
	policeJam("j3", "13.43", jamPayload("queuingTraffic", "active", "A100 Verkehr wieder frei")),
	policeJam("j4", "14.2", jamPayload("queuingTraffic", "active", "A10 Stau")),
	`insert into public.autobahn_events (observed_at, road, kind, ext_id, title, subtitle, geom, source, abnormal_traffic_type, delay_s)
	 values (now() - interval '1 minute', 'A100', 'warning', 'w1', 'A100 | Dreieck Musterpark - Musterdamm', 'Nord -> Süd',
	         st_setsrid(st_makepoint(13.3, 52.51), 4326)::geography, 'autobahn', 'QUEUING_TRAFFIC', 600),
	        (now() - interval '1 minute', 'A100', 'closure', 'c1', 'A100 | Musterdamm', 'Nord -> Süd',
	         st_setsrid(st_makepoint(13.31, 52.51), 4326)::geography, 'autobahn', null, null)`,
}

// TestNowReadsTheJamsAroundTheCities: the relay checked now answers as
// current; its active jam within the radius counts under Berlin with its
// words, a jam not active, an all-clear in its own words and one farther
// do not; every other city is one row without a message, Berlin's named
// by its gazetteer place. The road operator's jam warning of the newest
// sweep counts under Berlin, a closure does not.
func TestNowReadsTheJamsAroundTheCities(t *testing.T) {
	st, _ := private(t, nowJamsSeed...)
	ctx := access.WithAudience(bounded(t), access.AudienceOwn)
	rows, err := st.NowJamsPolice(ctx, []string{"nms_events"}, []string{"bkg_gvisys"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 10 || !slices.Contains(rows[0].CurrentFeeds, "nms_events") || rows[0].CheckedAt == nil || rows[0].PlaceID == nil {
		t.Fatalf("%+v", rows)
	}
	b := rows[0]
	if b.City != 1 || b.Family == nil || b.ID != "j1" || b.Total != 1 || b.Text == nil || *b.Text != "A100 Stadtring Richtung Wedding, 2 km Stau" ||
		b.JamType == nil || *b.JamType != "queuingTraffic" || b.DistanceM < 100 || b.DistanceM > 1000 {
		t.Errorf("berlin %+v", b)
	}
	for _, r := range rows[1:] {
		if r.Family != nil || r.City == 1 {
			t.Errorf("another city %+v", r)
		}
	}
	mw, err := st.NowJamsMotorway(ctx, []string{"autobahn"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range mw {
		if r.Family != nil {
			ids = append(ids, r.ID)
			if r.City != 1 || r.Road != "A100" || r.DelayS == nil || *r.DelayS != 600 || r.Total != 1 {
				t.Errorf("warning %+v", r)
			}
		}
	}
	if len(mw) != 10 || !slices.Equal(ids, []string{"w1"}) {
		t.Errorf("warnings %v of %+v", ids, mw)
	}
}

// TestJamsKeepTheSourceRules: the relay's, the road operator's and the
// gazetteer's families each answer the jams tile while their source rule
// gives them to the key: an own-audience family to its own audience only,
// a withheld one to nobody; the gazetteer withheld alone leaves the jams
// counted and names no place.
func TestJamsKeepTheSourceRules(t *testing.T) {
	st, cp := private(t,
		`insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s)
		 select 'nms_events', 'p', 'nms_events', (select licence_id from public.feed_catalog limit 1), 300
		 on conflict (feed_key) do update set cadence_s = 300, closed_at = null`,
		`insert into control.feed_state (ledger, key, last_success_at, last_changed_at, updated_at) values ('feed', 'nms_events', now(), now(), now())
		 on conflict (ledger, key) do update set last_success_at = excluded.last_success_at`,
		`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom)
		 values ('city', 'Testberlin', 'testberlin', 'bkg_gvisys', 'p-11000000', '11000000', vf_test.point(null))`,
		policeJam("j1", "13.41", jamPayload("queuingTraffic", "active", "A100 2 km Stau")),
		`insert into public.autobahn_events (observed_at, road, kind, ext_id, title, subtitle, geom, source, abnormal_traffic_type, delay_s)
		 values (now() - interval '1 minute', 'A100', 'warning', 'w1', 'A100 | Dreieck Musterpark - Musterdamm', 'Nord -> Süd',
		         st_setsrid(st_makepoint(13.3, 52.51), 4326)::geography, 'autobahn', 'QUEUING_TRAFFIC', 600)`)
	at := time.Now()
	type seen struct {
		current, jam, place, warning bool
	}
	read := func(aud access.Audience) seen {
		t.Helper()
		ctx := access.WithAudience(bounded(t), aud)
		rows, err := st.NowJamsPolice(ctx, []string{"nms_events"}, []string{"bkg_gvisys"}, at)
		if err != nil || len(rows) != 10 {
			t.Fatalf("%+v %v", rows, err)
		}
		mw, err := st.NowJamsMotorway(ctx, []string{"autobahn"}, at)
		if err != nil {
			t.Fatal(err)
		}
		return seen{current: slices.Contains(rows[0].CurrentFeeds, "nms_events"), jam: rows[0].Family != nil, place: rows[0].PlaceID != nil,
			warning: slices.ContainsFunc(mw, func(r now.MotorwayJamRow) bool { return r.Family != nil })}
	}
	all, none := seen{true, true, true, true}, seen{}
	if got := read(access.AudiencePublic); got != all {
		t.Fatalf("before any rule %+v", got)
	}
	if rows, err := st.NowJamsPolice(access.WithAudience(bounded(t), access.AudienceOwn), []string{"nms_events"}, nil, at); err != nil || rows[0].PlaceID != nil {
		t.Errorf("a place without the gazetteer asked %+v %v", rows, err)
	}
	plantRule(t, cp, -2, "^bkg_gvisys$", "public", "withhold")
	if got := read(access.AudienceOwn); got != (seen{true, true, false, true}) {
		t.Errorf("the gazetteer withheld %+v", got)
	}
	plantRule(t, cp, -3, "^(nms_events|autobahn|bkg_gvisys)$", "own", "open")
	if got := read(access.AudiencePublic); got != none {
		t.Errorf("own-audience families read by the public %+v", got)
	}
	if got := read(access.AudienceOwn); got != all {
		t.Errorf("own-audience families read by their audience %+v", got)
	}
	plantRule(t, cp, -4, "^(nms_events|autobahn|bkg_gvisys)$", "public", "withhold")
	if got := read(access.AudienceOwn); got != none {
		t.Errorf("withheld families %+v", got)
	}
}
