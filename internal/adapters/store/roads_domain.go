package store

// The city roadworks the platform keeps in domains.road_works, one row per
// record of a publisher, each owned by its source (source_id, which is its
// family). They are read around a position, as the older stores' city
// roadworks are (roads_city.go), from the table itself.

// domainDays is whether the row w states its period in days: both ends it
// states are midnight UTC, the form of a publisher that dates in whole days
// (a day never starts at that instant in Germany). Its last day is then
// included.
const domainDays = `((w.starts_at at time zone 'UTC')::time = '00:00' and coalesce((w.ends_at at time zone 'UTC')::time = '00:00', true))`

// domainStart and domainEnd are the period of the row w: the instants
// stated, or, for days (domainDays), from the start of the first Berlin day
// to the end of the last.
const (
	domainStart = `case when ` + domainDays + ` then (w.starts_at at time zone 'UTC') at time zone 'Europe/Berlin' else w.starts_at end`
	domainEnd   = `case when ` + domainDays + ` then ((w.ends_at at time zone 'UTC') + interval '1 day') at time zone 'Europe/Berlin' else w.ends_at end`
)

// domainWorksNear are the open roadworks of domains.road_works of the
// families $1 within $10 metres of the asked position, not ended at $2, as
// situations (cityWorksNear's columns). A row its writer holds back
// (answerable) or that does not touch traffic (affects_traffic) is not read;
// a null of either reads as the column says, true. A source its owner
// switched off (feed_catalog.enabled) gives none, whatever rows it left open.
// One not read well within three of its cadences keeps its rows, as every store
// of this list does: the answer's freshness marks the source stale.
//
// A work closes its road when the row says so (closure, else the restriction
// closed). Otherwise it is roadworks: a lane closed where the publisher
// restricts the road, and no more than information where the publisher
// states no effect on it, or another than one on the road.
//
// One permit may span several points, each a row keyed <permit>:<point>: they
// are one work, shown by the point with the strongest restriction, the
// nearest of these; its distance is to the nearest of its points.
//
// The place, title and description are the publisher's own words, which may
// name a private person: they are cleaned, and the street put before the
// description, where the row is read (roads.CleanCityWork). streetKey reads the
// place.
var domainWorksNear = citySituations(`
  select distinct on (d.source_id, d.work)
         'roadworks:' || d.source_id || ':' || d.work event_id,
         case when d.closed then 'closure' when d.kind = 'event' then 'restriction' when d.kind = 'message' then 'other' else 'roadworks' end event_kind,
         case when d.closed then 'road_closed' when d.kind = 'event' then 'minor' when d.kind = 'message' then 'other'
              when d.restriction = 'restricted' then 'lane_closed' else 'info' end severity,
         null::text road_ref, 'other' road_class, 'unknown' direction, null::text direction_label, d.anchor location,
         coalesce(d.starts, d.first_seen_at) valid_from, d.ends valid_to,
         null::int lanes_closed, null::int lanes_total, null::int delay_min, null::int affected_length_m,
         d.title headline, d.description, 'de' text_lang,
         d.source_id source_ref, d.work origin_key, null::timestamptz published_at, d.first_seen_at recorded_at,
         d.observed_at changed_at, null::timestamptz withdrawn_at,
         'traffic_message' record_class, null::text subtitle, d.place place_text, d.closed is_blocked,
         null::text traffic_type, null::int delay_s, st_collect(d.geom) over (partition by d.source_id, d.work) reach
  from (
    select w.source_id, w.external_id, split_part(w.external_id, ':', 1) work, w.kind, w.restriction, w.title, w.description,
           coalesce(w.street, w.place_text) place, w.geom, w.anchor, w.first_seen_at, w.observed_at,
           `+domainStart+` starts, `+domainEnd+` ends,
           `+cityClosureOf("coalesce(w.closure, w.restriction = 'closed', false)")+` closed
    from domains.road_works w
    where w.closed_at is null and coalesce(w.answerable, true) and coalesce(w.affects_traffic, true)
      and w.source_id = any($1)
      and exists (select from feed_catalog c where c.feed_key = w.source_id and c.enabled)
      and `+cityBox("w.geom")+`
      and st_dwithin(w.geom::geography, `+cityPoint+`::geography, $10)) d
  where d.ends is null or d.ends > $2
  order by d.source_id, d.work, d.closed desc, coalesce(d.restriction = 'restricted', false) desc,
           st_distance(d.geom::geography, `+cityPoint+`::geography), d.external_id`, `st_distance(b.reach::geography, `+cityPoint+`::geography)`, domainNote)

