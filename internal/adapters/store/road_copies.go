package store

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
