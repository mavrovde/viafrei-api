//go:build integration

package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// coachAt is a point in the North Sea no fixture row is near.
var coachAt = geo.Point{Lat: 54.6, Lon: 4.6}

// coachNow is the instant the coach tests ask at: 23:30 UTC, so the window
// crosses a service day's end and a trip of the day before is past midnight.
var coachNow = time.Date(2026, 11, 10, 23, 30, 0, 0, time.UTC)

// coachSeed: a timetable in UTC of edition v1 with the stop ZOB at coachAt,
// a stop 1.1 km off, one 60 km off, and the trips' last stop. The trips from
// ZOB, by their departure:
//
//	late   22:50 of the 10th, predicted an hour later
//	gone   22:55 of the 10th, predicted at 22:56
//	t1     24:10 of the 10th (00:10 on the 11th), 5 minutes late by its trip
//	t2     01:00 on the 11th, cancelled
//	rail   01:10 on the 11th, a train, no prediction
//	skip   01:20 on the 11th, ZOB skipped, its prediction at another stop kept apart
//	noday  01:30, not running on the 11th
//	exit   01:40, at ZOB for alighting only
//	far    27:00 of the 10th + 24 h: 51:00 of the 9th (03:00 on the 11th)
//	next   06:00 on the 11th, past the window
//
// ends arrives at ZOB as its last stop at 00:20. An edition v0 holds t1 too,
// closed.
var coachSeed = []string{
	`insert into domains.transit_agencies_odbl (source_id, external_id, agency_name, agency_timezone, feed_version) values ('flix-agencies', 'ag', 'Reisebus', 'UTC', 'v1')`,
	`insert into domains.transit_stops_odbl (source_id, external_id, stop_name, geom, feed_version, closed_at)
	 select 'flix-stops', v.id, v.name, st_setsrid(st_makepoint(4.6, v.lat), 4326), v.ed, v.closed
	   from (values ('zob', 'ZOB', 54.6, 'v1', null::timestamptz), ('near', 'Nord', 54.61, 'v1', null), ('away', 'Fern', 55.2, 'v1', null), ('end', 'Kopenhagen', 55.7, 'v1', null),
	                ('zob', 'Alter ZOB', 54.6, 'v0', now())) v(id, name, lat, ed, closed)`,
	`insert into domains.transit_routes_odbl (source_id, external_id, agency_id, route_short_name, route_type, feed_version)
	 values ('flix-routes', 'bus', 'ag', 'Reisebus N05', 3, 'v1'), ('flix-routes', 'rail', 'ag', 'Reisezug X10', 2, 'v1')`,
	`insert into domains.transit_trips_odbl (source_id, external_id, route_id, service_id, feed_version)
	 select 'flix-trips', t, case when t = 'rail' then 'rail' else 'bus' end, case t when 'far' then 'nine' when 'noday' then 'never' when 'late' then 'ten' when 'gone' then 'ten' when 't1' then 'ten' when 'ends' then 'ten' else 'eleven' end, 'v1'
	   from unnest(array['late', 'gone', 't1', 't2', 'rail', 'skip', 'noday', 'exit', 'far', 'next', 'ends', 'north']) t`,
	`insert into domains.transit_service_dates_odbl (source_id, external_id, service_id, service_date, feed_version)
	 values ('flix-service-dates', 'nine', 'nine', '2026-11-09', 'v1'), ('flix-service-dates', 'ten', 'ten', '2026-11-10', 'v1'), ('flix-service-dates', 'eleven', 'eleven', '2026-11-11', 'v1')`,
	`insert into domains.transit_stop_times_odbl (source_id, external_id, trip_id, stop_sequence, stop_id, departure_s, arrival_s, pickup_type, feed_version)
	 select 'flix-stop-times', v.t || ':' || v.seq, v.t, v.seq, v.stop, v.s, v.s, v.pickup, 'v1'
	   from (values ('late', 2, 'zob', 82200, null::int), ('gone', 2, 'zob', 82500, null), ('t1', 2, 'zob', 87000, 0), ('t2', 2, 'zob', 3600, null), ('rail', 2, 'zob', 4200, null), ('skip', 2, 'zob', 4800, null),
	                ('noday', 2, 'zob', 5400, null), ('exit', 2, 'zob', 6000, 1), ('far', 2, 'zob', 183600, null), ('next', 2, 'zob', 21600, null), ('ends', 9, 'zob', 87600, null), ('north', 2, 'near', 3700, null),
	                ('late', 9, 'end', 99000, null), ('gone', 9, 'end', 99000, null), ('t1', 9, 'end', 99000, null), ('t1', 5, 'away', 90000, null), ('t2', 9, 'end', 9900, null), ('rail', 9, 'end', 9900, null), ('skip', 9, 'end', 9900, null),
	                ('noday', 9, 'end', 9900, null), ('exit', 9, 'end', 9900, null), ('far', 9, 'end', 199000, null), ('next', 9, 'end', 29900, null), ('ends', 1, 'away', 80000, null), ('north', 9, 'end', 9900, null)) v(t, seq, stop, s, pickup)`,
	`insert into domains.transit_trip_updates_odbl (source_id, external_id, entity_id, trip_id, start_date, trip_relationship, trip_delay_s, stop_sequence, stop_id, stop_relationship, departure_delay_s, departure_at, observed_at)
	 select 'flix-trip-updates', v.t || coalesce(v.stop, ''), v.t, v.t, v.day::date, v.rel, v.delay, v.seq, v.stop, v.srel, v.dep, v.at::timestamptz, '2026-11-10T23:20:00Z'
	   from (values ('late', '2026-11-10', 'SCHEDULED', null::int, 2, 'zob', 'SCHEDULED', 3600, null), ('gone', '2026-11-10', 'SCHEDULED', null, 2, 'zob', 'SCHEDULED', null, '2026-11-10T22:56:00Z'),
	                ('t1', '2026-11-10', 'SCHEDULED', 300, null, null, null, null, null), ('t2', '2026-11-11', 'CANCELED', null, null, null, null, null, null),
	                ('skip', '2026-11-11', 'SCHEDULED', null, 2, 'zob', 'SKIPPED', null, null), ('skip', '2026-11-11', 'SCHEDULED', null, 9, 'end', 'SCHEDULED', 60, null),
	                ('rail', '2026-11-10', 'SCHEDULED', 999, null, null, null, null, null)) v(t, day, rel, delay, seq, stop, srel, dep, at)`,
	`insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s) values ('flix-trip-updates', 'p', 'k', (select licence_id from public.feed_catalog limit 1), 60)
	   on conflict (feed_key) do update set cadence_s = 60, closed_at = null`,
	`insert into control.feed_state (ledger, key, updated_at, last_success_at) values ('feed', 'flix-trip-updates', now(), '2026-11-10T23:26:00Z')
	   on conflict (ledger, key) do update set last_success_at = excluded.last_success_at`,
}

