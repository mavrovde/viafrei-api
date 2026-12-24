//go:build integration

package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// motorwaySeed is a motorway of the road operator's three sweeps (a jam
// growing over them), a works published as two sections, an announced
// closure, two measured sites (one per lane), a plan works in force and five
// weeks of the jam's history.
var motorwaySeed = []string{
	`select vf_test.ensure_day('public.autobahn_events', now()), vf_test.ensure_day('public.autobahn_events', now() - interval '25 minutes')`,
	`insert into public.autobahn_roads (road) values ('A99') on conflict do nothing`,
	`insert into public.autobahn_events (observed_at, road, kind, ext_id, title, subtitle, abnormal_traffic_type, delay_s, geom, extent, raw, raw_hash, source)
	 select now() - make_interval(mins => m), 'A99', 'warning', 'j1.de1', 'A99 | AS Musterau - AS Testheim', 'München -> Salzburg', 'STATIONARY_TRAFFIC', 1200 + 600 * (20 - m) / 10,
	        'SRID=4326;POINT(11.6 48.1)'::geography, '48.1,11.6,' || (48.1 + 0.01 * (30 - m)) || ',11.6',
	        jsonb_build_object('description', jsonb_build_array('Stau', 'zwischen AS Musterau und AS Testheim', '', 'Ereignismeldung:', '- Unfall', '- Durchschnittsgeschwindigkeit 10 km/h'),
	                           'routeRecommendation', jsonb_build_array('U1 ab AS Musterau'), 'isBlocked', 'false',
	                           'startTimestamp', to_char((now() - interval '1 hour') at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"')),
	        decode(md5('j1' || m), 'hex'), 'autobahn'
	   from unnest(array[20, 10, 1]) m
	 union all
	 select now() - interval '1 minute', 'A99', k, x, t, 'München -> Salzburg', null, null, 'SRID=4326;POINT(11.7 48.2)'::geography, '48.2,11.7,48.21,11.7',
	        jsonb_build_object('description', d, 'isBlocked', b, 'startTimestamp', to_char(s at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"')),
	        decode(md5(x), 'hex'), 'autobahn'
	   from (values ('roadworks', 'r1.de1', 'A99 | Baustelle', jsonb_build_array('Beginn: 01.11.26 um 08:00 Uhr', 'Ende: 30.12.26 um 18:00 Uhr', '(Ende der Gesamtmaßnahme: 31.12.27)'), 'false', now() - interval '3 days'),
	                ('roadworks', 'r1.de2', 'A99 | Baustelle', jsonb_build_array('Beginn: 01.11.26 um 08:00 Uhr', 'Ende: 30.12.26 um 18:00 Uhr', '(Ende der Gesamtmaßnahme: 31.12.27)'), 'false', now() - interval '3 days'),
	                ('closure', 'c1', 'A99 | Vollsperrung', jsonb_build_array('Vollsperrung'), 'true', now() + interval '2 days')) v(k, x, t, d, b, s)`,
	`insert into public.autobahn_jam_hours (hour_start, road, jam_titles, jam_subtitles)
	 select ((date_trunc('hour', now() at time zone 'Europe/Berlin') - make_interval(days => 7 * g)) at time zone 'Europe/Berlin') + make_interval(hours => h), 'A99',
	        case when h = 0 then array['A99 | AS Musterau - AS Testheim'] else array[]::text[] end, case when h = 0 then array['München -> Salzburg'] else array[]::text[] end
	   from generate_series(1, 6) g, generate_series(-1, 1) h`,
	`insert into public.los_sites (site_id, carriageway, geom, road, first_seen_at, last_seen_at, source_feed, source_publisher)
	 values ('s1', 'hfb', 'SRID=4326;POINT(11.6 48.1)', 'A99', now(), now(), 'los_nrw_sites', 'p'), ('mq.s2', 'hfb', 'SRID=4326;POINT(11.7 48.2)', 'A99', now(), now(), 'los_nrw_sites', 'p')`,
	`insert into public.los_state (site_id, status, measured_at, status_since, last_seen_at, source_feed, source_publisher)
	 values ('s1', 'congested', now() - interval '2 minutes', now(), now(), 'los_nrw', 'p')`,
	`insert into public.los_lane_sites (lane_id, site_id, lane, first_seen_at, last_seen_at, source_feed, source_publisher)
	 values ('fs.s2_1', 'mq.s2', 1, now(), now(), 'los_nrw_lane_sites', 'p')`,
	`insert into public.los_lane_state (lane_id, site_id, status, measured_at, status_since, last_seen_at, source_feed, source_publisher)
	 values ('fs.s2_1', 'mq.s2', 'impossible', now() - interval '1 minute', now(), now(), 'los_nrw_lanes', 'p')`,
	`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, name, road_number, geom)
	 values (58, 1, 990001, '1.0', 'P', 1, 1, 'Musterau', 'A99', 'SRID=4326;POINT(11.61 48.1)'), (58, 1, 990002, '1.0', 'P', 1, 1, 'Testheim', 'A99', 'SRID=4326;POINT(11.71 48.2)')`,
	// Rows the platform's live views drop, so a read that loses their
	// filters lists them: a closed site, a site on a slip road, a
	// confidential reading, a location of another table and a deleted plan.
	`insert into public.los_sites (site_id, carriageway, geom, road, first_seen_at, last_seen_at, source_feed, source_publisher, closed_at, confidentiality)
	 values ('x1', 'hfb', 'SRID=4326;POINT(11.62 48.1)', 'A99', now(), now(), 'los_nrw_sites', 'p', now() - interval '1 hour', null),
	        ('x2', 'exit', 'SRID=4326;POINT(11.63 48.1)', 'A99', now(), now(), 'los_nrw_sites', 'p', null, null),
	        ('x3', 'hfb', 'SRID=4326;POINT(11.64 48.1)', 'A99', now(), now(), 'los_nrw_sites', 'p', null, 'restricted')`,
	`insert into public.los_state (site_id, status, measured_at, status_since, last_seen_at, source_feed, source_publisher)
	 select x, 'congested', now() - interval '2 minutes', now(), now(), 'los_nrw', 'p' from unnest(array['x1', 'x2', 'x3']) x`,
	`insert into public.los_lane_sites (lane_id, site_id, lane, first_seen_at, last_seen_at, source_feed, source_publisher, closed_at)
	 values ('fs.s2_9', 'mq.s2', 9, now(), now(), 'los_nrw_lane_sites', 'p', now() - interval '1 hour')`,
	`insert into public.los_lane_state (lane_id, site_id, status, measured_at, status_since, last_seen_at, source_feed, source_publisher)
	 values ('fs.s2_9', 'mq.s2', 'impossible', now() - interval '1 minute', now(), now(), 'los_nrw_lanes', 'p')`,
	`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, name, road_number, geom)
	 values (59, 1, 990003, '1.0', 'P', 1, 1, 'Elsewhere', 'A99', 'SRID=4326;POINT(11.62 48.1)')`,
	`insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, overall_start, overall_end, source_feed, first_seen_at, updated_at, deleted_at)
	 values ('roadworks_akd', 's', 'p9', 1, '{"situationRecord": [{}]}', 'MaintenanceWorks', 'A99', now() - interval '1 hour', now() + interval '1 hour', 'roadworks_akd', now(), now(), now())`,
	`insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, overall_start, overall_end, source_feed, first_seen_at, updated_at)
	 values ('roadworks_akd', 's', 'p1', 1, '{"situationRecord": [{"cause": [{"causeDescription": [{"values": [{"value": [{"#text": "Mäharbeiten"}]}]}]}]}]}', 'MaintenanceWorks', 'A99',
	         now() - interval '1 hour', now() + interval '1 hour', 'roadworks_akd', now(), now())`,
}

