package store

import (
	"cmp"
	"strings"
)

// The road operator's messages are in one of two tables, and this file is the
// one place that knows which: autobahn_events holds them as snapshots (every
// message again at each reading, a road's newest reading is what stands), and
// road_events as state (one row a message, closed when it ends), under the
// family of the operator (autobahnFamily). Every reader takes them from
// operatorMessages, or from a sibling here for a past instant, in the columns
// of the snapshots.
//
// Exactly one of the two answers in a statement (operatorMoved), so no message
// is read twice. Once no snapshot is written any more, what reads
// autobahn_events and autobahn_sweeps goes: here each first arm and the two
// gates, and in the readers the text they hand in for it.

// operatorWindow is how long the last good reading of a road's messages stands
// (today's motorway read): a road not read since has none.
const operatorWindow = `interval '30 minutes'`

// operatorKinds are the lists the road operator publishes, as an SQL array.
const operatorKinds = `array['warning', 'roadworks', 'closure', 'closure_entry_exit']`

// operatorMoved is whether road_events holds the operator's messages: one is
// open there that was seen operatorLead after the newest snapshot, so not while
// the snapshots are still written and a row is there beside them. Until then
// the last snapshot stands, which it does longer than that (operatorWindow); a
// new snapshot is the way back at once. It names no row of the
// statement around it, so it is tested once, by one entry of the open
// messages' index by family, and the arm it rules out is never run. A read is
// written in one transaction, so the answer changes for all messages at once;
// until the first one the last snapshot stands as long as any does.
const operatorMoved = `(select exists (select from road_events g
        where g.feed_key = '` + autobahnFamily + `' and g.closed_at is null and g.deleted_at is null
          and g.last_seen_at > (select coalesce(max(gs.observed_at), '-infinity') from autobahn_sweeps gs) + ` + operatorLead + `))`

// operatorLead is how much later than the newest snapshot a message of
// road_events must have been seen for that table to have the operator's
// messages: two readings (operatorCadence), less than operatorWindow.
const operatorLead = `interval '10 minutes'`

// notOperators is whether the traffic message e is another's than the road
// operator's. The operator's are read from operatorMessages alone, never as
// the traffic messages of road_events too.
func notOperators(e string) string { return e + `.feed_key <> '` + autobahnFamily + `'` }

// snapshotColumns are the columns operatorMessages answers, of the snapshot a.
const snapshotColumns = `a.source, a.road, a.kind, a.ext_id, a.title, a.subtitle, a.abnormal_traffic_type, a.delay_s, a.extent, a.geom,
           a.geom::geometry place, a.raw, a.raw_hash, a.observed_at, a.land_code, a.is_blocked, a.derived_starts_at, a.derived_future, a.derived_site_key,
           a.states_validity, a.validity_at_write, a.validity_next_change`

// operatorSubtitle is the second line of the publisher's entry p (jsonb),
// trimmed as the snapshots' writer trimmed it.
func operatorSubtitle(p string) string {
	return `nullif(btrim(` + p + `->>'subtitle', e' \t\n\u000b\f\r\u00a0\u2009\u202f\u3000\ufeff'), '')`
}

// operatorDelay is the delay of the entry p in seconds; the publisher gives
// minutes, as a text or a number.
func operatorDelay(p string) string {
	return `round(substring(` + p + `->>'delayTimeValue' from '^\s*([-+]?[0-9]{1,7}(?:[.][0-9]{1,6})?)(?![0-9])')::numeric * 60)::int`
}

// operatorSite is the site key of the message r where no other message of the
// operator shares what it is printed by: no section copy of it can be there,
// so its own number is its site. Null for the few others, whose key each
// reader works out of the entry (autobahnSiteKey).
var operatorSite = `case when count(r.id) over (partition by r.road_number, r.event_type, regexp_replace(r.publication_id, '[.]de[0-9]+$', ''),
             r.payload->>'title', ` + operatorSubtitle("r.payload") + `) = 1 then md5(jsonb_build_array(r.road_number, r.event_type, r.publication_id)::text)::uuid end`

// unsited is the site key of a message whose reader asks for none.
const unsited = `null::uuid`

// withOperatorSites is the relation q, which holds operatorMessages once, with
// each message's site key (operatorSite).
func withOperatorSites(q string) string {
	return replaceOnce(q, `= 'true', `+unsited+`,`, `= 'true', `+operatorSite+`,`)
}

// operatorSiteAt is operatorSite by what the message said then (c.p).
var operatorSiteAt = strings.ReplaceAll(operatorSite, "r.payload", "c.p")

