package store

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// alertLive is the platform's gate on an alert row at the instant $at: its
// publication alive (its last check within three of its cadences, 600 s
// when it states none, or its refresh paused after a check), and a row of the
// secondary publication delivered again within the last day (absence never closes one).
func alertLive(a, at string) string {
	return `(` + a + `.checked_at is not null and (` + a + `.paused or ` + a + `.checked_at >= ` + at +
		`::timestamptz - make_interval(secs => 3 * coalesce(nullif(` + a + `.cadence_s, 0), 600))))
  and (` + a + `.primary_source or ` + a + `.seen_at > ` + at + `::timestamptz - interval '86400 seconds')`
}

// alertInForce is whether one of the alert's published periods covers $at
// (none meaning always).
func alertInForce(a, at string) string {
	return `(jsonb_array_length(coalesce(` + a + `.active_periods, '[]'::jsonb)) = 0
       or exists (select 1 from jsonb_array_elements(` + a + `.active_periods) p
                   where (p->>'start' is null or (p->>'start')::timestamptz <= ` + at + `::timestamptz)
                     and (p->>'end' is null or (p->>'end')::timestamptz > ` + at + `::timestamptz)))`
}

// regionAlerts are the alerts in force at $1 of the families $2 from a live
// publication, as the platform's region read: in the area $3 (null: every
// area) for the folded line $4 (null: every line), an alert of a Kreis of
// the area, or of the whole network of the Land asked. A row of the
// secondary publication carrying the dedupe key or the message number of a
// primary row in force
// is that row's duplicate: flagged, and left out of the list.
//
//nolint:misspell // materialized is the SQL keyword
const regionAlerts = `in_force as materialized (
  select a.alert_id, a.header, a.description, a.cause, a.effect, a.url, a.active_from, a.active_to, a.line_names, a.district_codes, a.state_codes, a.placed_by, a.dedupe_key, a.source_ref, a.changed_at, a.message_ref, a.primary_source
  from (` + relServiceAlert + `) a
  where a.source_ref = any($2) and ` + "a.display_class <> 'withhold' and (a.audience = 'public' or " + ownKeyOn + ")" + `
    and ` + "{live}" + ` and ` + "{inforce}" + `
), o as (
  select f.alert_id, f.header, f.description, f.cause, f.effect, f.url, f.active_from, f.active_to, f.line_names, f.district_codes, f.state_codes, f.placed_by, f.dedupe_key, f.source_ref, f.changed_at, f.message_ref, f.primary_source,
         (not f.primary_source and exists (
           select 1 from in_force g where g.primary_source
              and (g.dedupe_key = f.dedupe_key or (f.message_ref is not null and g.message_ref = f.message_ref)))) as duplicate
  from in_force f
  where ($3::text is null
         or exists (select 1 from unnest(f.district_codes) k where k like $3::text || '%' or (length($3::text) > 5 and $3::text like k || '%'))
         or (f.placed_by = 'network' and length($3::text) = 2 and $3::text = any(f.state_codes)))
    and ($4::text is null or exists (select 1 from unnest(f.line_names) n where upper(regexp_replace(n, '\s+', '', 'g')) = $4::text))
)`

// serviceAlerts reads at most $5 of the region's alerts, duplicates left
// out: stop alerts first, then route, then network, each newest first.
var serviceAlerts = namedOpaque("api_service_alerts", `with `+alertsCTE+`
select o.alert_id, o.header, o.description, o.cause, o.effect, o.url, o.active_from, o.active_to,
       o.line_names, o.placed_by, o.changed_at, o.source_ref
from o where not o.duplicate
order by case o.placed_by when 'stop' then 0 when 'route' then 1 else 2 end, o.active_from desc nulls last, o.alert_id
limit $5`, "timestamp with time zone", "text[]", "text", "text", "bigint")

