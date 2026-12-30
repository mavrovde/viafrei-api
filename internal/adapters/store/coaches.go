package store

import (
	"context"
	"strings"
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

// coachTable is an open row of the table of the coach timetable, aliased a,
// of a family the read may state.
func coachTable(table, a string) string {
	return `domains.` + table + ` ` + a + ` on ` + a + `.closed_at is null and ` + a + `.source_id = any((select f.f from fams f)::text[])`
}

// coachEnd is the last stop of the trip c after its stop, as e: no row for
// the last stop itself, which is no departure. Its name is null when the
// stop cannot be read. The offset keeps it one lookup a row, in their order.
var coachEnd = `(
      select s.stop_name as destination from domains.transit_stop_times_odbl l
        left join ` + coachTable("transit_stops_odbl", "s") + ` and s.external_id = l.stop_id and s.feed_version = l.feed_version
       where l.trip_id = c.trip_id and l.feed_version = c.feed_version and l.closed_at is null and l.source_id = any((select f.f from fams f)::text[]) and l.stop_sequence > c.stop_sequence
       order by l.stop_sequence desc limit 1 offset 0) e`

// coachSaid is the newest live prediction for the trip c at its stop, as u:
// one made for the stop itself, else the nearest stop's before it, else the
// trip's.
const coachSaid = `(
      select y.source_id as said_by, y.observed_at, coalesce(y.departure_delay_s, y.arrival_delay_s, y.trip_delay_s) as delay_s,
             case when y.stop_id = c.stop_id then coalesce(y.departure_at, y.arrival_at) end as expected_at,
             coalesce(y.trip_relationship in ('CANCELED', 'DELETED'), false)
               or coalesce(y.stop_id = c.stop_id and y.stop_relationship = 'SKIPPED', false) as cancelled
        from domains.transit_trip_updates_odbl y
       where y.trip_id = c.trip_id and y.start_date = c.day and y.closed_at is null
         and y.source_id in (select live.feed_key from live)
         and (y.stop_id = c.stop_id or y.stop_sequence <= c.stop_sequence or (y.stop_id is null and y.stop_sequence is null))
       order by (y.stop_id = c.stop_id) desc nulls last, y.stop_sequence desc nulls last, y.observed_at desc
       limit 1 offset 0) u`

// coachColumns are what every step of coachDepartures hands on of a
// departure, of the row a.
func coachColumns(a string) string {
	return a + `.` + strings.Join([]string{"source_id", "stop_id", "stop_name", "geom", "metres", "day", "trip_id", "stop_sequence", "feed_version", "route_short_name",
		"trip_short_name", "route_type", "agency_name", "timetable", "planned"}, `, `+a+`.`)
}

// coachDue is the step name of coachDepartures: the departures whose seconds
// lie in seconds and whose planned instant meets planned. The step soon keeps
// the earliest $6 alone of each stop, service day and clock, with those that
// leave in the same second: its rows are read in the order of the stop's
// departures' index, and no trip, day, route or operator is looked up past
// them. The list, cut to $6 by the planned instant, holds none of the others.
// Within one day and clock the seconds and the instants have one order, so
// the cut is made on the seconds. A trip's last stop is left out before it.
//
//nolint:misspell // materialized is the SQL keyword
func coachDue(name, seconds, planned string) string {
	last, cut := "", "offset 0"
	if name == "soon" {
		last = `
         and exists (select from domains.transit_stop_times_odbl l
                      where l.trip_id = st.trip_id and l.feed_version = st.feed_version and l.closed_at is null and l.source_id = any((select f.f from fams f)::text[])
                        and l.stop_sequence > st.stop_sequence)`
		cut = `order by st.departure_s
       fetch first (select $6::bigint) rows with ties`
	}
	x := strings.NewReplacer("x.planned", coachDepartsAt("win.day", "win.tz", "st.departure_s"))
	return name + ` as materialized (
  select near.source_id, near.external_id as stop_id, near.stop_name, near.geom, near.metres, win.day,
         x.trip_id, x.stop_sequence, x.feed_version, x.route_short_name, x.trip_short_name, x.route_type, x.agency_name, x.timetable, x.planned
    from near
    join win on win.hi >= 0
    cross join lateral (
      select st.trip_id, st.stop_sequence, st.feed_version, r.route_short_name, t.trip_short_name, r.route_type, a.agency_name,
             array[st.source_id, t.source_id, d.source_id, r.source_id, a.source_id]::text[] as timetable,
             ` + coachDepartsAt("win.day", "win.tz", "st.departure_s") + ` as planned
        from domains.transit_stop_times_odbl st
        join ` + coachTable("transit_trips_odbl", "t") + ` and t.external_id = st.trip_id and t.feed_version = st.feed_version
        join ` + coachTable("transit_service_dates_odbl", "d") + ` and d.service_id = t.service_id and d.service_date = win.day and d.feed_version = t.feed_version
        join ` + coachTable("transit_routes_odbl", "r") + ` and r.external_id = t.route_id and r.feed_version = t.feed_version
        cross join lateral (
          select g.source_id, g.agency_name, g.agency_timezone from domains.transit_agencies_odbl g
           where g.feed_version = t.feed_version and g.closed_at is null and g.source_id = any((select f.f from fams f)::text[]) and (r.agency_id is null or g.external_id = r.agency_id)
           order by g.external_id limit 1) a
       where st.stop_id = near.external_id and st.feed_version = near.feed_version and st.closed_at is null and st.source_id = any((select f.f from fams f)::text[])
         and ` + seconds + ` and coalesce(st.pickup_type, 0) <> 1
         and a.agency_timezone = win.tz
         and ` + x.Replace(planned) + ` and ` + x.Replace(`x.planned < (select $5::timestamptz)`) + last + `
       ` + cut + `) x
)`
}

// coachDepartures reads the departures of the share-alike coach timetable
// (its own tables, joined to no other) from the stops within $3 m of
// ($1, $2), every table of it of the families $7 its source facts leave
// open (openFamilies): those planned from $4 until $5, and those
// planned up to $8 s before $4 whose prediction lies at $4 or later, the
// earliest first, at most $6. A trip's last stop is no departure, and
// names its destination. A trip whose route or operator cannot be read is
// left out: the route says whether it is a coach or a train, the operator
// the clock its seconds count on. A prediction is read only while its source was
// checked inside three of its cadences, or $9 s when that is longer, or is
// paused with its rows held. The last column names the families that hold
// predictions, whether or not one is for a listed departure.
//
// The stops come first, by their position index; the window is a range of
// seconds per service day (two days back: a coach can be on the road that
// long), so each stop is one range of its departures' index. The list is
// limited before anything is looked up for its rows (coachDue): those still to leave
// by their planned time, which no prediction takes off the list, and apart
// from them those already due, each judged by its prediction.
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
  select d.day, z.tz, floor(d.now_s)::int as now_s, floor(min(d.now_s) over (partition by d.day) - (select $8::float8))::int as lo, ceil(max(d.end_s) over (partition by d.day))::int as hi
    from (select distinct a.agency_timezone as tz from domains.transit_agencies_odbl a
           where a.closed_at is null and a.agency_timezone is not null and a.source_id = any((select f.f from fams f)::text[])) z
    cross join lateral (select g.day, extract(epoch from (select $4::timestamptz) - `+coachDepartsAt("g.day", "z.tz", "0")+`) as now_s,
                               extract(epoch from (select $5::timestamptz) - `+coachDepartsAt("g.day", "z.tz", "0")+`) as end_s
                          from (select ((select $4::timestamptz) at time zone 'UTC')::date + n.n as day from generate_series(-2, 1) n(n)) g) d
),
`+coachDue("soon", `st.departure_s between greatest(win.lo, win.now_s) and win.hi`, `x.planned >= (select $4::timestamptz)`)+`,
`+coachDue("late", `st.departure_s between win.lo and least(win.hi, win.now_s + 1)`, `x.planned < (select $4::timestamptz)`)+`,
ahead as materialized (
  select `+coachColumns("c")+`, e.destination
    from (select `+coachColumns("due")+` from soon due order by due.planned, due.metres, due.trip_id offset 0) c
    cross join lateral `+coachEnd+`
   order by c.planned, c.metres, c.trip_id
   limit (select $6::bigint)
),
listed as materialized (
  select `+coachColumns("c")+`, c.destination, u.said_by, u.delay_s, u.expected_at, u.observed_at, coalesce(u.cancelled, false) as cancelled
    from ahead c
    left join lateral `+coachSaid+` on true
  union all
  select `+coachColumns("c")+`, e.destination, u.said_by, u.delay_s, u.expected_at, u.observed_at, false
    from (select `+coachColumns("due")+` from late due offset 0) c
    cross join lateral `+coachSaid+`
    cross join lateral `+coachEnd+`
   where not u.cancelled and coalesce(u.expected_at, c.planned + make_interval(secs => u.delay_s)) >= (select $4::timestamptz)
)
select l.source_id, l.stop_id, l.stop_name, st_y(l.geom), st_x(l.geom), round(l.metres)::int, l.planned,
       l.route_short_name, l.trip_short_name, l.route_type, l.agency_name, l.destination,
       l.said_by, l.delay_s, l.expected_at, l.observed_at, l.cancelled, l.timetable,
       array(select f.f from (select unnest(fams.f) as f from fams) f
              where exists (select from domains.transit_trip_updates_odbl y where y.source_id = f.f))
  from listed l
 order by l.planned, l.metres, l.trip_id
 limit (select $6::bigint)`,
	"float8", "float8", "float8", "timestamptz", "timestamptz", "bigint", "text[]", "float8", "float8")

// CoachDepartures reads the departures q asks for (features.Coaches); where
// no coach stops (mayHold) there is none, and nothing is read.
func (s *Store) CoachDepartures(ctx context.Context, q transit.CoachQuery, families []string) (transit.CoachRead, error) {
	if !s.mayHold(coveredCoaches, q.At, float64(q.RadiusM)) {
		return transit.CoachRead{}, nil
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (transit.CoachRead, error) {
		var out transit.CoachRead
		rows, _ := runLast(ctx, tx, coachDepartures, q.At.Lon, q.At.Lat, float64(q.RadiusM), q.Now, q.Now.Add(q.Window), q.Limit, families,
			q.Late.Seconds(), q.RealtimeFloor.Seconds())
		var err error
		out.Departures, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (transit.CoachDeparture, error) {
			var (
				v      transit.CoachDeparture
				saidBy *string
			)
			err := r.Scan(&v.Family, &v.StopID, &v.Stop, &v.StopAt.Lat, &v.StopAt.Lon, &v.DistanceM, &v.Planned, &v.RouteName, &v.TripName, &v.RouteType,
				&v.Operator, &v.Destination, &saidBy, &v.DelayS, &v.ExpectedAt, &v.SaidAt, &v.Cancelled, &v.Timetable, &out.Predicting)
			if saidBy != nil {
				v.RealtimeFamily = *saidBy
			}
			v.Planned, v.ExpectedAt, v.SaidAt = v.Planned.UTC(), utcTime(v.ExpectedAt), utcTime(v.SaidAt)
			return v, err
		})
		return out, err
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

// coveredCoach reads the cells (coveredCell) that hold a coach stop.
var coveredCoach = named("api_covered_coach", `
select distinct 'coaches'::text as what, floor(st_y(s.geom) / 0.05)::int as y, floor(st_x(s.geom) / 0.05)::int as x
  from domains.transit_stops_odbl s
 where s.closed_at is null`)
