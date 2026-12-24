//go:build integration

package store_test

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// roadStatusSeed is the motorway's sweep and live entries, a plan works in
// force with its source's last good run, a message closing the road, and
// two strategy sources: one checked now with a switched detour, one
// checked a day ago.
var roadStatusSeed = append(slices.Clone(motorwaySeed[:3]),
	`insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, overall_start, overall_end, source_feed, first_seen_at, updated_at, last_seen_at)
	 values ('roadworks_bast', 's', 'b1', 1, '{"situationRecord": [{}]}', 'MaintenanceWorks', 'A99', now() - interval '1 day', now() + interval '1 day', 'roadworks_bast', now(), now(), now() - interval '1 hour'),
	        ('nms_events', 's', 'n1', 1, '{"situationRecord": [{}]}', 'roadClosed', 'A99', now() - interval '1 hour', now() + interval '1 hour', 'nms_events', now(), now(), now() - interval '5 minutes'),
	        ('routing_bab', 'r', 'g1', 1, '{"situationRecord": [{"cause": [{"causeDescription": [{"values": [{"value": [{"#text": "Unfall", "@lang": "de"}]}]}]}], "alternativeRoute": [{"roadNumber": {"#text": "A92"}}]}]}',
	         'reroutingManagement', 'A99', now() - interval '1 hour', now() + interval '1 hour', 'routing_bab', now(), now(), now())`,
	// Deleted entries, a works plan and a detour, the platform's live
	// events view drops, so a read that loses its filter counts them.
	`insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, overall_start, overall_end, source_feed, first_seen_at, updated_at, last_seen_at, deleted_at)
	 values ('roadworks_bast', 's', 'b9', 1, '{"situationRecord": [{}]}', 'MaintenanceWorks', 'A99', now() - interval '1 day', now() + interval '1 day', 'roadworks_bast', now(), now(), now() - interval '1 hour', now() - interval '1 minute'),
	        ('routing_bab', 'r', 'g9', 1, '{"situationRecord": [{"alternativeRoute": [{"roadNumber": {"#text": "A93"}}]}]}',
	         'reroutingManagement', 'A99', now() - interval '1 hour', now() + interval '1 hour', 'routing_bab', now(), now(), now(), now() - interval '1 minute')`,
	`insert into public.feed_runs (feed_key, started_at, finished_at, status) values ('roadworks_bast', now() - interval '2 minutes', now() - interval '1 minute', 'ok')`,
	`insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s) select k, 'p', k, (select licence_id from public.feed_catalog limit 1), 300 from unnest(array['routing_bab', 'routing_dvl_ni']) k on conflict (feed_key) do update set cadence_s = 300, closed_at = null`,
	`insert into control.feed_state (ledger, key, updated_at, last_success_at) values ('feed', 'routing_bab', now(), now()), ('feed', 'routing_dvl_ni', now(), now() - interval '1 day')
	 on conflict (ledger, key) do update set last_success_at = excluded.last_success_at`,
)

// roadStatusSecondsSeed adds, beside roadStatusSeed, a second works of the
// operator's newest sweep and a second plan works in force: two rows in a
// class, which a limit of 1 cuts.
var roadStatusSecondsSeed = []string{
	`insert into public.autobahn_events (observed_at, road, kind, ext_id, title, subtitle, abnormal_traffic_type, delay_s, geom, extent, raw, raw_hash, source)
	 select max(observed_at), 'A99', 'roadworks', 'r2.de1', 'A99 | Baustelle Nord', 'München -> Salzburg', null, null, 'SRID=4326;POINT(11.9 48.4)'::geography, '48.4,11.9,48.41,11.9',
	        jsonb_build_object('description', jsonb_build_array('Baustelle'), 'isBlocked', 'false'), decode(md5('r2'), 'hex'), 'autobahn'
	   from public.autobahn_events where road = 'A99'`,
	`insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, overall_start, overall_end, source_feed, first_seen_at, updated_at, last_seen_at)
	 values ('roadworks_bast', 's', 'b2', 1, '{"situationRecord": [{}]}', 'MaintenanceWorks', 'A99', now() - interval '2 days', now() + interval '1 day', 'roadworks_bast', now(), now(), now() - interval '1 hour')`,
}