// domainNote is where a work's note is read for its translation: its own
// point, so its description is translated as a traffic message's is, the
// street it leads with kept as a name.
const domainNote = `st_x(b.location::geometry) note_lon, st_y(b.location::geometry) note_lat`

// twinDistanceM is how far apart, in metres, two publishers' points of one
// work may lie (domainTwins). On prod the one work two publishers carried lay
// 96 m apart (2026-12-22), the message's point being the start of its stretch.
const twinDistanceM = `150`

// streetWords is a text's words for the comparison of street names: lower
// case, every "Straße", "strasse" and "Str." one form, anything but a letter
// or a digit a space, one space at each end.
func streetWords(text string) string {
	return `(' ' || btrim(regexp_replace(regexp_replace(lower(` + text + `), 'stra(ß|ss)e|str\.', 'str', 'g'), '[^a-z0-9äöüß]+', ' ', 'g')) || ' ')`
}

// streetKey is the name of the street a place names first: its words
// (streetWords) before a house number, a bracket, a second street or the
// words for a section.
func streetKey(place string) string {
	return streetWords(`regexp_replace(` + place + `, '([(;,/0-9]|\s(gem\.|zwischen|von|bis|ggü|nähe)).*$', '', 'i')`)
}

// twinWordsOf is what the situation l says in its own words: its headline,
// description and place, and for a traffic message every comment it
// publishes, where a road administration names the works.
const twinWordsOf = `concat_ws(' ', l.headline, l.description, l.place_text,
           (select string_agg(q.v #>> '{}', ' ') from road_events m,
                   jsonb_path_query(m.payload, '$.situationRecord.generalPublicComment.comment.values.value."#text"') q(v)
             where m.id = l.note_ref))`

// twinBox is the cheap bounding-box test before the distance: twinDistanceM
// in degrees of longitude at a latitude past Germany's northernmost.
const twinBox = `l.location && st_expand(w.reach, ` + twinDistanceM + ` / 111320.0 / 0.5)`

// bridgeName is the bridge a place names ("Neveltalbrücke"), by streetWords:
// null when it names none, or one by its kind alone, which many share.
func bridgeName(place string) string {
	return `nullif(regexp_replace(coalesce(substring(` + streetWords(place) + ` from ' ([a-zäöüß]{3,}brücke) '), ''),
           '^(auto|eisen)?bahnbrücke$|^(behelfs|fußgänger|geh|kabel|rad|schlauch|str)(weg)?brücke$', ''), '')`
}

// sameBridge is whether the work w and the situation l are works on one
// bridge: the work's place names it, its title says bridge works, and the
// situation's words name it and say bridge works too.
var sameBridge = `(strpos(` + streetWords("w.headline") + `, ' brücken') > 0
     and strpos(` + streetWords(twinWordsOf) + `, ' ' || ` + bridgeName("w.place_text") + ` || ' ') > 0
     and strpos(` + streetWords(twinWordsOf) + `, ' brücken') > 0)`