// alertsSummary reads whether a publication of the families was alive to
// ask (an open alert of one), the region's alerts in force less the
// duplicates, the duplicates left out, and the families of every row
// counted, as the platform credits them.
var alertsSummary = namedOpaque("api_alerts_summary", `with `+alertsCTE+`
select exists (select 1 from (`+relServiceAlert+`) a where a.source_ref = any($2) and `+alertLive("a", "$1")+`),
       (count(*) filter (where not o.duplicate))::int, (count(*) filter (where o.duplicate))::int,
       coalesce(array_agg(distinct o.source_ref order by o.source_ref), '{}')
from o where $5::int >= 0 -- $5, the limit, is the list's alone`, "timestamp with time zone", "text[]", "text", "text", "integer")

var alertsCTE = strings.NewReplacer("{live}", alertLive("a", "$1"), "{inforce}", alertInForce("a", "$1")).Replace(regionAlerts)

// alertsCoverage reads the alerts coverage of the area's Land
// (relAlertsCoverage).
var alertsCoverage = named("api_alerts_coverage", relAlertsCoverage, "text", "timestamptz", "text[]")

// areaPunctualitySnapshot reads the punctuality of the area $1, of the
// families $2, current and previous window, from the newest snapshot of
// every area's punctuality (domains.transit_punctuality, viafrei-database
// 0397), which the platform computes once a
// minute from the DELFI Trip Updates delays with the platform's definition
// (relTransitPunctuality) at one instant, snapshot_at, for both windows. It
// answers one row while a snapshot is held: its instant and age, and the
// area's row of each window (null when the window has none). The rule of
// relTransitPunctuality is kept at read: a row with no trip observed,
// untimed or skipping is no row, a source the contract rules exclude is
// none, and permitted. Only the newest snapshot's rows are read: an open
// row of an older one (a run that could not close it) never reads as
// current. Each call re-counted every delay of the area's Land in the
// window, its cost following the service day (#507: 50 to 334 ms on prod,
// 2026-12-20/21); it reads a few rows.
//
//nolint:misspell // materialized is the SQL keyword
var areaPunctualitySnapshot = namedOpaque("api_area_punctuality_snapshot", `with s as materialized (
  select t.snapshot_at from domains.transit_punctuality t where t.closed_at is null order by t.snapshot_at desc limit 1
), p as (
  select distinct on (r.time_window) r.time_window, r.area_level, r.area_code, r.area_name, r.trips_observed, r.trips_late,
         r.trips_skipped_stop, r.trips_untimed, r.median_worst_delay_s, r.stops_seen, r.newest_at, r.source_ref
    from (select t.time_window, t.area_level, t.area_code, t.area_name, t.trips_observed, t.trips_late, t.trips_skipped_stop,
                 t.trips_untimed, t.median_worst_delay_s, t.stops_seen, t.newest_at, t.source_ref, coalesce(k.display_class, 'open') as display_class, coalesce(k.audience, 'public') as audience
            from s join domains.transit_punctuality t on t.snapshot_at = s.snapshot_at
            left join lateral (select k.excluded, k.audience, k.display_class from contract_source_rules k
                                where 'delfi_rt_tu' ~ k.pattern order by k.priority limit 1) k on true
           where t.closed_at is null and t.area_code = $1 and t.source_ref = any($2)
             and (t.trips_observed + t.trips_untimed + t.trips_skipped_stop) > 0 and not coalesce(k.excluded, false)) r
   where `+permitted("r")+`
   order by r.time_window, r.area_level
)
select s.snapshot_at, extract(epoch from now() - s.snapshot_at)::float8,
       c.area_level, c.area_code, c.area_name, c.trips_observed, c.trips_late, c.trips_skipped_stop, c.trips_untimed,
       c.median_worst_delay_s, c.stops_seen, c.newest_at, c.source_ref,
       v.trips_observed, v.trips_late
from s left join p c on c.time_window = 'current' left join p v on v.time_window = 'previous'`, "text", "text[]")

// areaTrips counts the trips observed at the stops whose official key starts
// with $1, and those more than $2 minutes late at one of them, of the
// families $3: the platform's region watch count.
var areaTrips = namedOpaque("api_area_trips", `select count(distinct t.trip_ref)::int, (count(distinct t.trip_ref) filter (where t.worst_delay_s > $2::int * 60))::int,
       max(t.observed_at), coalesce(min(t.source_ref), '')
from (`+tripDelaysOfLand(relTransitTripDelay)+`) t
where starts_with(t.area_code, $1) and t.source_ref = any($3) and `+permitted("t"), "text", "integer", "text[]")

