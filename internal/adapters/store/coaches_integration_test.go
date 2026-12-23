//go:build integration

package store_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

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
	`insert into domains.transit_stops_odbl (source_id, feed, external_id, stop_name, geom, feed_version, closed_at)
	 select 'flix-stops', v.ed, v.id, v.name, st_setsrid(st_makepoint(4.6, v.lat), 4326), v.ed, v.closed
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
	at := func(r transit.CoachRead) []string {
		var out []string
		for _, d := range r.Departures {
			out = append(out, d.Planned.Format("02 15:04")+" "+d.StopID)
		}
		return out
	}
	if want := []string{"10 22:50 zob", "11 00:10 zob", "11 01:00 zob", "11 01:01 near", "11 01:10 zob", "11 01:20 zob", "11 03:00 zob"}; !slices.Equal(at(got), want) {
		t.Fatalf("departures %q, want %q", at(got), want)
	}
	ds := got.Departures
	late, t1, cancelled, near, rail, skipped := ds[0], ds[1], ds[2], ds[3], ds[4], ds[5]
	if !slices.Equal(got.Predicting, []string{"flix-trip-updates"}) || !slices.Equal(rail.Timetable, []string{"flix-stop-times", "flix-trips", "flix-service-dates", "flix-routes", "flix-agencies"}) {
		t.Errorf("read from %v, predicted by %v", rail.Timetable, got.Predicting)
	}
	// the list is cut before a row is looked up, the late one judged apart
	q.Limit = 2
	if cut, err := st.CoachDepartures(bounded(t), q, coachFamilies); err != nil || !slices.Equal(at(cut), []string{"10 22:50 zob", "11 00:10 zob"}) || *cut.Departures[1].DelayMin() != 5 {
		t.Errorf("cut to two: %q %v", at(cut), err)
	}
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
	if got, err = st.CoachDepartures(bounded(t), q, coachFamilies); err != nil || len(got.Departures) != 6 || got.Departures[0].RealtimeFamily != "" || got.Departures[1].Cancelled {
		t.Errorf("without a prediction %+v %v", got, err)
	}
	// a key without the predictions' family, and one without the timetable's
	if got, err = st.CoachDepartures(bounded(t), coachQuery(), without("flix-trip-updates")); err != nil || len(got.Departures) != 6 || got.Departures[0].RealtimeFamily != "" || len(got.Predicting) != 0 {
		t.Errorf("timetable alone %+v %v", got, err)
	}
	for _, part := range []string{"flix-stops", "flix-stop-times", "flix-trips", "flix-service-dates", "flix-agencies", "flix-routes"} {
		if got, err = st.CoachDepartures(bounded(t), coachQuery(), without(part)); err != nil || len(got.Departures) != 0 {
			t.Errorf("without %s %+v %v", part, got, err)
		}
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
		stateFacts(t, cp, c.source, c.path, c.value)
		got, err := st.CoachDepartures(bounded(t), coachQuery(), coachFamilies)
		if err != nil || len(got.Departures) != c.rows {
			t.Errorf("%s %s = %s: %d departures, want %d, %v", c.source, c.path, c.value, len(got.Departures), c.rows, err)
		}
	}
}

// coachesBefore is the read as it was before it kept the earliest of each
// stop first: every departure of the window joined, then cut.
//
//nolint:misspell // materialized is the SQL keyword
const coachesBefore = `
with fams as materialized (select coalesce(array_agg(x.f), '{}') f from unnest((select $7::text[])) x(f) where coalesce((select not coalesce(k.excluded, false) and coalesce(k.display_class, 'open') <> 'withhold'
      and (coalesce(k.audience, 'public') = 'public' or coalesce(current_setting('viafrei_api.own_key', true), 'off') = 'on')
    from contract_source_rules k where x.f ~ k.pattern order by k.priority limit 1), true)
   and not exists (select from public.source_facts o where o.source_id = x.f and not coalesce(o.facts @>
       '{"display": {"shown": true, "audience": "public", "class": null, "terms_gate": null, "hold_reason": null, "origin_restriction": null},
         "licence": {"use_classes": ["consumer", "non_commercial", "commercial"], "consumer_answers_only": false, "no_redistribution": false}}', false))),
near as materialized (
  select s.external_id, s.feed_version, s.source_id, s.stop_name, s.geom, st_distance(s.geom::geography, st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)::geography) as metres
    from domains.transit_stops_odbl s
   where s.closed_at is null and s.source_id = any((select f.f from fams f)::text[])
     and s.geom && st_expand(st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)::geography::geometry, (select $3::float8) / 111320.0 / greatest(cos(radians((select $2::float8))), 0.2))
     and st_dwithin(s.geom::geography, st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)::geography, (select $3::float8))
),
live as materialized (
  select c.feed_key from feed_checks c
   where c.feed_key = any((select f.f from fams f)::text[])
     and (c.checked_at > (select $4::timestamptz) - make_interval(secs => greatest(3 * coalesce(c.cadence_s, 0), (select $9::float8))) or (c.paused and c.checked_at is not null))
),
win as materialized (
  select d.day,
         floor(min(extract(epoch from (select $4::timestamptz) - (((d.day + time '12:00') at time zone z.tz) - interval '12 hours' + make_interval(secs => 0)))) - (select $8::float8))::int as lo,
         ceil(max(extract(epoch from (select $5::timestamptz) - (((d.day + time '12:00') at time zone z.tz) - interval '12 hours' + make_interval(secs => 0)))))::int as hi
    from (select ((select $4::timestamptz) at time zone 'UTC')::date + g.g as day from generate_series(-2, 1) g(g)) d
    cross join (select distinct a.agency_timezone as tz from domains.transit_agencies_odbl a where a.closed_at is null and a.source_id = any((select f.f from fams f)::text[])) z
   group by d.day
),
due as materialized (
  select near.source_id, near.external_id as stop_id, near.stop_name, near.geom, near.metres, win.day,
         x.trip_id, x.stop_sequence, x.feed_version, x.route_short_name, x.trip_short_name, x.route_type, x.agency_name, x.timetable, x.planned
    from near
    join win on win.hi >= 0
    cross join lateral (
      select st.trip_id, st.stop_sequence, st.feed_version, r.route_short_name, t.trip_short_name, r.route_type, a.agency_name,
             array[st.source_id, t.source_id, d.source_id, r.source_id, a.source_id]::text[] as timetable,
             (((win.day + time '12:00') at time zone a.agency_timezone) - interval '12 hours' + make_interval(secs => st.departure_s)) as planned
        from domains.transit_stop_times_odbl st
        join domains.transit_trips_odbl t on t.closed_at is null and t.source_id = any((select f.f from fams f)::text[]) and t.external_id = st.trip_id and t.feed_version = st.feed_version
        join domains.transit_service_dates_odbl d on d.closed_at is null and d.source_id = any((select f.f from fams f)::text[]) and d.service_id = t.service_id and d.service_date = win.day and d.feed_version = t.feed_version
        join domains.transit_routes_odbl r on r.closed_at is null and r.source_id = any((select f.f from fams f)::text[]) and r.external_id = t.route_id and r.feed_version = t.feed_version
        cross join lateral (
          select g.source_id, g.agency_name, g.agency_timezone from domains.transit_agencies_odbl g
           where g.feed_version = t.feed_version and g.closed_at is null and g.source_id = any((select f.f from fams f)::text[]) and (r.agency_id is null or g.external_id = r.agency_id)
           order by g.external_id limit 1) a
       where st.stop_id = near.external_id and st.feed_version = near.feed_version and st.closed_at is null and st.source_id = any((select f.f from fams f)::text[])
         and st.departure_s between win.lo and win.hi and coalesce(st.pickup_type, 0) <> 1
      offset 0) x
   where x.planned < (select $5::timestamptz)
),
ahead as materialized (
  select c.source_id, c.stop_id, c.stop_name, c.geom, c.metres, c.day, c.trip_id, c.stop_sequence, c.feed_version, c.route_short_name, c.trip_short_name, c.route_type, c.agency_name, c.timetable, c.planned, e.destination
    from (select due.source_id, due.stop_id, due.stop_name, due.geom, due.metres, due.day, due.trip_id, due.stop_sequence, due.feed_version, due.route_short_name, due.trip_short_name, due.route_type, due.agency_name, due.timetable, due.planned from due where due.planned >= (select $4::timestamptz) order by due.planned, due.metres, due.trip_id offset 0) c
    cross join lateral (
      select s.stop_name as destination from domains.transit_stop_times_odbl l
        left join domains.transit_stops_odbl s on s.closed_at is null and s.source_id = any((select f.f from fams f)::text[]) and s.external_id = l.stop_id and s.feed_version = l.feed_version
       where l.trip_id = c.trip_id and l.feed_version = c.feed_version and l.closed_at is null and l.source_id = any((select f.f from fams f)::text[]) and l.stop_sequence > c.stop_sequence
       order by l.stop_sequence desc limit 1 offset 0) e
   order by c.planned, c.metres, c.trip_id
   limit (select $6::bigint)
),
listed as materialized (
  select c.source_id, c.stop_id, c.stop_name, c.geom, c.metres, c.day, c.trip_id, c.stop_sequence, c.feed_version, c.route_short_name, c.trip_short_name, c.route_type, c.agency_name, c.timetable, c.planned, c.destination, u.said_by, u.delay_s, u.expected_at, u.observed_at, coalesce(u.cancelled, false) as cancelled
    from ahead c
    left join lateral (
      select y.source_id as said_by, y.observed_at, coalesce(y.departure_delay_s, y.arrival_delay_s, y.trip_delay_s) as delay_s,
             case when y.stop_id = c.stop_id then coalesce(y.departure_at, y.arrival_at) end as expected_at,
             coalesce(y.trip_relationship in ('CANCELED', 'DELETED'), false)
               or coalesce(y.stop_id = c.stop_id and y.stop_relationship = 'SKIPPED', false) as cancelled
        from domains.transit_trip_updates_odbl y
       where y.trip_id = c.trip_id and y.start_date = c.day and y.closed_at is null
         and y.source_id in (select live.feed_key from live)
         and (y.stop_id = c.stop_id or y.stop_sequence <= c.stop_sequence or (y.stop_id is null and y.stop_sequence is null))
       order by (y.stop_id = c.stop_id) desc nulls last, y.stop_sequence desc nulls last, y.observed_at desc
       limit 1 offset 0) u on true
  union all
  select c.source_id, c.stop_id, c.stop_name, c.geom, c.metres, c.day, c.trip_id, c.stop_sequence, c.feed_version, c.route_short_name, c.trip_short_name, c.route_type, c.agency_name, c.timetable, c.planned, e.destination, u.said_by, u.delay_s, u.expected_at, u.observed_at, false
    from (select due.source_id, due.stop_id, due.stop_name, due.geom, due.metres, due.day, due.trip_id, due.stop_sequence, due.feed_version, due.route_short_name, due.trip_short_name, due.route_type, due.agency_name, due.timetable, due.planned from due where due.planned < (select $4::timestamptz) offset 0) c
    cross join lateral (
      select y.source_id as said_by, y.observed_at, coalesce(y.departure_delay_s, y.arrival_delay_s, y.trip_delay_s) as delay_s,
             case when y.stop_id = c.stop_id then coalesce(y.departure_at, y.arrival_at) end as expected_at,
             coalesce(y.trip_relationship in ('CANCELED', 'DELETED'), false)
               or coalesce(y.stop_id = c.stop_id and y.stop_relationship = 'SKIPPED', false) as cancelled
        from domains.transit_trip_updates_odbl y
       where y.trip_id = c.trip_id and y.start_date = c.day and y.closed_at is null
         and y.source_id in (select live.feed_key from live)
         and (y.stop_id = c.stop_id or y.stop_sequence <= c.stop_sequence or (y.stop_id is null and y.stop_sequence is null))
       order by (y.stop_id = c.stop_id) desc nulls last, y.stop_sequence desc nulls last, y.observed_at desc
       limit 1 offset 0) u
    cross join lateral (
      select s.stop_name as destination from domains.transit_stop_times_odbl l
        left join domains.transit_stops_odbl s on s.closed_at is null and s.source_id = any((select f.f from fams f)::text[]) and s.external_id = l.stop_id and s.feed_version = l.feed_version
       where l.trip_id = c.trip_id and l.feed_version = c.feed_version and l.closed_at is null and l.source_id = any((select f.f from fams f)::text[]) and l.stop_sequence > c.stop_sequence
       order by l.stop_sequence desc limit 1 offset 0) e
   where not u.cancelled and coalesce(u.expected_at, c.planned + make_interval(secs => u.delay_s)) >= (select $4::timestamptz)
)
select l.source_id, l.stop_id, l.stop_name, st_y(l.geom), st_x(l.geom), round(l.metres)::int, l.planned,
       l.route_short_name, l.trip_short_name, l.route_type, l.agency_name, l.destination,
       l.said_by, l.delay_s, l.expected_at, l.observed_at, l.cancelled, l.timetable,
       array(select f.f from (select unnest(fams.f) as f from fams) f
              where exists (select from domains.transit_trip_updates_odbl y where y.source_id = f.f))
  from listed l
 order by l.planned, l.metres, l.trip_id
 limit (select $6::bigint)`

// TestCoachDeparturesAreThoseOfTheReadThatJoinsThemAll: over a timetable of
// two clocks, with departures of one second, trips that end at the stop,
// late ones and ones that do not run, the read gives the rows of the read
// that joins every departure first, in their order, at every limit, window
// and instant.
func TestCoachDeparturesAreThoseOfTheReadThatJoinsThemAll(t *testing.T) {
	_, cp := private(t, append(slices.Clone(coachSeed),
		`insert into domains.transit_agencies_odbl (source_id, external_id, agency_name, agency_timezone, feed_version) values ('flix-agencies', 'berlin', 'Reisezug', 'Europe/Berlin', 'v1')`,
		`insert into domains.transit_routes_odbl (source_id, external_id, agency_id, route_short_name, route_type, feed_version) values ('flix-routes', 'berlin', 'berlin', 'Reisebus 7', 3, 'v1'), ('flix-routes', 'any', null, 'Reisebus 8', 3, 'v1')`,
		`insert into domains.transit_trips_odbl (source_id, external_id, route_id, service_id, feed_version)
		 select 'flix-trips', 'm' || i, (array['bus', 'berlin', 'any'])[1 + i % 3], (array['nine', 'ten', 'eleven', 'never'])[1 + i % 4], 'v1' from generate_series(1, 240) i`,
		`insert into domains.transit_stop_times_odbl (source_id, external_id, trip_id, stop_sequence, stop_id, departure_s, arrival_s, pickup_type, feed_version)
		 select 'flix-stop-times', 'm' || i || ':1', 'm' || i, 1, (array['zob', 'near'])[1 + i % 2], (i % 40) * 1800 + (i % 4) * 3600 * (i % 5), 0, case when i % 11 = 0 then 1 end, 'v1' from generate_series(1, 240) i
		 union all select 'flix-stop-times', 'm' || i || ':2', 'm' || i, 2, 'end', 300000, 0, null, 'v1' from generate_series(1, 240) i where i % 7 <> 0`)...)
	reads := store.NamedReads()
	sql := reads[slices.IndexFunc(reads, func(r store.NamedRead) bool { return r.Name == "api_coach_departures" })].SQL
	for _, now := range []time.Time{coachNow, coachNow.Add(-7 * time.Hour), coachNow.Add(5 * time.Hour)} {
		t.Run(now.Format("02 15:04"), func(t *testing.T) {
			req.Covers(t, "FR-TRANSIT-004")
			ctx, rows := bounded(t), 0
			conn, err := pgx.Connect(ctx, cp.ReaderURL)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close(context.Background()) }()
			for _, limit := range []int{1, 5, 20, 500} {
				for _, window := range []time.Duration{time.Hour, 6 * time.Hour, 24 * time.Hour} {
					var got [2]string
					for i, text := range []string{coachesBefore, sql} {
						q := "select coalesce(string_agg(z.r, E'\\n' order by z.o), '') from (select to_jsonb(y)::text as r, row_number() over () as o from (" + text + ") y) z"
						if err := conn.QueryRow(ctx, q, coachAt.Lon, coachAt.Lat, 5000.0, now, now.Add(window), limit, coachFamilies, 10800.0, 300.0).Scan(&got[i]); err != nil {
							t.Fatal(err)
						}
					}
					if got[0] != got[1] {
						t.Errorf("%d within %s: before\n%s\nnow\n%s", limit, window, got[0], got[1])
					}
					rows += strings.Count(got[0], "\n")
				}
			}
			if rows < 60 {
				t.Errorf("only %d rows compared", rows)
			}
		})
	}
}

// TestAPlaceWithoutACoachStopReadsNoTimetable: the departures are the same
// with the areas read, and none where no coach stops.
func TestAPlaceWithoutACoachStopReadsNoTimetable(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-004")
	st, _ := private(t, coachSeed...)
	st.WithCoveredSnapshot(time.Minute, time.Hour)
	away := coachQuery()
	away.At = geo.Point{Lat: 51, Lon: 4.6}
	for _, step := range []string{"not read", "read"} {
		got, err := st.CoachDepartures(bounded(t), coachQuery(), coachFamilies)
		none, err2 := st.CoachDepartures(bounded(t), away, coachFamilies)
		if err != nil || err2 != nil || len(got.Departures) != 7 || len(none.Departures) != 0 || len(none.Predicting) != 0 {
			t.Errorf("areas %s: %d and %d departures, %v %v", step, len(got.Departures), len(none.Departures), err, err2)
		}
		if err := st.ReadCovered(bounded(t)); err != nil {
			t.Fatal(err)
		}
	}
}