func TestMotorwayReadsTheToolsStatements(t *testing.T) {
	st, _ := private(t, motorwaySeed...)
	now := time.Now()
	q, ok := roads.MotorwayQueryOf("A99", 10, now, append(every(t), "autobahn", "roadworks_akd", "los_nrw", "los_nrw_sites", "los_nrw_lanes", "los_nrw_lane_sites"))
	if !ok || len(q.Lanes) != 2 {
		t.Fatalf("query %+v %v", q, ok)
	}
	r, err := st.Motorway(bounded(t), q)
	if err != nil || r.Tick.IsZero() {
		t.Fatalf("%+v %v", r, err)
	}
	k := roads.CountsOf(r.Counts)
	if k.Jams != 1 || k.Warnings != 1 || k.Roadworks != 1 || k.AnnouncedClosures != 1 || k.AnnouncedFrom == nil {
		t.Errorf("counts %+v from %+v", k, r.Counts)
	}
	if len(r.Events) != 2 || !r.Events[0].IsJam() || r.Events[1].Segments != 2 || len(r.Lamp) != 2 {
		t.Fatalf("events %+v", r.Events)
	}
	if m := r.Measured; m == nil || m.Sites != 2 || m.Slow != 1 || m.Standstill != 1 || m.LaneSites != 1 || !slices.Equal(m.Families, []string{"los_nrw", "los_nrw_lane_sites", "los_nrw_lanes", "los_nrw_sites"}) || !slices.Equal(m.SlowNear, []string{"Testheim", "Musterau"}) {
		t.Errorf("measured %+v", r.Measured)
	}
	if len(r.Plans) != 1 || *r.Plans[0].Cause != "Mäharbeiten" {
		t.Errorf("plans %+v", r.Plans)
	}
	if len(r.JamTicks) != 3 || !r.HistoryReady || len(r.JamUsual) != 1 || r.JamUsual[0].WeeksObserved != 6 || r.JamUsual[0].WeeksWithJam != 6 {
		t.Errorf("jam %+v %v %+v", r.JamTicks, r.HistoryReady, r.JamUsual)
	}
	a := roads.MotorwayAnswerOf(r, 3, now)
	j := a.Entries[0].Jam
	if j == nil || j.Trend == nil || j.Trend.Direction != "growing" || j.Usual == nil || j.Usual.Verdict != "usual" || j.End == nil || *j.End.Place != "AS Musterau" ||
		!slices.Equal(j.Causes, []string{"Unfall"}) || !slices.Equal(j.Detours, []string{"U1 ab AS Musterau"}) {
		t.Errorf("jam detail %+v", j)
	}
	if p := a.Entries[1].Phase; p.Start == nil || p.End == nil || p.MeasureEnd == nil {
		t.Errorf("phase %+v", p)
	}
	// Without the measured state, the lanes, or a plan the key may read;
	// and a road with no sweep.
	q.Lanes, q.Plans, q.Limit = nil, nil, 1
	if r, err = st.Motorway(bounded(t), q); err != nil || r.Measured == nil || r.Measured.Sites != 1 || r.Plans != nil || len(r.Events) != 1 {
		t.Errorf("no lanes: %+v %v", r, err)
	}
	q.Measured = nil
	if r, err = st.Motorway(bounded(t), q); err != nil || r.Measured != nil {
		t.Errorf("no measured: %+v %v", r.Measured, err)
	}
	q.Road = "A98"
	if r, err = st.Motorway(bounded(t), q); err != nil || !r.Tick.IsZero() {
		t.Errorf("no sweep: %+v %v", r, err)
	}
}