// tripDelaysOfLand is the trip delays relation rel bound to the Land of the
// area $1 (landOfDelay); it panics at init when the relation no longer
// holds the one place the bound goes, so the bound is never dropped quietly.
func tripDelaysOfLand(rel string) string {
	const at = "WHERE d.source = 'delfi_rt_tu'::text AND"
	if n := strings.Count(rel, at); n != 1 {
		panic(fmt.Sprintf("store: the trip delays relation holds %q %d times, not once: the Land bound has no place", at, n))
	}
	return strings.Replace(rel, at, "WHERE "+landOfDelay+" = left($1::text, 2) AND "+at[len("WHERE "):], 1)
}

// landOfDelay is the Land of a Trip Updates delay d, as the delays' index
// of the Land and time keys it (its expression exactly, so the index is
// read): the area key's first two digits. An area's delays are its Land's,
// and the 30 minutes of every Land's delays were read and grouped to count
// one area's trips, 0.6 to 1.7 s on prod (2026-11-24).
const landOfDelay = `"left"(CASE WHEN ((d.stop_id ~* '^de:[0-9]+(:|$)'::text) AND (length(split_part(d.stop_id, ':'::text, 2)) = ANY (ARRAY[2, 3, 5, 8]))) THEN split_part(d.stop_id, ':'::text, 2) ELSE NULL::text END, 2)`

// lineInTimetable reads whether a line of the families $2 may be read at all
// (a timetable to ask), and the families whose line of the folded name $1
// is in their timetable.
var lineInTimetable = namedOpaque("api_line_in_timetable", `select exists (select 1 from (`+relTransitLine+`) l where l.source_ref = any($2) and `+permitted("l")+`),
       coalesce((select array_agg(distinct l.source_ref order by l.source_ref) from (`+relTransitLine+`) l
                  where upper(regexp_replace(l.line_name, '\s+', '', 'g')) = $1::text and l.source_ref = any($2) and `+permitted("l")+`), '{}')`, "text", "text[]")

// punctualityFamily is the family an area's punctuality is read under: the
// DELFI Trip Updates as the register publishes them (tripUpdatesFamily),
// like a board's figures and an area's trip delays. The relation stamped the
// licence's id, a family no key holds where the source owns its licence's
// row, so every area answered no punctuality though the rows were held
// (Hamburg, Köln and every Land on prod, 2026-11-27). It was held back while
// the read counted all sixteen Länder (2 to 6 s); bound to the area's Land
// (punctualityOfArea) it takes 26 to 55 ms.
const punctualityFamily = "tripupdates"

// Disruptions reads the alerts and the punctuality q asks for
// (features.Disruptions).
// An area's punctuality is read after, in a transaction of its own on the
// rare reads' own pool (areaPunctualityOf): it reads its own snapshot, not
// the alerts' and line's, and the request's permit of their read is given
// back before it waits at the rare reads' gate.
func (s *Store) Disruptions(ctx context.Context, q transit.DisruptionQuery, families []string) (transit.Disruptions, error) {
	out, err := s.disruptions(ctx, q, families)
	if err != nil || q.Area == "" {
		return out, err
	}
	out.Punctuality, err = s.areaPunctualityOf(ctx, q.Area, families)
	return out, err
}