// stateColumns are snapshotColumns of the message r of road_events at now, its
// entry p and its site. Seen after now (a read written while the question was
// under way), it is as of now. Its validity windows give the verdict the
// snapshots' writer stored (valid_windows), and where they are not filled the
// readers ask the entry's words, unless it has none.
func stateColumns(p, site, now string) string {
	return strings.NewReplacer("{p}", p, "{site}", site, "{now}", now).Replace(`r.source_feed, r.road_number, r.event_type, r.publication_id, {p}->>'title', ` + operatorSubtitle("{p}") + `,
           {p}->>'abnormalTrafficType', ` + operatorDelay("{p}") + `, {p}->>'extent', r.geom::geography,
           r.geom, {p}, null::bytea, least(r.last_seen_at, {now}), r.land_code, null::boolean, r.overall_start, coalesce({p}->>'future', '') = 'true', {site},
           case when r.valid_windows is not null then true when ({p}->'description')::text like '%Zeiträumen gültig%' then null else false end,
           r.valid_windows @> least(r.last_seen_at, {now}),
           case when r.valid_windows is not null then coalesce((select min(b.at) from unnest(r.valid_windows) w(r), lateral (values (lower(w.r)), (upper(w.r))) b(at)
             where b.at > least(r.last_seen_at, {now})), 'infinity') end`)
}

// operatorAsked is what a reader asks of operatorMessages.
type operatorAsked struct {
	// now is the instant of the read, and window how long before it a message
	// may have been seen last ("" for operatorWindow).
	now, window string
	// from and where are what is read of the snapshots, as a ("" for every row
	// of autobahn_events).
	from, where string
	// state are the conditions on the message r of road_events.
	state string
	// ended asks for the messages of road_events that ended in the window too,
	// as the snapshots before a road's newest still hold them.
	ended bool
	// sited gives a message its site key (operatorSite).
	sited bool
}

// operatorMessages is the relation of the road operator's messages as they
// stand, in the columns of snapshotColumns. Of road_events a message stands
// while it is open, was there by now and was seen in the window: a road, or one of its lists,
// that is not read keeps its messages that long and no other road's, as the
// last snapshot of a road did.
func operatorMessages(q operatorAsked) string {
	window, from, site := cmp.Or(q.window, operatorWindow), cmp.Or(q.from, `autobahn_events a`), unsited
	if q.sited {
		site = operatorSite
	}
	open := ` and r.closed_at is null`
	if q.ended {
		open = ``
	}
	return `(
    select ` + snapshotColumns + `
      from ` + from + `
     where not ` + operatorMoved + ` and ` + q.where + `
    union all
    select ` + stateColumns("r.payload", site, q.now) + `
      from road_events r
     where ` + operatorMoved + ` and r.feed_key = '` + autobahnFamily + `'` + open + ` and r.deleted_at is null
       and r.first_seen_at <= ` + q.now + ` and r.last_seen_at > ` + q.now + ` - ` + window + ` and ` + q.state + `)`
}

// seenWithin is whether the snapshot a was read in the window before now.
func seenWithin(now, window string) string {
	return `a.observed_at > ` + now + ` - ` + window + ` and a.observed_at <= ` + now
}

// operatorReadings are the roads of roads (text[]) with a message that stands
// at now, each with its newest reading (t).
func operatorReadings(roads, now string) string {
	return `
  select m.road, max(m.observed_at) as t
  from ` + operatorMessages(operatorAsked{now: now, where: `a.road = any(` + roads + `) and ` + seenWithin(now, operatorWindow),
		state: `r.road_number = any(` + roads + `)`}) + ` m
  group by m.road`
}

// operatorNewest is the newest reading of any road at now, null without one.
// The table that does not hold the messages is not read.
func operatorNewest(now string) string {
	return `
  select case when ` + operatorMoved + ` then (
           select max(least(r.last_seen_at, ` + now + `)) from road_events r
            where r.feed_key = '` + autobahnFamily + `' and r.closed_at is null and r.deleted_at is null and r.first_seen_at <= ` + now + `
              and r.last_seen_at > ` + now + ` - ` + operatorWindow + `)
         else (select max(a.observed_at) from autobahn_events a where ` + seenWithin(now, operatorWindow) + `) end as t`
}

// operatorReadingsAt are operatorReadings at the past instant at, of the
// messages as operatorMessagesAt has them.
func operatorReadingsAt(roads, at string) string {
	return `
  select m.road, max(m.observed_at) as t
  from ` + operatorMessagesAt(at, `autobahn_events a`, `a.road = any(`+roads+`) and `+seenWithin(at, operatorWindow), `r.road_number = any(`+roads+`)`) + ` m
  group by m.road`
}