// Every statement's fault fails the read. The sweep reads the seed's first
// rows only, a sweep, its jam and the jam history: each of the read's
// statements is sent all the same (the measured state and the plans are
// asked whatever they hold), and each fault replans the statements before
// it on a new connection, so the full seed's other rows and the reads
// before the sweep only added to the time (TST-012).
func TestMotorwayFailsOnEachStatement(t *testing.T) {
	_, pdb := private(t, motorwaySeed[:4]...)
	q, _ := roads.MotorwayQueryOf("A99", 10, time.Now(), append(every(t), "autobahn", "roadworks_akd", "los_nrw", "los_nrw_sites", "los_nrw_lanes", "los_nrw_lane_sites"))
	q.Measured, q.Lanes = []string{"los_nrw", "los_nrw_sites"}, []string{"los_nrw_lanes", "los_nrw_lane_sites"}
	q.Plans = []string{"roadworks_akd"}
	fst, f := faultyOn(t, pdb.ReaderURL)
	failEach(t, fst, f, "Motorway", func(ctx context.Context, s *store.Store) error { _, err := s.Motorway(ctx, q); return err })
}

// A motorway whose jam history is younger than the minimum is not asked its
// usual; nor is a road without a listed jam asked its sweeps.
func TestMotorwayYoungHistory(t *testing.T) {
	st, _ := private(t, append(slices.Clone(motorwaySeed[:3]), `delete from public.autobahn_events where kind = 'warning'`)...)
	now := time.Now()
	q, _ := roads.MotorwayQueryOf("A99", 10, now, []string{"autobahn"})
	r, err := st.Motorway(bounded(t), q)
	if err != nil || len(r.Events) != 1 || r.JamTicks != nil {
		t.Fatalf("%+v %v", r, err)
	}
	st, _ = private(t, motorwaySeed[:3]...)
	if r, err = st.Motorway(bounded(t), q); err != nil || r.HistoryReady || r.JamUsual != nil || len(r.JamTicks) != 3 {
		t.Errorf("%+v %v", r, err)
	}
	// The oldest hour is kept: a second read asks no history.
	if r, err = st.Motorway(bounded(t), q); err != nil || r.HistoryReady {
		t.Errorf("kept: %+v %v", r, err)
	}
}

// TestAMotorwayKeepsTheJamHistoryForItsSetting: the jam history's oldest
// hour is kept for db.jam_history_ttl. At five minutes a read four minutes
// on asks it no more, a read six minutes on asks it again (at the default
// hour it would not).
func TestAMotorwayKeepsTheJamHistoryForItsSetting(t *testing.T) {
	_, pdb := private(t, motorwaySeed[:3]...)
	st, f := faultyOn(t, pdb.ReaderURL, "VFAPI_DB_JAM_HISTORY_TTL=5m")
	if st.JamHistoryTTL() != 5*time.Minute {
		t.Fatalf("the store keeps the jam history %v", st.JamHistoryTTL())
	}
	now := time.Now()
	f.armNamedAt("api_motorway_jam_history", 0)
	for i, on := range []time.Duration{0, 4 * time.Minute, 6 * time.Minute} {
		q, _ := roads.MotorwayQueryOf("A99", 10, now.Add(on), []string{"autobahn"})
		if r, err := st.Motorway(bounded(t), q); err != nil || len(r.JamTicks) == 0 {
			t.Fatalf("read %d: %+v %v", i, r, err)
		}
	}
	if n := f.runsOf(); n != 2 {
		t.Fatalf("%d jam history reads over six minutes at a five-minute bound, want 2", n)
	}
}
