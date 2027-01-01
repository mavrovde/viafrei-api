package store

import "github.com/mavrovde/viafrei-api/internal/domain/roads"

// twinOf is the publisher's id of the row that the road event e repeats: the
// one its own payload (p) names, for a source of placed, or its twin by the
// location register's node, for one of linked (answers.Copies); null for a
// row that repeats none, or one whose family is none of families for the key
// (messagesGiven).
func twinOf(p, placed, linked, families string) string {
	return `(case when e.feed_key = any(` + placed + `::text[]) then ` + p + ` ->> 'twinOf'
               when e.feed_key = any(` + linked + `::text[]) then (
           select o.publication_id from road_event_twins l
             join road_events o on o.id = l.origin_id and o.deleted_at is null and o.closed_at is null and ` + messagesGiven("o", families) + `
            where l.twin_id = e.id) end)`
}

// copied is whether the message m0 of a road's repeats one of the same road's
// messages (m0) of a source it copies: $16 the copying sources, $17 of whom
// each is a copy, $18 how it is told (answers.Copies). Each half is one hashed
// list of (source, id).
const copied = `((m0.feed_key, m0.publication_id) in (
           select c.f, o2.publication_id from m0 o2 join unnest($16::text[], $17::text[], $18::text[]) c(f, o, b) on c.o = o2.feed_key where c.b <> 'place')
         or (m0.feed_key, coalesce(m0.twin_of, '')) in (
           select c.f, o2.publication_id from m0 o2 join unnest($16::text[], $17::text[], $18::text[]) c(f, o, b) on c.o = o2.feed_key where c.b <> 'id'))`

// operatorWorks are the works the operator lists on a road (m), each by the
// publisher's number (worksNumber, without the Land: the road is asked whole),
// with the start it states, absent for one marked as future that states none,
// and whether it closes the road.
const operatorWorks = `(select jsonb_agg(distinct jsonb_strip_nulls(jsonb_build_object('number', regexp_replace(w.ext_id, '(--|#).*$', ''),
           'starts', coalesce(w.starts_at, case when not w.future then w.observed_at end), 'closes', w.kind = 'closure' or coalesce(w.is_blocked, '') = 'true'))) from m w)`

// copiedByNumber is whether the message m0 of a road's status repeats a works
// the operator lists there ($20, operatorWorks): one of a source that is told to
// repeat the operator by the works' number ($16 to $18). As in every list of
// situations (copiesIn), nothing graver and nothing in force hides behind it: a
// closure, now or ahead, stays beside works that close nothing, and a works
// begun beside one that begins later.
const copiedByNumber = `exists (select from unnest($16::text[], $17::text[], $18::text[]) c(f, o, b), jsonb_to_recordset($20::jsonb) w(number text, starts timestamptz, closes boolean)
           where c.f = m0.feed_key and c.o = '` + roads.MotorwayFamily + `' and c.b = 'number' and w.number = regexp_replace(m0.publication_id, '(--|#).*$', '')
             and (w.closes or not (coalesce(m0.type_closes, false) or coalesce(m0.closes_text, false) or m0.closure_ahead_from is not null))
             and w.starts <= greatest($2::timestamptz, case when m0.valid_windows is not null and not m0.valid_windows @> $2::timestamptz
               then (select min(lower(x)) from unnest(m0.valid_windows) x where lower(x) > $2::timestamptz) else m0.overall_start end))`
