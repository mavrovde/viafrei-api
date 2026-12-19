package store

import (
	"context"
	"errors"
	"fmt"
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

// areaPunctuality reads the punctuality of the area $1, of the families $2,
// from the Land of the area alone (areaBound).
var areaPunctuality = namedOpaque("api_area_punctuality", `select p.area_level, p.area_code, p.area_name, p.trips_observed, p.trips_late, p.trips_skipped_stop, p.trips_untimed,
       p.median_worst_delay_s, p.stops_seen, p.observed_at, p.source_ref
from (`+areaBound(relTransitPunctuality)+`) p
where p.area_code = $1 and p.source_ref = any($2) and `+permitted("p")+`
order by p.area_level
limit 1`, "text", "text[]")

// areaPunctualityPrevious reads the trips observed and late of the area $1,
// of the families $2, over the window before the one areaPunctuality reads
// (previousWindow), from the same reports: the trend's earlier count.
var areaPunctualityPrevious = namedOpaque("api_area_punctuality_previous", `select p.trips_observed, p.trips_late
from (`+strings.Replace(areaBound(relTransitPunctuality), punctualityOfArea, previousWindow(punctualityOfArea), 1)+`) p
where p.area_code = $1 and p.source_ref = any($2) and `+permitted("p")+`
order by p.area_level
limit 1`, "text", "text[]")

// areaPunctualityOfKreis and areaPunctualityPreviousOfKreis are
// areaPunctuality and areaPunctualityPrevious for an area that is a Kreis or
// a kreisfreie Stadt (a five-digit key), its Land's delays narrowed to the
// trips that call in it (kreisOfArea).
var (
	areaPunctualityOfKreis = namedOpaque("api_area_punctuality_kreis", `select p.area_level, p.area_code, p.area_name, p.trips_observed, p.trips_late, p.trips_skipped_stop, p.trips_untimed,
       p.median_worst_delay_s, p.stops_seen, p.observed_at, p.source_ref
from (`+strings.Replace(areaBound(relTransitPunctuality), punctualityOfArea, kreisOfArea(punctualityOfArea), 1)+`) p
where p.area_code = $1 and p.source_ref = any($2) and `+permitted("p")+`
order by p.area_level
limit 1`, "text", "text[]")
	areaPunctualityPreviousOfKreis = namedOpaque("api_area_punctuality_previous_kreis", `select p.trips_observed, p.trips_late
from (`+strings.Replace(areaBound(relTransitPunctuality), punctualityOfArea, kreisOfArea(previousWindow(punctualityOfArea)), 1)+`) p
where p.area_code = $1 and p.source_ref = any($2) and `+permitted("p")+`
order by p.area_level
limit 1`, "text", "text[]")
)

// punctualityOf is the punctuality statement, current or previous window,
// for the area: the Kreis twin for a five-digit key.
func punctualityOf(area string, previous bool) stmt {
	switch kreis := len(area) == 5; {
	case kreis && previous:
		return areaPunctualityPreviousOfKreis
	case kreis:
		return areaPunctualityOfKreis
	case previous:
		return areaPunctualityPrevious
	default:
		return areaPunctuality
	}
}

// kreisOfArea narrows the area-bound punctuality definition def to the
// Kreis $1 (a five-digit key): the Land's delays are read only for the trips
// with a delay in the Kreis, under the same filters and window, and the
// city and district names only for its key. A Kreis's row counts its
// trips' delays in the Kreis, each trip's whole-trip figures (t: untimed)
// over the trip's every delay in the Land, and its own stops, all of which
// the narrowing keeps, so it is the same row;
// the Land's and the other Kreise's rows, which the narrowing changes, are
// never the answer for a five-digit area. The whole Land was read for one
// Kreis: 38 622 delays of Bayern for München, 209 ms; narrowed, 60 ms, and
// 4.7 s to 0.9 s over 43 Kreise with the same rows (prod, 2026-12-17). It
// panics at init when def no longer reads its delays, or its names, once,
// so the narrowing is never dropped quietly.
func kreisOfArea(def string) string {
	const (
		delays = " d0\n                          WHERE "
		end    = "\n                        ), tk AS ("
		land   = ", 2) = l.land AND "
	)
	if strings.Count(def, delays) != 1 || !strings.Contains(def[:strings.Index(def, delays)], "FROM ") {
		panic("store: the punctuality definition does not read its delays once: the Kreis has no place")
	}
	head := def[:strings.Index(def, delays)]
	table := head[strings.LastIndex(head, "FROM ")+len("FROM "):]
	from := "FROM " + table + delays
	where := def[strings.Index(def, from)+len(from):]
	where = where[:max(strings.Index(where, end), 0)]
	if strings.Count(where, land) != 1 {
		panic("store: the punctuality definition's delays are not bound to the Land once: the Kreis has no place")
	}
	trips := strings.ReplaceAll(strings.Replace(where, land, ", 5) = $1::text AND ", 1), "d0.", "d1.")
	def = strings.Replace(def, from+where, from+where+"\n AND d0.trip_id IN (SELECT d1.trip_id FROM "+table+" d1 WHERE "+trips+")", 1)
	for _, names := range [][2]string{
		{"g.admin_code ~ '^[0-9]{5}000$'::text\n", "g.admin_code ~ '^[0-9]{5}000$'::text AND g.admin_code = $1::text || '000'\n"},
		{"g.admin_code ~ '^[0-9]{5}$'::text\n", "g.admin_code ~ '^[0-9]{5}$'::text AND g.admin_code = $1::text\n"},
	} {
		if strings.Count(def, names[0]) != 1 {
			panic("store: the punctuality definition does not read its city and district names once: the Kreis has no place")
		}
		def = strings.Replace(def, names[0], names[1], 1)
	}
	return def
}

// previousWindow is the punctuality definition def over the 30 minutes
// before its own (now less 60 to now less 30 minutes); it panics at init
// when def no longer reads its window once, so the shift is never dropped
// quietly.
func previousWindow(def string) string {
	const window = "d0.observed_at >= (now() - '00:30:00'::interval) AND d0.observed_at <= now()"
	if n := strings.Count(def, window); n != 1 {
		panic(fmt.Sprintf("store: the punctuality definition reads its window %d times, not once: the previous window has no place", n))
	}
	return strings.Replace(def, window, "d0.observed_at >= (now() - '01:00:00'::interval) AND d0.observed_at < (now() - '00:30:00'::interval)", 1)
}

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
// the window before it when it observed a trip; nil when none. It runs on
// the rare reads' own pool (onRare): a few calls a minute.
func (s *Store) areaPunctualityOf(ctx context.Context, area string, families []string) (*transit.Punctuality, error) {
	return ReadValue(onRare(ctx), s, func(ctx context.Context, tx pgx.Tx) (*transit.Punctuality, error) {
		rows, _ := run(ctx, tx, punctualityOf(area, false), area, families)
		ps, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (transit.Punctuality, error) {
			var p transit.Punctuality
			err := r.Scan(&p.AreaLevel, &p.AreaCode, &p.AreaName, &p.TripsObserved, &p.TripsLate, &p.TripsSkipping, &p.TripsUntimed,
				&p.MedianWorstDelay, &p.StopsSeen, &p.ObservedAt, &p.Family)
			return p, err
		})
		if err != nil || len(ps) == 0 {
			return nil, err
		}
		p := &ps[0]
		var w transit.PunctualityWindow
		switch err := runRow(ctx, tx, punctualityOf(area, true), area, families).Scan(&w.TripsObserved, &w.TripsLate); {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return nil, err
		case w.TripsObserved > 0:
			p.Previous = &w
		}
		return p, nil
	})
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