var coachFamilies = []string{"flix-agencies", "flix-routes", "flix-service-dates", "flix-stop-times", "flix-stops", "flix-trip-updates", "flix-trips"}

// without is the coach families but one.
func without(family string) []string {
	return slices.DeleteFunc(slices.Clone(coachFamilies), func(f string) bool { return f == family })
}

func coachQuery() transit.CoachQuery {
	return transit.CoachQuery{At: coachAt, RadiusM: 5000, Limit: 20, Now: coachNow, Window: 6 * time.Hour, Late: 3 * time.Hour, RealtimeFloor: 5 * time.Minute}
}

func TestCoachDeparturesAreThoseLeavingInTheWindow(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-004")
	st, cp := private(t, coachSeed...)
	q := coachQuery()
	got, err := st.CoachDepartures(bounded(t), q, coachFamilies)
	if err != nil {
		t.Fatal(err)
	}
	at := func(ds []transit.CoachDeparture) []string {
		var out []string
		for _, d := range ds {
			out = append(out, d.Planned.Format("02 15:04")+" "+d.StopID)
		}
		return out
	}
	if want := []string{"10 22:50 zob", "11 00:10 zob", "11 01:00 zob", "11 01:01 near", "11 01:10 zob", "11 01:20 zob", "11 03:00 zob"}; !slices.Equal(at(got), want) {
		t.Fatalf("departures %q, want %q", at(got), want)
	}
	late, t1, cancelled, near, rail, skipped := got[0], got[1], got[2], got[3], got[4], got[5]
	if !late.Expected().Equal(time.Date(2026, 11, 10, 23, 50, 0, 0, time.UTC)) || *late.DelayMin() != 60 {
		t.Errorf("late %+v", late)
	}
	if *t1.DelayMin() != 5 || t1.RealtimeFamily != "flix-trip-updates" || t1.Family != "flix-stops" || t1.Line() != "N05" || t1.Vehicle() != "coach" || *t1.Operator != "Reisebus" ||
		*t1.Destination != "Kopenhagen" || t1.Stop != "ZOB" || t1.DistanceM != 0 || !t1.SaidAt.Equal(time.Date(2026, 11, 10, 23, 20, 0, 0, time.UTC)) || t1.Planned.Location() != time.UTC {
		t.Errorf("t1 %+v", t1)
	}
	if !cancelled.Cancelled || cancelled.Expected() != nil || !skipped.Cancelled {
		t.Errorf("cancelled %+v, skipped %+v", cancelled, skipped)
	}
	if near.DistanceM < 1000 || near.DistanceM > 1200 {
		t.Errorf("near %+v", near)
	}
	// a prediction of another day's trip is not this one's
	if rail.Vehicle() != "train" || rail.Line() != "X10" || rail.RealtimeFamily != "" || rail.Expected() != nil {
		t.Errorf("rail %+v", rail)
	}
	// the radius, the limit, the window's end, how late
	q.RadiusM, q.Limit, q.Window, q.Late = 500, 3, 2*time.Hour, 10*time.Minute
	if got, err = st.CoachDepartures(bounded(t), q, coachFamilies); err != nil || !slices.Equal(at(got), []string{"11 00:10 zob", "11 01:00 zob", "11 01:10 zob"}) {
		t.Errorf("bounded %q %v", at(got), err)
	}
	// the predictions' source not checked for six minutes: the timetable
	// alone, so what left before now is gone
	q = coachQuery()
	q.Now = coachNow.Add(2 * time.Minute)
	if got, err = st.CoachDepartures(bounded(t), q, coachFamilies); err != nil || len(got) != 6 || got[0].RealtimeFamily != "" || got[1].Cancelled {
		t.Errorf("without a prediction %+v %v", got, err)
	}
	// a key without the predictions' family, and one without the timetable's
	if got, err = st.CoachDepartures(bounded(t), coachQuery(), without("flix-trip-updates")); err != nil || len(got) != 6 || got[0].RealtimeFamily != "" {
		t.Errorf("timetable alone %+v %v", got, err)
	}
	for _, part := range []string{"flix-stops", "flix-stop-times", "flix-trips", "flix-service-dates"} {
		if got, err = st.CoachDepartures(bounded(t), coachQuery(), without(part)); err != nil || len(got) != 0 {
			t.Errorf("without %s %+v %v", part, got, err)
		}
	}
	if got, err = st.CoachDepartures(bounded(t), coachQuery(), without("flix-agencies")); err != nil || len(got) != 7 || got[1].Operator != nil {
		t.Errorf("without the operators %+v %v", got, err)
	}
	fst, f := faultyOn(t, cp.ReaderURL)
	failEnds(t, fst, f, "CoachDepartures", func(ctx context.Context, s *store.Store) error {
		_, err := s.CoachDepartures(ctx, coachQuery(), coachFamilies)
		return err
	})
}