// snapshotsAt is whether the snapshots hold the past instant at: one was read
// in the window before it. It names no row of the statement around it.
func snapshotsAt(at string) string {
	return `(select exists (select from autobahn_events g where g.observed_at > ` + at + ` - ` + operatorWindow + ` and g.observed_at <= ` + at + `))`
}

// operatorSaid is the entry of the message r as the last change kept by at has
// it, null when none is kept.
func operatorSaid(r, at string) string {
	return `(select k.payload from road_event_ticks k where k.source_id = ` + r + `.source_id and k.publication_id = ` + r + `.publication_id
              and k.observed_at <= ` + at + ` order by k.observed_at desc limit 1)`
}

// operatorMessagesAt is operatorMessages at the past instant at, which the
// snapshots answer as long as they hold it. Of road_events a message stood
// then when it was there by then, was not closed by then and was seen in the
// window before or later, with what it said then: of a message changed since,
// the last content kept from before, else the one it has.
func operatorMessagesAt(at, from, where, state string) string {
	return `(
    select ` + snapshotColumns + `
      from ` + from + `
     where ` + snapshotsAt(at) + ` and ` + where + `
    union all
    select ` + stateColumns("c.p", operatorSiteAt, at) + `
      from road_events r
     cross join lateral (select case when r.updated_at > ` + at + ` then coalesce(` + operatorSaid("r", at) + `, r.payload) else r.payload end p offset 0) c
     where not ` + snapshotsAt(at) + ` and r.feed_key = '` + autobahnFamily + `' and r.deleted_at is null and r.first_seen_at <= ` + at + `
       and (r.closed_at is null or r.closed_at > ` + at + `) and r.last_seen_at > ` + at + ` - ` + operatorWindow + ` and ` + state + `)`
}

// operatorJamPlace is where the jam q (its road, title and subtitle) of the
// hour from q.last_h lay, and when it was seen last, of road_events: a message
// of it, open or closed, that was there in that hour. The hours of the
// snapshots find none here, and those after them none there.
var operatorJamPlace = `select r.geom::geography, least(coalesce(r.closed_at, r.last_seen_at), q.last_h + interval '1 hour')
  from road_events r
  where r.feed_key = '` + autobahnFamily + `' and r.deleted_at is null and road_ref_key(r.road_number) = road_ref_key(q.road) and r.road_number is not null
    and r.first_seen_at < q.last_h + interval '1 hour' and coalesce(r.closed_at, r.last_seen_at) >= q.last_h
    and r.payload->>'title' = q.title and ` + operatorSubtitle("r.payload") + ` is not distinct from q.subtitle
    and r.payload->>'abnormalTrafficType' is not null and r.geom is not null`

// operatorJamReadings are the readings of the last half hour before now of
// the jams q (their road, title, subtitle and number without its section, and
// their group grp) in road_events, as the snapshots' rows were: what each of a
// jam's messages said (its entry p) at its newest reading and at each one
// before it, operatorCadence apart. A message that was not there yet, or of
// which nothing that early is kept, has no such reading.
func operatorJamReadings(now string) string {
	return `
    select q.grp, s.at, c.p->>'extent' extent, ` + operatorDelay("c.p") + ` delay_s, r.publication_id ext_id
      from q
      join road_events r on r.road_number = q.road and r.payload->>'title' is not distinct from q.title
       and ` + operatorSubtitle("r.payload") + ` is not distinct from q.subtitle and regexp_replace(r.publication_id, '[.]de[0-9]+$', '') = q.stem
     cross join lateral (select max(g.last_seen_at) newest from road_events g
                          where g.feed_key = '` + autobahnFamily + `' and g.road_number = q.road and g.event_type = 'warning' and g.closed_at is null and g.deleted_at is null) t
     cross join generate_series(0, 5) i
     cross join lateral (select least(t.newest, ` + now + `) - i * ` + operatorCadence + ` as at) s
     cross join lateral (select case when i = 0 or r.updated_at <= s.at + interval '1 minute' then r.payload else ` + operatorSaid("r", "s.at + interval '1 minute'") + ` end p) c
     where ` + operatorMoved + ` and r.feed_key = '` + autobahnFamily + `' and r.closed_at is null and r.deleted_at is null and r.event_type = 'warning'
       and r.last_seen_at > ` + now + ` - ` + operatorWindow + ` and s.at > ` + now + ` - ` + operatorWindow + ` and r.first_seen_at <= s.at + interval '1 minute'
       and c.p->>'abnormalTrafficType' is not null`
}

// operatorCadence is the time between two readings of the operator's messages.
// A change is stamped as it is written, within a minute of its reading.
const operatorCadence = `interval '5 minutes'`
