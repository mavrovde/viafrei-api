package store

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
)

// stateWarnings are the warnings of the families ($1) in force at $2 in the
// Land $3, one row per event, as the platform's Land page reads them: of the
// Gemeinde and coast or district cells (ids 8… and 7…) with an area, at level
// 1 or above, the Land the cell's own key (digits 2 and 3); the highest
// level, the warnings by identifier, the cells, the latest end. Worst first,
// then by event. A warning is open (neither closed nor deleted) and has
// begun; the live cell index holds the open ones.
var stateWarnings = named("api_state_warnings", `
select w.event, max(w.level::int)::int, count(distinct w.identifier)::int, count(distinct w.warncell_id)::int,
       max(w.valid_to), array_agg(distinct `+warningFamily("w", "$4")+` order by `+warningFamily("w", "$4")+`)
`+stateWarningsOf("$4")+`
group by w.event
order by 2 desc, 1`, "text[]", "timestamptz", "text", "jsonb")

// stateWarningsOf are the warnings stateWarnings counts, aliased w: those
// of warningsInForceOf in the Land $3.
func stateWarningsOf(names string) string {
	return warningsInForceOf(names) + `
  and substring(w.warncell_id from 2 for 2) = (select $3::text)`
}

// warningsInForceOf are the warnings of the families ($1) in force at $2
// that a Land page or the live map counts, aliased w: open, begun and not
// ended, with an area, of a Gemeinde or a coast or district cell (ids 8…
// and 7…, whose digits 2 to 6 are the Kreis's key), at level 1 or above.
func warningsInForceOf(names string) string {
	return warningsOpenOf(names) + `
  and w.valid_from <= (select $2::timestamptz)`
}

// warningsOpenOf are the warnings of warningsInForceOf, begun or not.
func warningsOpenOf(names string) string {
	return `from domains.weather_warnings w
where w.closed_at is null and w.valid_from is not null and w.geom is not null
  and ` + warningOfFamilies("w", "$1", names) + `
  and (w.valid_to is null or w.valid_to > (select $2::timestamptz))
  and left(w.warncell_id, 1) in ('7', '8')
  and w.level::int >= 1`
}

// stateEventsEnglish are the DWD's own English names of the events
// stateWarnings lists, one row per German event that has one: the event of
// the newest English warning issued under the same event code (EC_II), read
// only while the English source is among the families ($1), as the
// warnings at a point read the English texts (warningEnglish).
var stateEventsEnglish = named("api_state_events_english", `
select w.event, e.event, e.family
from (select w.event, min(w.event_code_ii) as ii
      `+stateWarningsOf("$4")+`
      group by w.event) w
join lateral (select e.event, `+warningFamily("e", "$4")+` family from domains.weather_warnings_en e
  where e.closed_at is null and `+warningOfFamilies("e", "$1", "$4")+` and e.event_ii = w.ii and coalesce(e.event, '') <> '' order by e.sent_at desc nulls last, e.event limit 1) e on true
where w.event is not null
order by 1`, "text[]", "timestamptz", "text", "jsonb")

// StateEventsEnglish returns the DWD's English name of each event the
// Land's warnings in force at now name, by its German name, with the family
// it comes from; none while the English source is not among the
// families (features.StateWarnings).
func (s *Store) StateEventsEnglish(ctx context.Context, land string, families []string, now time.Time) (map[string]weather.EventName, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[string]weather.EventName, error) {
		rows, _ := run(ctx, tx, stateEventsEnglish, families, now, land, s.sourceNames())
		out := map[string]weather.EventName{}
		var (
			de string
			en weather.EventName
		)
		_, err := pgx.ForEachRow(rows, []any{&de, &en.Name, &en.Family}, func() error {
			out[de] = en
			return nil
		})
		return out, err
	})
}

// StateWarnings returns the warnings of the families in force at now in the
// Land, one per event (features.States).
func (s *Store) StateWarnings(ctx context.Context, land string, families []string, now time.Time) ([]weather.StateWarning, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]weather.StateWarning, error) {
		rows, _ := run(ctx, tx, stateWarnings, families, now, land, s.sourceNames())
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (weather.StateWarning, error) {
			var w weather.StateWarning
			return w, r.Scan(&w.Event, &w.Level, &w.Notices, &w.Cells, &w.Until, &w.Families)
		})
	})
}

// stateAlerts are the service alerts of the families ($1) in force at $2
// (the published periods, none meaning always) that name a stop, with the
// message each belongs to and the Länder of the districts their stops lie
// in, of the messages touching the Land $3, as the platform's Land page reads
// them, of a live publication only (liveAlert). Rows sharing a dedupe key
// are one message; its key is the row of the primary family (the realtime
// alerts) where one carries it, and every family carrying it is listed. An
// alert whose publisher restricts it (confidentiality other than
// noRestriction) is withheld, row by row.
var stateAlerts = named("api_state_alerts", stateAlertsOfEvery+`
where k.message_key in (select m.message_key from k m where (select $3::text) = any(m.lands))
order by k.message_key, k.alert_id`, "text[]", "timestamptz", "text")