// A source whose own facts hold it back is read by nobody, whatever the
// register says of its family; share-alike alone holds nothing back.
func TestCoachDeparturesFollowTheSourcesOwnFacts(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-004")
	st, cp := private(t, coachSeed...)
	const facts = `{"display": {"shown": true, "audience": "public", "class": null, "terms_gate": null, "origin_restriction": null},
  "licence": {"share_alike": true, "share_alike_database": true, "use_classes": ["consumer", "non_commercial", "commercial"], "consumer_answers_only": false, "no_redistribution": false}}`
	ownerExec(t, cp, `insert into ingestor.sources (id, name, domain, provider, config_sha256, status, publisher, country, added_in, licence_id, attribution, schedule, registered_by)
 select k, k, 'd', 'p', repeat('0', 64), 'enabled', 'p', 'DE', '0.2.0', 'l', 'a', '{}', 'test' from unnest(array['flix-trips', 'flix-trip-updates']) k on conflict (id) do nothing`)
	for _, c := range []struct {
		source, path, value string
		rows                int
	}{
		{"flix-trips", "{display,shown}", "true", 7},
		{"flix-trips", "{display,shown}", "false", 0},
		{"flix-trips", "{display,class}", `"withhold"`, 0},
		{"flix-trips", "{display,terms_gate}", `"g"`, 0},
		{"flix-trips", "{licence,use_classes}", `["consumer"]`, 0},
		{"flix-trips", "{licence,no_redistribution}", "true", 0},
		{"flix-trips", "{display,shown}", "true", 7},
		{"flix-trip-updates", "{display,audience}", `"own"`, 6},
	} {
		ownerExec(t, cp, `insert into public.source_facts (source_id, facts, ruling, config_sha256)
 values ('`+c.source+`', jsonb_set('`+facts+`', '`+c.path+`', '`+c.value+`'), '{}', 'x') on conflict (source_id) do update set facts = excluded.facts`)
		got, err := st.CoachDepartures(bounded(t), coachQuery(), coachFamilies)
		if err != nil || len(got) != c.rows {
			t.Errorf("%s %s = %s: %d departures, want %d, %v", c.source, c.path, c.value, len(got), c.rows, err)
		}
	}
}