// genericWords are the title words, as streetWords writes them, that say works
// or their effect on the road and not which works: any two may share them.
const genericWords = `'baustelle', 'baustellen', 'baustelleneinrichtung', 'arbeiten', 'bauarbeiten', 'strnbauarbeiten', 'tiefbauarbeiten',
           'sanierungsarbeiten', 'maßnahme', 'maßnahmen', 'baumaßnahme', 'baumaßnahmen', 'sanierung', 'erneuerung', 'instandsetzung',
           'reparatur', 'herstellung', 'errichtung', 'einrichtung', 'verlegung', 'anschluss',
           'sperrung', 'sperrungen', 'vollsperrung', 'teilsperrung', 'strnsperrung', 'gesperrt', 'halbseitig', 'halbseitige', 'halbseitiger',
           'fahrbahn', 'fahrbahnen', 'fahrbahneinengung', 'fahrbahnverengung', 'fahrstreifen', 'einengung', 'verengung', 'umleitung',
           'behinderung', 'behinderungen', 'verkehrsbehinderung', 'verkehrsbehinderungen', 'haltverbot', 'beschilderung',
           'temporäre', 'sonstige', 'sonstiges', 'genehmigung', 'jahresgenehmigung'`

// sameWorks is whether w and l are the same kind of works over the same
// days: both begin and both end within a day of each other, and a word of the
// work's title (eight letters or more, none of genericWords) is among the
// situation's.
var sameWorks = `(abs(extract(epoch from w.valid_from - l.valid_from)) <= 86400 and abs(extract(epoch from w.valid_to - l.valid_to)) <= 86400
     and exists (select from regexp_split_to_table(btrim(` + streetWords("w.headline") + `), ' ') x
                  where length(x) >= 8 and x not in (` + genericWords + `) and strpos(` + streetWords(twinWordsOf) + `, ' ' || x || ' ') > 0))`

// domainTwins are the works (w, rows of domainWorksNear) another publisher's
// situation of the list (listed) states too, each with that situation, the
// nearest: roadworks, a closure or a restriction at most twinDistanceM from
// one of the work's points, whichever is shown, in a period that overlaps the
// work's, whose own words name the work's street, and that is the same work
// by sameBridge or sameWorks. A street, a distance and an overlap alone are no
// evidence: a dig and a resurfacing share all three. A name under five
// letters is too short to tell a street by.
//
// Two works that match one situation are not told apart, so neither is
// folded: no situation ever stands for more than one work, and no title or
// period of a second is lost. stricter is whether the work's severity ($6,
// mildest first) is above the situation's: the stricter of the two is shown.
var domainTwins = twinsBy(`coalesce(array_position($6::text[], w.severity), 0) > coalesce(array_position($6::text[], l.severity), 0)`,
	`length(`+streetKey("w.place_text")+`) >= 7
    and strpos(`+streetWords(twinWordsOf)+`, `+streetKey("w.place_text")+`) > 0`)

// twinsBy is the rule of domainTwins over the relations works and listed, for
// every list that tells a work and another publisher's situation as one:
// stricter as an expression, and onStreet, how the two are known to lie on
// one street or road.
func twinsBy(stricter, onStreet string) string {
	return `select p.work, p.family, p.twin, p.twin_family, p.stricter from (
  select d.work, d.family, d.twin, d.twin_family, d.stricter, count(*) over (partition by d.twin) works from (
  select distinct on (w.event_id) w.event_id work, w.source_ref family, l.event_id twin, l.source_ref twin_family,
         ` + stricter + ` stricter
  from works w
  join listed l on l.event_kind in ('roadworks', 'closure', 'restriction')
   and ` + twinBox + ` and st_dwithin(l.location::geography, w.reach::geography, ` + twinDistanceM + `)
   and (l.valid_to is null or l.valid_to > w.valid_from) and (w.valid_to is null or w.valid_to > l.valid_from)
  where ` + onStreet + `
    and (` + sameBridge + ` or ` + sameWorks + `)
  order by w.event_id, st_distance(l.location::geography, w.reach::geography), l.event_id) d) p
  where p.works = 1`
}