// stateAlertsEvery are stateAlerts of every Land, the rows of each message
// naming the Länder its stops lie in: the kept read every Land is answered
// from (#402), each Land's messages picked by transit.StateAlertsOf as the
// Land's own statement picks them.
var stateAlertsEvery = named("api_state_alerts_every", stateAlertsOfEvery+`
order by k.message_key, k.alert_id`, "text[]", "timestamptz")

// stateAlertsOfEvery is the alert rows of stateAlerts before the Land picks
// its messages.
//
//nolint:misspell // materialized is the SQL keyword
var stateAlertsOfEvery = `
with f as materialized (
  select a.source_feed || ':' || a.alert_id as alert_id, a.header, a.active_to, coalesce(a.line_names, '{}') as line_names,
         a.dedupe_key, a.source_feed as source_ref,
         array(select distinct left(k, 2) from unnest(a.kreise) k where k ~ '^[0-9]{5}$' order by 1) as lands
  from delfi_service_alerts a
  left join feed_checks c on c.feed_key = a.source_feed
  where a.closed_at is null and a.source_feed = any((select $1::text[])::text[])
    and coalesce(a.confidentiality, 'noRestriction') = 'noRestriction'
    and cardinality(a.kreise) > 0 and ` + liveAlert("(select $2::timestamptz)") + `
    and (jsonb_array_length(coalesce(a.active_periods, '[]'::jsonb)) = 0
         or exists (select 1 from jsonb_array_elements(a.active_periods) p
                     where (p->>'start' is null or (p->>'start')::timestamptz <= (select $2::timestamptz))
                       and (p->>'end' is null or (p->>'end')::timestamptz > (select $2::timestamptz))))
), k as (
  select o.alert_id, o.header, o.active_to, o.line_names, o.lands,
         coalesce((select g.alert_id from f g where g.dedupe_key = o.dedupe_key
                    order by (g.source_ref <> 'delfi_rt_sa'), g.source_ref, g.alert_id limit 1), o.alert_id) as message_key,
         coalesce((select array_agg(distinct g.source_ref order by g.source_ref) from f g where g.dedupe_key = o.dedupe_key),
                  array[o.source_ref]) as carried_by
  from f o
)
select k.alert_id, k.header, k.active_to, k.line_names, k.message_key, k.carried_by, k.lands
from k
`

// liveAlert is the platform's gate on the alert row a, its publication's
// check c, at the instant at: its publication alive (its last check within
// three of its cadences, 600 s when it states none, or its refresh paused
// after a check), and a row of the secondary publication delivered again
// within the last day (absence never closes one). It is alertLive over the
// base rows (merge note: one helper once the service alert reads share it).
func liveAlert(at string) string {
	return `(c.checked_at is not null and (coalesce(c.paused, false) or c.checked_at >= ` + at +
		` - make_interval(secs => 3 * coalesce(nullif(c.cadence_s, 0), 600))))
  and (a.source_id = 'delfi_rt_sa' or a.last_seen_at > ` + at + ` - interval '86400 seconds')`
}

// StateAlerts returns the alert rows of the messages in force at now whose
// stops lie in the Land, of the families (features.States); the caller folds
// them per message (transit.StateAlertsOf).
//
// With WithKeeper, the rows come from the kept read of every Land for the
// families (#402) while it holds one, as of that read (readAt; zero when
// read now), without the rows whose end has passed by now: the caller picks
// the Land's messages from them (transit.StateAlertsOf).
func (s *Store) StateAlerts(ctx context.Context, land string, families []string, now time.Time) (rows []transit.StateAlertRow, readAt time.Time, err error) {
	if r, ok := s.keptStateAlerts(ctx, families, func(ctx context.Context, now time.Time) ([]transit.StateAlertRow, error) {
		return s.stateAlertsAt(ctx, stateAlertsEvery, families, now)
	}); ok {
		return alertsInForce(r.v, now), r.at, nil
	}
	rows, err = liveOnce(ctx, s, "state_alerts", []string{land, familiesKey(families)}, func(ctx context.Context) ([]transit.StateAlertRow, error) {
		return s.stateAlertsAt(ctx, stateAlerts, families, now, land)
	})
	return slices.Clone(rows), time.Time{}, err
}

// alertsInForce are the rows of a kept read still in force at now: a row
// whose end (Until) has passed since the read is never answered. Only Until
// (active_to) is cut again; whether one of its active periods is still in
// force, and the rest of the row, is as of the read, at most one kept read
// old.
func alertsInForce(rows []transit.StateAlertRow, now time.Time) []transit.StateAlertRow {
	out := make([]transit.StateAlertRow, 0, len(rows))
	for _, r := range rows {
		if r.Until == nil || r.Until.After(now) {
			out = append(out, r)
		}
	}
	return out
}

// stateAlertsAt reads the alert rows of stmt (stateAlerts, or stateAlertsEvery
// without a Land) at now.
func (s *Store) stateAlertsAt(ctx context.Context, stmt stmt, families []string, now time.Time, land ...any) ([]transit.StateAlertRow, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]transit.StateAlertRow, error) {
		rows, _ := run(ctx, tx, stmt, append([]any{families, now}, land...)...)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (transit.StateAlertRow, error) {
			var a transit.StateAlertRow
			return a, r.Scan(&a.ID, &a.Header, &a.Until, &a.Lines, &a.MessageKey, &a.CarriedBy, &a.Lands)
		})
	})
}
