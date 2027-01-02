package store

import (
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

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

// wordsClose is whether the words of the traffic message e say that it closes the
// road, or, where they say nothing of it, its management type does: a closed lane
// or path, a limit of weight and a closure called off are none.
const wordsClose = `(regexp_replace(regexp_replace(regexp_replace(regexp_replace(regexp_replace(regexp_replace(regexp_replace(regexp_replace(regexp_replace(coalesce((select string_agg(v #>> '{}', ' ') from jsonb_path_query(e.payload, '$.situationRecord[*].generalPublicComment[*].comment.values.value."#text"') v), ''), '(?:[A-Za-zÄÖÜäöüß]*(?:streifen|spur)|(?<![A-Za-zÄÖÜäöüß])(?:(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)-\s*(?:/\s*|und\s+|oder\s+)?)?(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)(?:weg|steig))[A-Za-zÄÖÜäöüß]*sperrung', ' ', 'gi'), '(?<![A-Za-zÄÖÜäöüß])(?<!(?:und|oder|sowie)\s+(?:(?:der|die|das|den)\s+)?)(?:[A-Za-zÄÖÜäöüß]*(?:streifen|spur)|(?<![A-Za-zÄÖÜäöüß])(?:(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)-\s*(?:/\s*|und\s+|oder\s+)?)?(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)(?:weg|steig))[A-Za-zÄÖÜäöüß]*(?:\s*(?:und|oder|sowie)\s*(?:(?:der|die|das|den)\s+)?(?:[A-Za-zÄÖÜäöüß]*(?:streifen|spur)|(?<![A-Za-zÄÖÜäöüß])(?:(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)-\s*(?:/\s*|und\s+|oder\s+)?)?(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)(?:weg|steig))[A-Za-zÄÖÜäöüß]*)*(?:\s+(?:ist|sind|wird|werden|teilweise|zeitweise|jeweils|abschnittsweise|einseitig|kurzzeitig))*\s+gesperrt', ' ', 'gi'), '(?:voll)?sperrung(?:\s*/\s*[A-Za-zÄÖÜäöüß]+)?\s+(?:nur\s+)?(?:(?:des|der|von|einer|eines|zweier|für\s+den|für\s+die)\s+)?(?:(?:link|recht|mittler|äußer|inner|erst|zweit|dritt)(?:en|er|es|e)\s+)?(?:[A-Za-zÄÖÜäöüß]*(?:streifen|spur)|(?<![A-Za-zÄÖÜäöüß])(?:(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)-\s*(?:/\s*|und\s+|oder\s+)?)?(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)(?:weg|steig))[A-Za-zÄÖÜäöüß]*', ' ', 'gi'), '(?:^|(?<=[.;:!?\n]))\s*?(?:(?:der|die|das)\s+)?(?:(?:link|recht|mittler|äußer|inner|erst|zweit|dritt)(?:en|er|es|e)\s+)?(?:[A-Za-zÄÖÜäöüß]*(?:streifen|spur)|(?<![A-Za-zÄÖÜäöüß])(?:(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)-\s*(?:/\s*|und\s+|oder\s+)?)?(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)(?:weg|steig))[A-Za-zÄÖÜäöüß]*(?:\s*(?:,|und|oder|sowie)\s*(?:(?:der|die|das)\s+)?(?:[A-Za-zÄÖÜäöüß]*(?:streifen|spur)|(?<![A-Za-zÄÖÜäöüß])(?:(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)-\s*(?:/\s*|und\s+|oder\s+)?)?(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)(?:weg|steig))[A-Za-zÄÖÜäöüß]*)*(?:\s+(?:der|des)(?:\s+[A-Za-zÄÖÜäöüß]+){1,3})?\s+(?:ist|sind|wird|werden|bleibt|bleiben)\s(?:(?!(?<![A-Za-zÄÖÜäöüß])(?:ist|sind|wird|werden|bleibt|bleiben|(?:und|oder|sowie)\s+(?:der|die|das))(?![A-Za-zÄÖÜäöüß]))(?:[^.;,\n]|[0-9]\.|,(?!\s*(?:der|die|das)\s)))*?gesperrt', ' ', 'gi'), '(?:halb|ein)seitig[A-Za-zÄÖÜäöüß]*\s+(?:gesperrt|sperrung)', ' ', 'gi'), 'sperrung\s+(?:ist\s+|wurde\s+|wird\s+)?(?:aufgehoben|beendet)', ' ', 'gi'), '(?:nicht|kein[A-Za-zÄÖÜäöüß]*)\s+(?:mehr\s+)?(?:gesperrt|sperrung)', ' ', 'gi'), 'für\s+(?:(?:kraft)?fahrzeuge|lkw|lastkraftwagen|lastwagen)\s+(?:mit\s+(?:einem\s+)?(?:zul[äa]ssigen\s+)?gesamtgewicht\s+)?(?:über|ab|von)\s+[0-9]+(?:[,.][0-9]+)?\s*t(?![A-Za-zÄÖÜäöüß])\s+gesperrt', ' ', 'gi'), '(?:gesperrt|sperrung)\s+für\s+(?:(?:kraft)?fahrzeuge|lkw|lastkraftwagen|lastwagen)\s+(?:mit\s+(?:einem\s+)?(?:zul[äa]ssigen\s+)?gesamtgewicht\s+)?(?:über|ab|von)\s+[0-9]+(?:[,.][0-9]+)?\s*t(?![A-Za-zÄÖÜäöüß])', ' ', 'gi') ~* 'gesperrt|sperrung'
           or (jsonb_path_exists(e.payload, '$.situationRecord[*].roadOrCarriagewayOrLaneManagementType."#text" ? (@ == "roadClosed" || @ == "carriagewayClosures")')
               and not coalesce((select string_agg(v #>> '{}', ' ') from jsonb_path_query(e.payload, '$.situationRecord[*].generalPublicComment[*].comment.values.value."#text"') v), '') ~* 'gesperrt|sperrung'))`

// messageCloses is whether the traffic message e closes its road at at or later, as
// the road status reads it: by its type, or, of a source whose words may say a
// closure (worded, answers.Copies), by its words (wordsClose) until the closure
// they state has ended. The status asks that end of a closure by type as well, where the
// source's words may say one; here such a row stays, which can only list one too many.
func messageCloses(e, worded, at string) string {
	return `(` + typeCloses(e+".event_type") + ` or case when ` + e + `.feed_key = any(` + worded + `::text[]) then ` + wordsCloseFrom(e, at) + ` else false end)`
}

// typeCloses is whether a traffic message of the type closes its road.
func typeCloses(eventType string) string {
	return `coalesce(` + eventType + ` ~* 'closure|closed|blocked|sperrung', false)`
}

// wordsCloseFrom is whether the words of the traffic message e close its road at at
// or later.
func wordsCloseFrom(e, at string) string {
	return `(coalesce(` + e + `.closure_ends_at > ` + at + `, true) and coalesce(` + strings.ReplaceAll(wordsClose, "e.payload", e+".payload") + `, false))`
}

// copiedByNumber is whether the message m0 of a road repeats a works the operator
// lists there (works, operatorWorks): one of a source that is told to repeat the
// operator by the works' number (source, of and by, answers.Copies). As in every
// list of situations (copiesIn), nothing graver and nothing in force at at hides
// behind it: a message that closes the road (closes, over m0) stays beside works
// that close nothing, and a works begun beside one that begins later.
func copiedByNumber(works, source, of, by, closes, at string) string {
	return `exists (select from unnest(` + source + `::text[], ` + of + `::text[], ` + by + `::text[]) c(f, o, b), jsonb_to_recordset(` + works + `) w(number text, starts timestamptz, closes boolean)
           where c.f = m0.feed_key and c.o = '` + roads.MotorwayFamily + `' and c.b = 'number' and w.number = regexp_replace(m0.publication_id, '(--|#).*$', '')
             and (w.closes or not (` + closes + `))
             and w.starts <= greatest(` + at + `, case when m0.valid_windows is not null and not m0.valid_windows @> ` + at + `
               then (select min(lower(x)) from unnest(m0.valid_windows) x where lower(x) > ` + at + `) else m0.overall_start end))`
}

// statusCopied is copiedByNumber for the road status: $20 the works its listing
// of the operator's entries found, $16 to $18 the copying sources.
var statusCopied = copiedByNumber("$20::jsonb", "$16", "$17", "$18",
	`coalesce(m0.type_closes, false) or coalesce(m0.closes_text, false) or m0.closure_ahead_from is not null`, "$2::timestamptz")

// autobahnStartByPayload is when the operator's entry e begins and whether it is
// marked as future, out of its payload, for a row its writer derived neither for.
const autobahnStartByPayload = `select x.starts_at, x.future from autobahn_starts_at(autobahn_raw_resolve(e.raw, e.raw_hash, e.ext_id, e.observed_at)) x where e.derived_future is null`

// operatorWorksNow are the works the operator lists on the road ($2) at its
// newest sweep $5 and that are in force then, as operatorWorks states them: by
// the start each row was written with, or for a row without one by its payload.
var operatorWorksNow = `(select coalesce(jsonb_agg(distinct jsonb_build_object('number', regexp_replace(e.ext_id, '(--|#).*$', ''),
           'starts', coalesce(s.starts_at, e.observed_at), 'closes', e.kind = 'closure' or coalesce(e.is_blocked, false))), '[]')
    from ` + operatorMessages(operatorAsked{now: "$3::timestamptz", where: `a.road = any($2::text[]) and a.observed_at = $5::timestamptz`,
	state: `r.road_number = any($2::text[])`}) + ` e
    cross join lateral (select e.derived_starts_at starts_at, e.derived_future future where e.derived_future is not null
      union all
      ` + autobahnStartByPayload + `) s
   where e.kind in ('closure', 'roadworks')
     and not coalesce(s.future, false) and coalesce(s.starts_at <= $3::timestamptz, true) and not ` + exitSweepOutOfForce + `)`

// planNowCopied is copiedByNumber for the plan's works in force e of a motorway
// ($6 to $9 the copying sources, answers.Copies), beside the operator's (operatorWorksNow).
var planNowCopied = strings.ReplaceAll(copiedByNumber(operatorWorksNow, "$6", "$7", "$8",
	messageCloses("m0", "$9", "$3::timestamptz"), "$3::timestamptz"), "m0.", "e.")
