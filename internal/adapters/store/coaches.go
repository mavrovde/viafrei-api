package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// coachDepartsAt is the instant of departure_s seconds of the service day
// day in the zone tz: a timetable's seconds count from twelve hours before
// the day's noon, so a day the clock changes on is read right.
func coachDepartsAt(day, tz, seconds string) string {
	return `(((` + day + ` + time '12:00') at time zone ` + tz + `) - interval '12 hours' + make_interval(secs => ` + seconds + `))`
}

// coachDepartures reads the departures of the share-alike coach timetable
// (its own tables, joined to no other) from the stops within $3 m of
// ($1, $2), every table of it of the families $7 its source facts leave
// open (openFamilies): those planned from $4 until $5, and those
// planned up to $8 s before $4 whose prediction lies at $4 or later, the
// earliest first, at most $6. A trip's last stop is no departure, and
// names its destination. A trip whose operator, and so whose clock, cannot be
// read is left out: its seconds name no instant. A prediction is read only while its source was
// checked inside three of its cadences, or $9 s when that is longer, or is
// paused with its rows held.
//
// The stops come first, by their position index; the window is a range of
// seconds per service day (two days back: a coach can be on the road that
// long), so each stop is one range of its departures' index.
//
//nolint:misspell // materialized is the SQL keyword
var coachDepartures = named("api_coach_departures", `
with fams as materialized (`+openFamilies("(select $7::text[])")+`),
near as materialized (
  select s.external_id, s.feed_version, s.source_id, s.stop_name, s.geom, st_distance(s.geom::geography, `+atPoint+`) as metres
    from domains.transit_stops_odbl s
   where s.closed_at is null and s.source_id = any((select f.f from fams f)::text[])
     and s.geom && st_expand(`+atPoint+`::geometry, (select $3::float8) / 111320.0 / greatest(cos(radians((select $2::float8))), 0.2))
     and st_dwithin(s.geom::geography, `+atPoint+`, (select $3::float8))
),
live as materialized (
  select c.feed_key from feed_checks c
   where c.feed_key = any((select f.f from fams f)::text[])
     and (c.checked_at > (select $4::timestamptz) - make_interval(secs => greatest(3 * coalesce(c.cadence_s, 0), (select $9::float8))) or (c.paused and c.checked_at is not null))
),
win as materialized (
  select d.day,
         floor(min(extract(epoch from (select $4::timestamptz) - `+coachDepartsAt("d.day", "z.tz", "0")+`)) - (select $8::float8))::int as lo,
         ceil(max(extract(epoch from (select $5::timestamptz) - `+coachDepartsAt("d.day", "z.tz", "0")+`)))::int as hi
    from (select ((select $4::timestamptz) at time zone 'UTC')::date + g.g as day from generate_series(-2, 1) g(g)) d
    cross join (select distinct a.agency_timezone as tz from domains.transit_agencies_odbl a where a.closed_at is null and a.source_id = any((select f.f from fams f)::text[])) z
   group by d.day
),
dep as (
  select near.source_id, near.external_id as stop_id, near.stop_name, near.geom, near.metres, x.trip_id, x.stop_sequence, x.feed_version,
         x.route_short_name, x.trip_short_name, x.route_type, x.agency_name, x.planned, x.said_by, x.delay_s, x.expected_at, x.observed_at, x.cancelled
    from near
    join win on win.hi >= 0
    cross join lateral (
      select st.trip_id, st.stop_sequence, st.feed_version, r.route_short_name, t.trip_short_name, r.route_type, a.agency_name,
             `+coachDepartsAt("win.day", "a.agency_timezone", "st.departure_s")+` as planned,
             u.source_id as said_by, u.delay_s, u.expected_at, u.observed_at, coalesce(u.cancelled, false) as cancelled
        from domains.transit_stop_times_odbl st
        join domains.transit_trips_odbl t on t.external_id = st.trip_id and t.feed_version = st.feed_version and t.closed_at is null and t.source_id = any((select f.f from fams f)::text[])
        join domains.transit_service_dates_odbl d
          on d.service_id = t.service_id and d.service_date = win.day and d.feed_version = t.feed_version and d.closed_at is null and d.source_id = any((select f.f from fams f)::text[])
        left join domains.transit_routes_odbl r on r.external_id = t.route_id and r.feed_version = t.feed_version and r.closed_at is null and r.source_id = any((select f.f from fams f)::text[])
        cross join lateral (
          select g.agency_name, g.agency_timezone from domains.transit_agencies_odbl g
           where g.feed_version = t.feed_version and g.closed_at is null and g.source_id = any((select f.f from fams f)::text[]) and (r.agency_id is null or g.external_id = r.agency_id)
           order by g.external_id limit 1) a
        left join lateral (
          select y.source_id, y.observed_at, coalesce(y.departure_delay_s, y.arrival_delay_s, y.trip_delay_s) as delay_s,
                 case when y.stop_id = st.stop_id then coalesce(y.departure_at, y.arrival_at) end as expected_at,
                 coalesce(y.trip_relationship in ('CANCELED', 'DELETED'), false)
                   or coalesce(y.stop_id = st.stop_id and y.stop_relationship = 'SKIPPED', false) as cancelled
            from domains.transit_trip_updates_odbl y
           where y.trip_id = t.external_id and y.start_date = win.day and y.closed_at is null
             and y.source_id in (select live.feed_key from live)
             and (y.stop_id = st.stop_id or y.stop_sequence <= st.stop_sequence or (y.stop_id is null and y.stop_sequence is null))
           order by (y.stop_id = st.stop_id) desc nulls last, y.stop_sequence desc nulls last, y.observed_at desc
           limit 1) u on true
       where st.stop_id = near.external_id and st.feed_version = near.feed_version and st.closed_at is null and st.source_id = any((select f.f from fams f)::text[])
         and st.departure_s between win.lo and win.hi and coalesce(st.pickup_type, 0) <> 1
      offset 0) x
)
select dep.source_id, dep.stop_id, dep.stop_name, st_y(dep.geom), st_x(dep.geom), round(dep.metres)::int, dep.planned,
       dep.route_short_name, dep.trip_short_name, dep.route_type, dep.agency_name, e.stop_name,
       dep.said_by, dep.delay_s, dep.expected_at, dep.observed_at, dep.cancelled
  from dep
  cross join lateral (
    select s.stop_name from domains.transit_stop_times_odbl l
      left join domains.transit_stops_odbl s on s.external_id = l.stop_id and s.feed_version = l.feed_version and s.closed_at is null and s.source_id = any((select f.f from fams f)::text[])
     where l.trip_id = dep.trip_id and l.feed_version = dep.feed_version and l.closed_at is null and l.source_id = any((select f.f from fams f)::text[]) and l.stop_sequence > dep.stop_sequence
     order by l.stop_sequence desc limit 1) e
 where dep.planned < (select $5::timestamptz)
   and (dep.planned >= (select $4::timestamptz)
        or (not dep.cancelled and coalesce(dep.expected_at, dep.planned + make_interval(secs => dep.delay_s)) >= (select $4::timestamptz)))
 order by dep.planned, dep.metres, dep.trip_id
 limit (select $6::bigint)`,
	"float8", "float8", "float8", "timestamptz", "timestamptz", "bigint", "text[]", "float8", "float8")