// areaPunctualityOf reads the punctuality of area, of the families, with
// the window before it when it observed a trip, from the newest snapshot
// (areaPunctualitySnapshot); nil when none. A snapshot older than
// db.punctuality_snapshot_max_age, or none at all, answers no figures, as an
// area with none does, and is logged with its age: the figures would be of
// another moment than the answer's. It runs on the rare reads' own pool
// (onRare): a few calls a minute.
func (s *Store) areaPunctualityOf(ctx context.Context, area string, families []string) (*transit.Punctuality, error) {
	return ReadValue(onRare(ctx), s, func(ctx context.Context, tx pgx.Tx) (*transit.Punctuality, error) {
		var (
			r  punctualityRow
			at time.Time
			ag float64
		)
		err := runRow(ctx, tx, areaPunctualitySnapshot, area, families).Scan(&at, &ag, &r.level, &r.code, &r.name, &r.observed, &r.late,
			&r.skipping, &r.untimed, &r.median, &r.stops, &r.newest, &r.family, &r.prevObserved, &r.prevLate)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			s.log.Warn("punctuality: no snapshot is held, so no area answers punctuality figures (domains.transit_punctuality has no open row)",
				slog.String("area", area))
			return nil, nil
		case err != nil:
			return nil, err
		}
		if age := time.Duration(ag * float64(time.Second)); age > s.punctualityMaxAge {
			s.log.Warn("punctuality: the snapshot is stale, so the area answers no punctuality figures",
				slog.String("area", area), slog.Time("snapshot_at", at.UTC()), slog.Int64("age_s", int64(age/time.Second)),
				slog.Int64("max_age_s", int64(s.punctualityMaxAge/time.Second)))
			return nil, nil
		}
		return r.punctuality(), nil
	})
}

// punctualityRow is a row of areaPunctualitySnapshot past its instant and
// age: the area's current window (all null when it has none) and its
// previous window's counts (null when it has none).
type punctualityRow struct {
	level, code, name, family                        *string
	observed, late, skipping, untimed, median, stops *int
	newest                                           *time.Time
	prevObserved, prevLate                           *int
}

// punctuality is the row's answer: nil when the current window has no row;
// the previous window only when it observed a trip.
func (r punctualityRow) punctuality() *transit.Punctuality {
	if r.level == nil {
		return nil
	}
	p := &transit.Punctuality{AreaLevel: *r.level, AreaCode: *r.code, AreaName: r.name, TripsObserved: *r.observed, TripsLate: *r.late,
		TripsSkipping: *r.skipping, TripsUntimed: *r.untimed, MedianWorstDelay: r.median, StopsSeen: *r.stops, ObservedAt: r.newest, Family: *r.family}
	if r.prevObserved != nil && *r.prevObserved > 0 {
		p.Previous = &transit.PunctualityWindow{TripsObserved: *r.prevObserved, TripsLate: *r.prevLate}
	}
	return p
}

// punctualitySnapshotAge reads how old the newest snapshot of the areas'
// punctuality is, in seconds; null when none is held.
var punctualitySnapshotAge = namedOpaque("api_punctuality_snapshot_age",
	`select extract(epoch from now() - max(t.snapshot_at))::float8 from domains.transit_punctuality t where t.closed_at is null`)

// PunctualitySnapshot reports whether the newest snapshot of the areas'
// punctuality is held and no older than db.punctuality_snapshot_max_age,
// and its age (health.Punctuality, a readiness detail).
func (s *Store) PunctualitySnapshot(ctx context.Context) (fresh bool, age time.Duration, err error) {
	ageS, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (*float64, error) {
		var a *float64
		err := runRow(ctx, tx, punctualitySnapshotAge).Scan(&a)
		return a, err
	})
	if err != nil || ageS == nil {
		return false, 0, err
	}
	age = time.Duration(*ageS * float64(time.Second))
	return age <= s.punctualityMaxAge, age, nil
}