func TestRoadStatusReadsTheToolsStatements(t *testing.T) {
	st, pdb := private(t, roadStatusSeed...)
	now := time.Now()
	q, ok := roads.RoadStatusQueryOf("A99", roads.ClassMotorway, 10, now, time.Time{}, append(every(t), "autobahn", "roadworks_bast", "nms_events", "routing_bab", "routing_dvl_ni"))
	if !ok {
		t.Fatalf("query %+v", q)
	}
	r, err := st.RoadStatus(bounded(t), q)
	if err != nil || r.Tick.IsZero() {
		t.Fatalf("%+v %v", r, err)
	}
	if len(r.Live) != 2 || r.Live[0].Total != 2 || r.Live[1].Segments != 2 || len(r.Planned) != 2 || r.Checked["roadworks_bast"].IsZero() {
		t.Errorf("read live %+v planned %+v checked %v", r.Live, r.Planned, r.Checked)
	}
	if len(r.StrategiesStale) != 1 || r.StrategiesStale[0].Family != "routing_dvl_ni" || len(r.Strategies) != 1 {
		t.Errorf("strategies %+v stale %+v", r.Strategies, r.StrategiesStale)
	}
	a := roads.RoadStatusAnswerOf(q, r)
	if a.Counts.Total != 4 || a.Counts.Closed != 2 || a.Counts.Current != 1 || len(a.Strategies) != 1 || a.Strategies[0].Kind != "detour" || a.Strategies[0].Via == nil || *a.Strategies[0].Via != "A92" {
		t.Errorf("answer %+v %+v", a.Counts, a.Strategies)
	}
	// Every statement's fault fails the read.
	fst, f := faultyOn(t, pdb.ReaderURL)
	failEach(t, fst, f, "RoadStatus", func(ctx context.Context, s *store.Store) error { _, err := s.RoadStatus(ctx, q); return err })
	// No sweep, no listed row, no current strategy source; no strategies off a motorway.
	q.Road, q.Strategies = "A98", []string{"routing_dvl_ni"}
	if r, err = st.RoadStatus(bounded(t), q); err != nil || !r.Tick.IsZero() || r.Live != nil || len(r.Planned) != 0 || r.Strategies != nil || len(r.StrategiesStale) != 1 {
		t.Errorf("no sweep: %+v %v", r, err)
	}
	q.Strategies, q.Open = nil, []string{"roadworks_bast"}
	if r, err = st.RoadStatus(bounded(t), q); err != nil || r.StrategiesStale != nil {
		t.Errorf("no strategies: %+v %v", r, err)
	}
}

// TestARoadStatusRowNamesWhoseCopyItStandsFor: a source folded into the
// relay's or the national plan's row, by the same id or by the location
// register's node, is named by that row alone,
// which shows its own words and none of the copy's; a row nobody copies names none.
func TestARoadStatusRowNamesWhoseCopyItStandsFor(t *testing.T) {
	message := func(source, id string) string {
		return "('" + source + "', '" + source + "', '" + id + `', 1, '{"situationRecord": [{"generalPublicComment": [{"comment": [{"values": [{"value": [{"#text": "Wortlaut ` + id + `"}]}]}]}]}]}', 'roadClosed', 'A97', now() - interval '1 hour', now() + interval '1 hour', '` + source + `', now(), now(), now())`
	}
	st, _ := private(t, append(slices.Clone(roadStatusSeed),
		`insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, overall_start, overall_end, source_feed, first_seen_at, updated_at, last_seen_at) values `+
			strings.Join([]string{message("nms_events", "both"), message("traffic_hamburg", "both"), message("nms_events", "node"), message("traffic_hamburg", "node-own"), message("nms_events", "alone"), message("traffic_hamburg", "own"),
				message("roadworks_bast", "plan-14"), message("ald_14d", "ald-own"), message("roadworks_bast", "plan-akd"), message("roadworks_akd", "akd-own")}, ", "),
		`insert into public.road_event_twins (twin_id, origin_id, rule, score)
		 select (select id from public.road_events where publication_id = t), (select id from public.road_events where publication_id = o), 'asb_node', 3
		   from (values ('node-own', 'node'), ('ald-own', 'plan-14'), ('akd-own', 'plan-akd')) l(t, o)`)...)
	q, _ := roads.RoadStatusQueryOf("A97", roads.ClassMotorway, 10, time.Now(), time.Time{}, []string{"nms_events", "traffic_hamburg", "roadworks_bast", "ald_14d", "roadworks_akd"})
	// The source rules keep one of these sources to ViaFrei's own keys, and
	// the statement gives another key none of its rows (#560).
	r, err := st.RoadStatus(access.WithAudience(bounded(t), access.AudienceOwn), q)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, v := range r.Planned {
		got[*v.PublicationID] = v.CopiedBy
		if v.DetailText == nil || *v.DetailText != "Wortlaut "+*v.PublicationID {
			t.Errorf("%s shows the words %v", *v.PublicationID, v.DetailText)
		}
	}
	want := map[string][]string{"both": {"traffic_hamburg"}, "node": {"traffic_hamburg"}, "alone": nil, "own": nil, "plan-14": {"ald_14d"}, "plan-akd": {"roadworks_akd"}}
	if !maps.EqualFunc(got, want, slices.Equal) {
		t.Errorf("%v, want %v", got, want)
	}
}