// CoachDepartures reads the departures q asks for (features.Coaches).
func (s *Store) CoachDepartures(ctx context.Context, q transit.CoachQuery, families []string) ([]transit.CoachDeparture, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]transit.CoachDeparture, error) {
		rows, _ := run(ctx, tx, coachDepartures, q.At.Lon, q.At.Lat, float64(q.RadiusM), q.Now, q.Now.Add(q.Window), q.Limit, families,
			q.Late.Seconds(), q.RealtimeFloor.Seconds())
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (transit.CoachDeparture, error) {
			var (
				v      transit.CoachDeparture
				saidBy *string
			)
			err := r.Scan(&v.Family, &v.StopID, &v.Stop, &v.StopAt.Lat, &v.StopAt.Lon, &v.DistanceM, &v.Planned, &v.RouteName, &v.TripName, &v.RouteType,
				&v.Operator, &v.Destination, &saidBy, &v.DelayS, &v.ExpectedAt, &v.SaidAt, &v.Cancelled)
			if saidBy != nil {
				v.RealtimeFamily = *saidBy
			}
			v.Planned, v.ExpectedAt, v.SaidAt = v.Planned.UTC(), utcTime(v.ExpectedAt), utcTime(v.SaidAt)
			return v, err
		})
	})
}

// utcTime is t in UTC; nil when t is.
func utcTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