// disruptions is Disruptions but for the area's punctuality.
func (s *Store) disruptions(ctx context.Context, q transit.DisruptionQuery, families []string) (transit.Disruptions, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (transit.Disruptions, error) {
		var out transit.Disruptions
		args := []any{q.Now, families, nullText(q.Area), nullText(q.Line), q.Limit}
		if err := runRow(ctx, tx, alertsSummary, args...).Scan(&out.AlertsChecked, &out.AlertsTotal, &out.AlertsDuplicates, &out.AlertFamilies); err != nil {
			return out, err
		}
		rows, _ := run(ctx, tx, serviceAlerts, args...)
		alerts, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (transit.Alert, error) {
			var a transit.Alert
			err := r.Scan(&a.ID, &a.Header, &a.Description, &a.Cause, &a.Effect, &a.URL, &a.ActiveFrom, &a.ActiveTo,
				&a.Lines, &a.PlacedBy, &a.ChangedAt, &a.Family)
			return a, err
		})
		if err != nil {
			return out, err
		}
		out.Alerts = alerts
		if q.Line != "" {
			var l transit.LineCheck
			if err := runRow(ctx, tx, lineInTimetable, q.Line, families).Scan(&l.Checked, &l.Families); err != nil {
				return out, err
			}
			l.InTimetable = len(l.Families) > 0
			out.Line = &l
		}
		if q.Area == "" {
			return out, nil
		}
		cov := transit.AlertsCoverage{LookbackDays: transit.AlertsLookbackDays, Covered: len(alerts) > 0,
			Lands: []transit.LandCoverage{{Land: transit.LandOf(q.Area)}}}
		since := q.Now.Add(-time.Duration(transit.AlertsLookbackDays) * 24 * time.Hour)
		if err := runRow(ctx, tx, alertsCoverage, q.Area, since, families).Scan(&cov.Lands[0].Land, &cov.Lands[0].AlertsSeen, &cov.Lands[0].LastSeenAt); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return out, err
		}
		cov.Covered = cov.Covered || cov.Lands[0].AlertsSeen > 0
		out.Coverage = &cov
		for _, f := range families {
			if f == punctualityFamily {
				out.PunctualityRead = append(out.PunctualityRead, f)
			}
		}
		if q.LateOverMin <= 0 {
			return out, nil
		}
		var (
			c  transit.TripCount
			at *time.Time
		)
		if err := runRow(ctx, tx, areaTrips, q.Area, q.LateOverMin, families).Scan(&c.Observed, &c.Late, &at, &c.Family); err != nil {
			return out, err
		}
		if c.Observed > 0 {
			c.ObservedAt = at.UTC()
			out.Trips = &c
		}
		return out, nil
	})
}

// areaBound is the punctuality relation rel read from the Land of the area
// $1 alone (punctualityOfArea) in place of the view of every Land; it
// panics at init when rel no longer reads the view once.
func areaBound(rel string) string {
	const view = "FROM transit_punctuality_area_live p"
	if n := strings.Count(rel, view); n != 1 {
		panic(fmt.Sprintf("store: the punctuality relation reads %q %d times, not once: the area bound has no place", view, n))
	}
	return strings.Replace(rel, view, "FROM ("+punctualityOfArea+") p", 1)
}

// punctualityOfArea is the platform's punctuality of every area
// (transit_punctuality_area_live, its definition at schema head 348) with
// its Länder bound to the one the area $1 lies in (the first two digits of
// its key; every Land for the nation, 'de'): the view counts each Land in
// its own lateral read and derives its Kreise and cities from that Land's
// alone, so one Land's rows are the view's rows of that Land. The view
// counted all sixteen in a materialised CTE no area filter reached, 2.9 to
// 9.6 s on prod for Berlin; bound, 26 to 55 ms (2026-11-25).
var punctualityOfArea = landsOfArea(punctualityView)

// landsOfArea binds the Länder of the punctuality definition def to the area
// $1; it panics at init when def no longer lists the sixteen Länder once,
// so the bound is never dropped quietly.
func landsOfArea(def string) string {
	const all = "( VALUES ('01'::text), ('02'::text), ('03'::text), ('04'::text), ('05'::text), ('06'::text), ('07'::text), ('08'::text), ('09'::text), ('10'::text), ('11'::text), ('12'::text), ('13'::text), ('14'::text), ('15'::text), ('16'::text)) l(land)"
	if n := strings.Count(def, all); n != 1 {
		panic(fmt.Sprintf("store: the punctuality definition lists the Länder %d times, not once: the area bound has no place", n))
	}
	return strings.Replace(def, all, `unnest(CASE WHEN $1::text = 'de'::text
               THEN ARRAY['01'::text, '02'::text, '03'::text, '04'::text, '05'::text, '06'::text, '07'::text, '08'::text,
                          '09'::text, '10'::text, '11'::text, '12'::text, '13'::text, '14'::text, '15'::text, '16'::text]
               ELSE ARRAY["left"($1::text, 2)] END) l(land)`, 1)
}
