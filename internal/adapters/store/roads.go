package store

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// The road-conditions repositories (anti-corruption layer): every stored
// code is mapped through the roads domain, every reference is shown in its
// canonical form, and no storage name leaves this file.

// codes returns the values of a list of domain codes.
func codes[T ~string](list []T) []string {
	out := make([]string, len(list))
	for i, v := range list {
		out[i] = string(v)
	}
	return out
}

// roadByRef reads the motorway of the Autobahn register whose reference,
// upper case without spaces, is $1, with the length and the Länder of the
// shape the platform draws for it (contract_road_shape), drawn for that
// road alone.
var roadByRef = named("api_road", `
select r.road, 'motorway', l.length_km::numeric(6,1)::float8, l.states
from autobahn_roads r
left join lateral contract_road_shape(r.road) l(line, length_km, states) on true
where upper(replace(r.road, ' ', '')) = (select $1::text)
order by r.road
limit 1`, "text")

// Road reads one road by its canonical reference.
//
// With the road snapshot on (db.road_snapshot_ttl), the road is answered
// from its last read, as every other read of a road's shape is: the walk
// of the location code list (contract_road_shape, about 9 ms a road on
// prod, 20 times a second) is not paid per request.
func (s *Store) Road(ctx context.Context, ref string) (roads.Road, error) {
	if s.roads.ttl > 0 {
		shapes, err := s.roads.get(ctx, s.nowFn, s.readRoadShapes)
		if err != nil {
			return roads.Road{}, err
		}
		if r, ok := roadOfShapes(shapes, ref); ok {
			return r, nil
		}
		if len(shapes) == 0 { // not loaded: that says of no road that it is unknown
			return roads.Road{}, roads.ErrNoRegister
		}
		return roads.Road{}, roads.ErrUnknownRoad
	}
	out, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]roads.Road, error) {
		rows, _ := run(ctx, tx, roadByRef, ref)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.Road, error) {
			var (
				v          roads.Road
				ref, class string
			)
			err := r.Scan(&ref, &class, &v.LengthKm, &v.States)
			v.Ref, v.Class = roads.Canonical(ref), roads.MapClass(class)
			return v, err
		})
	})
	if err == nil && len(out) == 0 {
		err = roads.ErrUnknownRoad
	}
	if err != nil {
		return roads.Road{}, err
	}
	return out[0], nil
}

// situationColumns are the columns every situation read selects, in the
// order scanSituation reads them, followed by its two question-dependent
// columns: the position along the road and the distance. A situation's
// start is the one it is shown with (shown_from: a situation not in force
// yet, from the start it states ahead).
// roadDelayMin is a situation's delay in whole minutes as the platform
// states it, Math.round(delay_s / 60): half a minute rounds up. The
// contract's delay_min truncates (100 s is 1 there, 2 on the platform).
const roadDelayMin = `floor(e.delay_s / 60.0 + 0.5)::int`

// situationInner are the columns of situationColumns a read selects before
// its order and limit, named c1 to c32: every column but a traffic
// message's own words, which noteWords reads after them from the message
// (c31, note_ref, its road_events id; null for any other row).
const situationInner = `e.event_id c1, e.source_ref c2, e.event_kind c3, e.severity c4, e.road_ref c5, e.road_class c6,
       e.direction c7, e.direction_label c8, st_y(e.location) c9, st_x(e.location) c10, e.shown_from c11, e.valid_to c12,
       e.lanes_closed c13, e.lanes_total c14, ` + roadDelayMin + ` c15, e.affected_length_m c16, e.headline c17, e.description c18,
       e.text_lang c19, e.changed_at c20, e.subtitle c21, coalesce(e.is_blocked, false) c22, e.closure_scope c23, e.origin_key c24, e.state_code c25,
       e.note_type c26, e.referent_from c27, e.referent_to c28, e.note_lon c29, e.note_lat c30, e.note_ref c31, e.start_unread c32`

// situationColumns are the columns every situation read selects, over
// situationInner (s) and noteWords (n), in scanSituation's order.
const situationColumns = `s.c1, s.c2, s.c3, s.c4, s.c5, s.c6, s.c7, s.c8, s.c9, s.c10, s.c11, s.c12,
       s.c13, s.c14, s.c15, s.c16, s.c17, coalesce(s.c18, n.note_text),
       s.c19, s.c20, s.c21, s.c22, s.c23, s.c24, s.c25,
       s.c26, n.note_place, s.c27, s.c28, s.c29, s.c30, n.note_jam, n.note_works, n.note_kind, n.note_phase, s.c32`

// noteWords are a traffic message's own words (its description, its place
// words, its kind rule's jam and works reading at at, and the kind of works
// that stands under the description's name, and the phase of the works the
// description is of), read from the
// message of the row s (s.c31) alone: a read derives them for the rows it
// lists, after its order and limit, not for every row it keeps (on prod
// a Land's list kept thousands, each one's stored payload decompressed
// again for words 21 rows show). No row for any other situation: its words
// are null, as the relation states them.
func noteWords(at string) string {
	return `select ` + noteText + ` note_text, ` + notePlace + ` note_place,
         case when e.event_type = 'abnormalTraffic' then ` + jamNow("d.p", at) + ` end note_jam,
         case when e.event_type = 'abnormalTraffic' then ` + worksText("d.p") + ` end note_works,
         case when w.name <> w.kind then w.kind end note_kind,
         case when coalesce(w.name, w.words) is not null then ` + wordsPhase("w", "e.overall_start", "e.overall_end", at) + ` end note_phase
  from road_events e
  cross join lateral (select e.payload #> '{}' as p offset 0) d
  left join lateral (` + recordTold("e", "d.p", at) + `) w on true
  where e.id = s.c31`
}

// situationSelect is a situation read's select: situationColumns and the
// read's n extra columns (extras, over e, named x1 to xn), over from (the
// read's from and where, over e), in the order order (none: one row, or
// any order), then tail (its limit and offset); the note words (noteWords
// at at) are read after the limit, for the rows it keeps alone, and the
// rows keep the read's order.
func situationSelect(at, extras string, n int, from, order, tail string) string {
	return situationSelectListed(at, extras, n, "", from, order, tail)
}

// situationSelectListed is situationSelect with more columns after the
// extras: listed, each after a comma, over the row s, which are read as the
// note words are, for the rows the read keeps alone.
func situationSelectListed(at, extras string, n int, listed, from, order, tail string) string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("s.x%d", i+1)
	}
	rank, by := `0::bigint rn`, ``
	if order != "" {
		rank, by = `row_number() over (order by `+order+`) rn`, `
  order by `+order
	}
	return `select ` + situationColumns + `, ` + strings.Join(out, ", ") + listed + `
from (
  select ` + situationInner + `, ` + extras + `, ` + rank + `
  ` + from + by + tail + `) s
left join lateral (` + noteWords(at) + `) n on true
order by s.rn`
}

// noteText is a traffic message's own words, its publisher's description
// (the first general public comment of no type or of the type
// description), as the platform's road read reads a road event's
// detailText and its road card shows it as the row's note, of the record that
// tells the message (recordTold, w); for works that record names (worksName),
// that name, and under it the kind of works: the first comment of such a
// message is its kind alone, or a bare "Bauphase", and the street stands in
// the name. notePlace is
// the publisher's words for where it is (its event name, else its
// location descriptor, else the first road name of its locations), the
// road read's placeText. Both are over road_events e and its payload d.p,
// decompressed once for all of them (noteWords); the motorway page's
// read (api_motorway_messages) reads the same, and its kind rule (jamNow,
// worksText) is read beside them.
var (
	noteText = `coalesce(nullif(w.name, w.kind) || coalesce(e'\n' || w.kind, ''), w.words,
           jsonb_path_query_first(d.p, '$.situationRecord.generalPublicComment ? (!exists(@.commentType) || @.commentType."#text" == "description").comment.values.value."#text"') #>> '{}')`
	notePlace = `coalesce(
           jsonb_path_query_first(d.p, '$.headerInformation.headerInformationExtension.EventName."#text"') #>> '{}',
           jsonb_path_query_first(d.p, '$.situationRecord.generalPublicComment ? (@.commentType."#text" == "locationDescriptor").comment.values.value."#text"') #>> '{}',
           jsonb_path_query_first(d.p, '$.situationRecord.groupOfLocations.**.roadName.values.value."#text"') #>> '{}')`
)

// recordTold is the record that tells the message of the row e (of
// road_events) at the instant at: the one in force, else the next to begin,
// else the last that ended. Among these one that says something (a name of the
// works or a description) comes before one that does not: a detour or a speed
// limit begun inside named works does not leave them unnamed. Of several in
// force it is the one that began last, and of several that share their times
// the first by its words, so no order of the publisher's is asked for: some
// publications bring the records of a work sorted anew, and the words of
// whichever came first told a phase that is over and were new sentences to
// translate. The times are those the store keeps of each record
// (entry_records); a row without them is told by the first record that says
// something. Its columns are the works' name (null when it holds no word) and
// kind, the record's own description (words), the record (rec), its times (f,
// u) and whether the records differ in theirs (phased). payload is the row's
// payload; its records are taken out of it once.
func recordTold(e, payload, at string) string {
	stamp := func(c string) string {
		return `case when pg_input_is_valid(` + c + `, 'timestamptz') then ` + c + `::timestamptz end`
	}
	return `select case when r.named then r.name end as name, case when r.named then r.kind end as kind, r.words, c.rec, c.f, c.u, c.phased
    from (
      select x.rec, x.n, t.f, t.u, coalesce(t.turn, 3) as turn, min(coalesce(t.turn, 3)) over () as first_turn,
             min(t.f) over () <> max(t.f) over () or min(t.u) over () <> max(t.u) over ()
               or count(t.f) over () not in (0, count(*) over ()) or count(t.u) over () not in (0, count(*) over ()) as phased
        from (select ` + payload + ` #> '{situationRecord}' as l offset 0) d
       cross join lateral jsonb_array_elements(case when jsonb_typeof(d.l) = 'array' then d.l end) with ordinality as x(rec, n)
        left join (
          select s.n, s.f, s.u, case when s.f > ` + at + ` then 1 when s.u <= ` + at + ` then 2 else 0 end as turn
            from (select v.n, ` + stamp("v.ps") + ` as f, ` + stamp("v.pe") + ` as u
                    from jsonb_to_recordset(case when jsonb_typeof(` + e + `.entry_records) = 'array' then ` + e + `.entry_records end) as v(n int, ps text, pe text)) s) t on t.n = x.n) c
    cross join lateral (
      select w.name, w.kind, w.words, coalesce(w.name ~ '[[:alpha:]]{4}', false) as named
        from (select ` + worksName("c.rec") + ` as name,
                     jsonb_path_query_first(c.rec, '$.generalPublicComment ? (@.commentExtension.commentExtended.commentType2."#text" == "roadworksType").comment.values.value."#text"') #>> '{}' as kind,
                     jsonb_path_query_first(c.rec, '$.generalPublicComment ? (!exists(@.commentType) || @.commentType."#text" == "description").comment.values.value."#text"') #>> '{}' as words offset 0) w) r
   where c.turn = c.first_turn
   order by (r.named or r.words is not null) desc,
            case when c.turn = 1 then c.f end, case when c.turn = 2 then c.u end desc, case when c.turn = 3 then c.n end,
            c.f desc nulls last, c.u nulls last,
            r.named desc, r.name collate "C", r.kind collate "C", r.words collate "C"
   limit 1`
}

// wordsPhase is the phase of the works the words of told (a recordTold) are of,
// at the instant at: its start, its end and its state (roads.WordsPhase). Null
// when the records share their times, when this one has none, and when the phase is the whole works from
// start to end: the row's own times then say it. A time no calendar states
// (infinity) is none.
func wordsPhase(told, start, end, at string) string {
	finite := func(c string) string { return `case when isfinite(` + c + `) then ` + c + ` end` }
	f, u := told+".f", told+".u"
	return `case when ` + told + `.phased and coalesce(` + f + `, ` + u + `) is not null and (` + f + ` is distinct from ` + start + ` or ` + u + ` is distinct from ` + end + `) then jsonb_build_object(
           'from', ` + finite(f) + `, 'until', ` + finite(u) + `,
           'state', case when ` + f + ` > ` + at + ` then '` + roads.PhaseNotBegun + `' when ` + u + ` <= ` + at + ` then '` + roads.PhaseEnded + `' else '` + roads.PhaseInForce + `' end) end`
}

// worksKindTold is the kind of works of the record that tells the message
// (recordTold, told) as the entry fact it is read by (works); nothing when the
// record states none, so the fact stored with the row stands.
const worksKindTold = `jsonb_strip_nulls(jsonb_build_object('works', jsonb_path_query_first(told.rec, '$.generalPublicComment ? (@.commentExtension.commentExtended.commentType2."#text" == "roadworksType").comment.values.value."#text"')))`

// wordsTold are the words of the record that tells the message (recordTold),
// else the first of all its records' descriptions.
func wordsTold(e, payload, at string) string {
	return `coalesce((select t.words from (` + recordTold(e, payload, at) + `) t),
           jsonb_path_query_first(` + payload + `, '$.situationRecord.generalPublicComment ? (!exists(@.commentType) || @.commentType."#text" == "description").comment.values.value."#text"') #>> '{}')`
}

// worksName is the name of the works a DATEX record rec (jsonb) gives in its
// comment of the type roadworksName: where they are, and often what they
// close ("Vollsperrung der Oppenhofstraße").
func worksName(rec string) string {
	return `jsonb_path_query_first(` + rec + `, '$.generalPublicComment[*] ? (@.commentExtension[0].commentExtended[0].commentType2[0]."#text" == "roadworksName").comment[0].values[0].value[0]."#text"') #>> '{}'`
}

// situationFilter is the condition every list read applies: an active,
// published situation of the given families whose validity overlaps the
// asked window, then the asked kinds and the severity floor. $1 families,
// $3 kinds kept, $4 whether unmapped kinds are kept, $5 every mapped kind,
// $6 the ordered severities, $7 the floor; $w and $w+1 the window's start
// and end (both now for the situations in force now). The window is
// half-open, as DayWindow gives it: a situation that ends at its start or
// starts at its end does not overlap it (mcp #290 B5); one that started by
// now always does. A message that states its validity windows is judged by
// them, not by the span from the first to the last (windowHolds): a works
// whose next night is years ahead is neither in force nor of this week.
//
// A window that begins later holds only what states that it lasts until then
// or begins in time: a jam reported now, with no end, is no jam of next week,
// and neither is a works that has begun and states no end.
func situationFilter(w int) string { return trafficFilterKind(w, "e.event_kind") }

// eventOfFamilies is whether the situation e is of the families $1. It is
// written "is true" so that it is no index condition: the index of the traffic
// messages by source holds the closed ones too, and a read of the open ones
// passed the 168 000 entries of all to find 11 000.
const eventOfFamilies = `(e.source_ref = any($1::text[])) is true`

// windowHolds is whether the validity windows of the situation e, when it
// states any, hold the instant asked ($w and $w+1 the same) or overlap the
// window asked.
const windowHolds = `(e.valid_windows is null or e.valid_windows && case when $%[1]d = $%[2]d then tstzrange($%[1]d, $%[2]d, '[]') else tstzrange($%[1]d, $%[2]d) end)`

// begunFirst is the first order of every list of situations over a window ($w):
// where it holds the present, those in force now stand before those that begin
// in it or are announced with no start to read (start_unread), so that a limit leaves out what is to come and never a jam of now for
// a closure of tomorrow. A list about now, or about later, keeps its own order.
func begunFirst(w int) string {
	return fmt.Sprintf("case when $%d <= $2::timestamptz and (e.shown_from > $2::timestamptz or e.start_unread) then 1 else 0 end, ", w)
}

// situationFilterKind is situationFilter with the kinds judged on kind, an
// expression over e.
func situationFilterKind(w int, kind string) string { return openInWindow(w, kind, "") }

// openInWindow is situationFilterKind where a situation with no end is, over a
// window that begins later, one of it also by the condition or (over e).
func openInWindow(w int, kind, or string) string {
	return fmt.Sprintf(`e.withdrawn_at is null
  and `+eventOfFamilies+`
  and `+eventPermitted+`
  and (e.valid_from < $%[2]d or e.valid_from <= $2::timestamptz) and (e.valid_to > $%[1]d or (e.valid_to is null and ($%[1]d <= $2::timestamptz or e.valid_windows is not null
       or (e.shown_from > $2::timestamptz and e.shown_from < $%[2]d)`+or+`)))
  and `+windowHolds+`
  and (`+kind+` = any($3) or ($4 and not `+kind+` = any($5)))
  and coalesce(array_position($6::text[], e.severity), 0) >= $7`, w, w+1)
}

// trafficFilterKind is situationFilterKind for the traffic situations e
// (trafficEventsOf), whose Autobahn messages state no start as a time: it says
// of them too that a window holds nothing that begins after its end.
//
// Their valid_from is then the instant they were seen, so an entry the operator
// announces for next week had begun by it. Over a window that ends by now such
// an entry is listed while it is in force (in_force). Over one that reaches
// further it is listed when its next start (shown_from) is before the window's
// end, and the validity windows it lists, if any, overlap the window, however
// many of them are past; one that is announced with no start to read is listed
// there, as announced (start_unread).
func trafficFilterKind(w int, kind string) string {
	overlaps := fmt.Sprintf("autobahn_validity_overlaps(e.validity_lines, $%d, $%d)", w, w+1)
	return openInWindow(w, kind, "\n       or "+overlaps) + fmt.Sprintf(`
  and case when $%[2]d <= $2::timestamptz then e.in_force
           else (e.shown_from < $%[2]d or e.shown_from <= $2::timestamptz)
                and (e.in_force and $%[1]d <= $2::timestamptz or %[3]s is not false) end`, w, w+1, overlaps)
}

// autobahnPrefix and messagePrefix begin the id of an Autobahn GmbH item
// and of a traffic message (trafficEventsOf).
const (
	autobahnPrefix = "autobahn:"
	messagePrefix  = "datex:"
)

// eventKey is the platform's own key of the event of a situation id of the
// family fam with the publisher's key origin (source:sourceId#sourceKey),
// as the platform keys the events of its road reads: an Autobahn item's
// source record is its source (the family), a traffic message's the record
// its id names between the prefix and the publication id. Nil for an id of
// no such record (a city's roadworks) or without the publisher's key.
func eventKey(id, fam, origin string) *string {
	if origin == "" || fam == "" {
		return nil
	}
	var source string
	switch {
	case id == autobahnPrefix+origin:
		source = fam
	case strings.HasPrefix(id, messagePrefix) && strings.HasSuffix(id, ":"+origin):
		source = strings.TrimSuffix(strings.TrimPrefix(id, messagePrefix), ":"+origin)
	}
	if source == "" {
		return nil
	}
	k := fam + ":" + source + "#" + origin
	return &k
}

// eventRow is every column of trafficEvents a list read carries forward.
// state_code is the Land the platform stored with the situation, looked
// up from its point only where a Land is asked for (trafficEvents' in).
var eventRow = eventRowKind("e.event_kind")

// eventRowKind is eventRow with the kind column taken from kind, an
// expression over e (named event_kind); e.event_kind keeps eventRow's text.
func eventRowKind(kind string) string {
	if kind != "e.event_kind" {
		kind += " event_kind"
	}
	return "e.event_id, " + kind + ", e." + strings.Join(strings.Split("severity, road_ref, road_class, direction, direction_label, location, valid_from, valid_to, lanes_closed, lanes_total, delay_min, affected_length_m, headline, description, text_lang, source_ref, origin_key, published_at, recorded_at, changed_at, withdrawn_at, record_class, subtitle, place_text, is_blocked, traffic_type, delay_s, source_refs, display_class, audience, confidentiality, origin_restriction, shown_from, closure_scope, state_code, note_type, referent_from, referent_to, note_lon, note_lat, note_ref, start_unread", ", "), ", e.")
}

// eventPermitted is rowRule over the traffic events aliased e.
const eventPermitted = `e.display_class <> 'withhold' and (e.audience = 'public' or ` + ownKeyOn + `)`

// canonicalRef is a stored road reference compared in its canonical form,
// as Road compares it.
const canonicalRef = `upper(replace(%s, ' ', ''))`

// roadKeyIs is whether the stored road reference col has the road key
// (road_ref_key, the database's) of the canonical reference ref, beside
// the canonical comparison it narrows: a reference whose canonical form is
// ref has ref's road key (the key drops the spaces the canonical form drops,
// then the same characters of both), so the rows it keeps hold every row the
// canonical comparison keeps, and a traffic message's are read through the
// key's own index (road_events_ref_key) instead of every open message of the
// families: the traffic message branch of a road's lamp read 3 100 rows for
// 120 (A7, 25 of 75 ms on prod, 2026-12-15). A reference of spaces alone
// has no key and no road reference is one.
func roadKeyIs(col, ref string) string {
	return col + ` is not null and road_ref_key(` + col + `) = road_ref_key(` + ref + `)`
}

// roadKeyIn is roadKeyIs for the canonical references of refs (text[]).
func roadKeyIn(col, refs string) string {
	return col + ` is not null and road_ref_key(` + col + `) = any(array(select road_ref_key(k.r) from unnest(` + refs + `) k(r)))`
}

// opaqueNamed is the named statement name of sql with each parameter read
// opaque ((select $n::type)::type, of types in order), so a custom plan sees
// no more than the generic one and auto keeps the generic plan.
func opaqueNamed(name, sql string, types ...string) stmt {
	return named(name, parameter.ReplaceAllStringFunc(sql, func(p string) string {
		n, _ := strconv.Atoi(p[1:])
		return "((select " + p + "::" + types[n-1] + ")::" + types[n-1] + ")"
	}), types...)
}

// autobahnLand is the Land of an Autobahn row: the one stored, or for a row
// written before it was stored, the platform's rule on the row's point.
const autobahnLand = `coalesce(e.land_code, contract_junction_land(st_pointonsurface(e.geom::geometry)::geography))`

// autobahnOutOfForce is whether an Autobahn message is not in force at at, the
// one rule of every read of them: the publisher marks it as future (future),
// it states a start that is ahead (starts, as a time or in its words), or its
// description lists validity windows of which none holds then (holds,
// autobahnPeriodHolds). A
// closure announced for next week, or one valid only at night, gives the lamp
// no reason while it is not in force. motorway_sql.go, maplayer_sql.go and
// now_jams.go spell the same rule in the platform's words.
func autobahnOutOfForce(future, starts, holds, at string) string {
	return `(coalesce(` + future + `, '') = 'true' or coalesce(` + starts + ` > ` + at + `, false) or coalesce(not ` + holds + `, false))`
}

// autobahnWritten are the columns of an operator's row e that its writer derived
// from the entry: the start it states and whether it has derived one
// (derived_future), and whether the entry lists validity windows, whether one of
// them held when the row was written, and until when that stands. Each read takes
// them first, and asks the entry itself only for a row written without them.
const autobahnWritten = `e.derived_starts_at, e.derived_future, e.states_validity, e.validity_at_write, e.validity_next_change`

// autobahnVerdictStands is whether the writer's verdict on the validity windows of
// the row a (autobahnWritten) stands at at.
func autobahnVerdictStands(a, at string) string {
	return strings.NewReplacer("a.", a+".", "now()", at).Replace(`(a.validity_at_write is not null and a.observed_at <= now() and now() < a.validity_next_change)`)
}

// autobahnPeriodHolds is whether one of the validity windows that the row a lists
// (lines) holds at at; null when it lists none.
func autobahnPeriodHolds(a, lines, at string) string {
	return `(case when ` + a + `.states_validity is false then null when ` + autobahnVerdictStands(a, at) + ` then ` + a + `.validity_at_write
        else autobahn_validity_overlaps(` + lines + `, ` + at + `, ` + at + `) end)`
}

// autobahnJudged is what is judged of each Autobahn message a, once (offset 0):
// whether it is in force now (i.in_force), the start it states (i.starts), and
// when it is not in force, its next start (i.ahead): of the instant it states to
// come, or else now (o.base), when one of its validity windows holds or it lists
// none, that start, and else the start of the next window after it (mostly the
// first window opens at the stated start: then it is what the writer stored, and
// nothing is read again). Infinity
// when all its windows are past, null when it states none to come that can be
// read.
var autobahnJudged = `
  cross join lateral (select o.in_force, o.starts, case when not o.in_force then
      case when o.at_base is false then coalesce(nullif(case when ` + autobahnVerdictStands("a", "o.base") + ` then a.validity_next_change
                                                             else autobahn_validity_next_change(a.lines, o.base) end, 'infinity'), o.ahead, 'infinity')
           else o.ahead end end ahead
    from (select h.in_force, h.starts, h.ahead, h.base, case when h.ahead is null then h.holds
                      when h.ahead = a.validity_next_change and h.holds is false and ` + autobahnVerdictStands("a", "now()") + ` then true else ` + autobahnPeriodHolds("a", "a.lines", "h.ahead") + ` end at_base
      from (select s.starts, s.holds, case when s.starts > now() then s.starts end ahead, greatest(now(), s.starts) base,
                   not ` + autobahnOutOfForce("a.future", "s.starts", "s.holds", "now()") + ` in_force
            from (select ` + autobahnStarts("a", "a.starts", "a.lines") + ` starts, ` + autobahnPeriodHolds("a", "a.lines", "now()") + ` holds offset 0) s offset 0) h offset 0) o offset 0) i`

// jamShaped is whether a traffic message (aliased e) is a jam by its
// publisher's own type: some record of it states an abnormal traffic type
// of stationary, queuing, slow or heavy traffic. A message typed abnormal
// traffic with no such record is no jam: the publishers type standing
// traffic orders and long roadworks so ("Dauerbaustelle", for months), and
// those are restrictions, as the road status reads them.
// The road status's location filter (roadstatus_sql.go) reads the same
// set, so a message the lamp counts as a jam is the one that list leaves
// to the jam reads.
const jamShaped = `jsonb_path_exists(e.payload, '$.situationRecord[*] ? (@.abnormalTrafficType[*]."#text" like_regex "` + jamTypes + `")')`

// jamTypes are the abnormal traffic types (DATEX II) of a jam.
const jamTypes = `^(stationaryTraffic|queuingTraffic|slowTraffic|heavyTraffic)$`

// autobahnStarted is the start an Autobahn message states, when it states
// one as a time, else when it was seen.
const autobahnStarted = `coalesce(case when a.starts ~ '^\d{4}-\d\d-\d\dT\d\d:\d\d' then a.starts::timestamptz end, a.observed_at)`

// autobahnStarts is the start an Autobahn message states, as the motorway read
// reads it: its time (starts), or else the first start its description (lines)
// words ("gültig: 03.12.26 20:00", "Beginn: 03.12.26 um 20:00"), in
// Europe/Berlin time; null when it states none that can be read. The row a holds
// it as its writer derived it (autobahnWritten).
func autobahnStarts(a, starts, lines string) string {
	return `(case when ` + a + `.derived_future is not null then ` + a + `.derived_starts_at else coalesce(case when pg_input_is_valid(` + starts + `, 'timestamptz') then (` + starts + `)::timestamptz end,
         (select case when ph is not null
                    and pg_input_is_valid(format('20%s-%s-%s %s:%s', ph[3], ph[2], ph[1], ph[4], ph[5]), 'timestamp')
               then format('20%s-%s-%s %s:%s', ph[3], ph[2], ph[1], ph[4], ph[5])::timestamp at time zone 'Europe/Berlin' end
          from regexp_match(
                 case when jsonb_typeof(` + lines + `) = 'array'
                      then concat_ws(' ', ` + lines + `->>0, ` + lines + `->>1, ` + lines + `->>2, ` + lines + `->>3) end,
                 '(?:gültig:|Beginn:)[[:space:]]*([0-9]{1,2})[.]([0-9]{1,2})[.](?:20)?([0-9]{2})[[:space:]]+(?:(?:um|von)[[:space:]]+)?([0-9]{1,2}):([0-9]{2})') as ph)) end)`
}

// autobahnShownFrom is the start an Autobahn message is shown with: while it is
// not in force, its next start (autobahnJudged), so a closure announced for
// next week reads as planned from then and a night's works at noon from the
// evening; else the start it states; in force, its start (autobahnStarted).
const autobahnShownFrom = `coalesce(nullif(i.ahead, 'infinity'), case when not i.in_force then i.starts end, ` + autobahnStarted + `)`

// trafficShownFrom is the start a traffic message is shown with: while its
// validity windows (valid_windows) hold now none, the next one's start, so a
// night closure reads at noon as planned from the evening; else its start.
const trafficShownFrom = `coalesce(case when e.valid_windows is not null and not e.valid_windows @> now()
                     then (select min(lower(w.r)) from unnest(e.valid_windows) w(r) where lower(w.r) > now()) end,
                coalesce(e.overall_start, e.first_seen_at))`

// trafficEvents are the situations as the platform publishes them, read
// from its tables as the read contract's situation reads them: the
// Autobahn messages of each road's newest sweep, when that sweep is under 30
// minutes old (today's motorway read: a road's latest tick within the 30
// minutes before the clock, and the messages at that tick), and the open
// traffic messages. A kind whose newest sweep is older than its road's
// newest is no longer published: a jam the sweep has stopped reporting is
// gone, though no sweep of its kind has replaced it; each with its family's rule (excluded
// families dropped, a message under a confidentiality withheld), the
// columns of eventRow, with the start each is shown with (shown_from,
// autobahnShownFrom and trafficShownFrom) and a traffic message's validity
// windows (valid_windows; null for an Autobahn message). A traffic message
// typed abnormal traffic is a jam only by its publisher's type
// (jamShaped), else a restriction. An Autobahn message's start, blocking and
// description are fields of its provider message, which a sweep stores only
// when it changed: a row without it takes those of the newest row of the
// same message and the same message hash since the start of its UTC day.
// With in (a Land code, a parameter), only the situations placed in that
// Land are read (with de, all), each with its Land (state_code, the
// platform's rule: the Land of the nearest municipality within 20 km) and
// the family that placed it there. The Land is the one stored when the
// situation was written (land_code); an Autobahn row written before the
// column was stored has none, and its Land is looked up by the same rule.
// Without in, the Land is not read. A Land's traffic messages are read from
// the index of the open ones by Land (road_events_open_land) and de's all, in
// two branches of which one runs: one condition for both, that the Land is de
// or the row's, no index answers, so each Land read the 11 000 open messages
// of the country for its few hundred.
//
// at is the read's clock, as the statement spells it ($2::timestamptz,
// say): the newest sweep's 30 minutes, whether an Autobahn message is in
// force and the start a message is shown with are judged at it, as the
// rest of the statement is, not at the server's clock (now()).
func trafficEvents(in, at string) string {
	return strings.ReplaceAll(trafficEventsNow(in), "now()", at)
}

// messageColumns are the columns of a traffic message r that trafficEvents
// reads.
const messageColumns = `r.feed_key, r.id, r.source_id, r.publication_id, r.source_feed, r.event_type, r.payload, r.road_number, r.geom, r.overall_start, r.overall_end, r.first_seen_at, r.feed_ts, r.updated_at, r.closed_at, r.deleted_at, r.confidentiality, r.land_code, r.valid_windows, r.referent_from, r.referent_to`

// landMessages are the traffic messages of the Land in, or of every Land for
// de, as a relation trafficEvents reads in place of the table: one branch for
// each, of which one runs.
func landMessages(in string) string {
	return `(select ` + messageColumns + ` from road_events r where ` + in + ` = 'de' union all select ` + messageColumns + ` from road_events r where ` + in + ` <> 'de' and r.land_code = ` + in + `)`
}

// trafficEventsNow is trafficEvents at the server's clock, now(), the one
// word trafficEvents puts the read's clock for.
func trafficEventsNow(in string) string {
	// Outside a Land's read the Land is the one stored with the row, never
	// looked up: an Autobahn row's and a traffic message's land_code.
	state, landA, landR := `b.land_code state_code, null::text placement_source_ref`, `e.land_code`, `e.land_code`
	inLand, messages := ``, `road_events`
	if in != "" {
		state = `b.land_code state_code, case when b.land_code is not null then 'bkg_gvisys' end placement_source_ref`
		landA, landR = autobahnLand, `e.land_code`
		inLand = `
  where ` + in + ` = 'de' or ` + autobahnLand + ` = ` + in
		messages = landMessages(in)
	}
	return `(with newest as (
  select x.road, x.kind, x.at from (
    select s.road, s.kind, s.observed_at as at, max(s.observed_at) over (partition by s.road) road_at from autobahn_sweeps s
    where s.kind = any(` + operatorKinds + `)) x
  where x.at = x.road_at and x.at > now() - interval '30 minutes'),
autobahn as (
  select e.observed_at, e.road, e.kind, e.ext_id, e.title, e.subtitle, e.abnormal_traffic_type, e.delay_s, e.geom, e.source, ` + landA + ` land_code,
         coalesce(e.raw->>'isBlocked', c.blocked) blocked, coalesce(e.raw->>'startTimestamp', c.starts) starts,
         coalesce(e.raw->'description', c.lines) lines, coalesce(e.raw->>'future', c.future) future,
         ` + autobahnWritten + `
  from ` + operatorMessages(operatorAsked{now: "now()", from: `autobahn_events a
      join newest n on n.road = a.road and n.kind = a.kind and n.at = a.observed_at`, where: "true",
		state: `r.event_type = any(` + operatorKinds + `)`}) + ` e
  left join lateral (
    select r.raw->>'isBlocked' blocked, r.raw->>'startTimestamp' starts, r.raw->'description' lines, r.raw->>'future' future
    from autobahn_events r
    where e.raw is null and r.ext_id = e.ext_id and r.raw is not null and r.raw_hash = e.raw_hash
      and r.observed_at <= e.observed_at and r.observed_at >= date_trunc('day', e.observed_at, 'UTC')
    order by r.observed_at desc
    limit 1) c on true` + inLand + `),
b as (
  select 'autobahn:' || a.ext_id event_id,
         case when a.kind like 'closure%' then 'closure' when a.kind = 'roadworks' then 'roadworks'
              when a.kind = 'warning' and a.abnormal_traffic_type = any(array['QUEUING_TRAFFIC', 'STATIONARY_TRAFFIC', 'SLOW_TRAFFIC', 'HEAVY_TRAFFIC']) then 'jam'
              when a.kind = 'warning' then 'hazard' else 'other' end event_kind,
         case when a.kind = 'closure' or a.blocked = 'true' then 'road_closed' when a.kind = 'closure_entry_exit' then 'major'
              when a.kind = 'roadworks' then 'lane_closed'
              when a.kind = 'warning' and a.abnormal_traffic_type = any(array['QUEUING_TRAFFIC', 'STATIONARY_TRAFFIC', 'SLOW_TRAFFIC', 'HEAVY_TRAFFIC'])
                then case when a.delay_s >= 600 then 'major' else 'minor' end
              when a.kind = 'warning' then 'info' else 'other' end severity,
         a.road road_ref, 'motorway' road_class, 'unknown' direction, null::text direction_label,
         ` + autobahnLocation + ` location,
         ` + autobahnStarted + ` valid_from, null::timestamptz valid_to,
         null::int lanes_closed, null::int lanes_total, case when a.delay_s >= 0 then a.delay_s / 60 end delay_min,
         null::int affected_length_m, coalesce(a.title, a.kind) headline,
         (select string_agg(l.line, e'\n' order by l.n)
          from jsonb_array_elements_text(case when jsonb_typeof(a.lines) = 'array' then a.lines end) with ordinality l(line, n)) description,
         'de' text_lang, a.source source_ref, a.ext_id origin_key, null::timestamptz published_at,
         a.observed_at recorded_at, a.observed_at changed_at, null::timestamptz withdrawn_at, 'operator_event' record_class,
         a.subtitle, null::text place_text,
         case a.blocked when 'true' then true when 'false' then false end is_blocked,
         a.abnormal_traffic_type traffic_type, case when a.delay_s >= 0 then a.delay_s end delay_s, null::text confidentiality,
         a.land_code, i.in_force, null::tstzmultirange valid_windows, a.lines validity_lines,
         ` + autobahnShownFrom + ` shown_from,
         case a.kind when 'closure_entry_exit' then 'ramp' when 'closure' then 'carriageway' end closure_scope,
         a.kind note_type, null::text referent_from, null::text referent_to,
         st_x(st_pointonsurface(a.geom::geometry)) note_lon, st_y(st_pointonsurface(a.geom::geometry)) note_lat,
         null::bigint note_ref, not i.in_force and i.ahead is null start_unread
  from autobahn a` + autobahnJudged + `
  union all
  select 'datex:' || e.source_id || ':' || e.publication_id,
         ` + messageKind + `,
         ` + messageSeverity + `,
         e.road_number,
         case when e.road_number ~ '^A ?[0-9]' then 'motorway' when e.road_number ~ '^B ?[0-9]' then 'federal'
              when e.road_number ~ '^(L|S|St) ?[0-9]' then 'state' else 'other' end,
         'unknown', null::text, ` + messagePoint + `,
         coalesce(e.overall_start, e.first_seen_at), e.overall_end,
         null::int, null::int, null::int, null::int, coalesce(e.event_type, 'situation'), null::text, 'de',
         e.source_feed, e.publication_id, e.feed_ts, e.first_seen_at, e.updated_at, e.closed_at, 'traffic_message',
         null::text, null::text, null::boolean, null::text, null::int, e.confidentiality, ` + landR + `, true, e.valid_windows, null::jsonb,
         ` + trafficShownFrom + `, null::text,
         e.event_type, e.referent_from, e.referent_to,
         st_x(st_centroid(e.geom)), st_y(st_centroid(e.geom)), e.id, false
  from ` + messages + ` e
  where e.deleted_at is null and ` + notOperators("e") + `)
select b.event_id, b.event_kind, b.severity, b.road_ref, b.road_class, b.direction, b.direction_label, b.location,
       b.valid_from, b.valid_to, b.lanes_closed, b.lanes_total, b.delay_min, b.affected_length_m, b.headline,
       b.description, b.text_lang, b.source_ref, b.origin_key, b.published_at, b.recorded_at, b.changed_at,
       b.withdrawn_at, b.record_class, b.subtitle, b.place_text, b.is_blocked, b.traffic_type, b.delay_s,
       array[b.source_ref] source_refs,
       case when coalesce(b.confidentiality, 'noRestriction') <> 'noRestriction' then 'withhold'
            else coalesce(k.display_class, 'open') end display_class,
       coalesce(k.audience, 'public') audience, b.confidentiality, k.origin_restriction, b.in_force, b.valid_windows, b.validity_lines, b.shown_from, b.closure_scope,
       b.note_type, b.referent_from, b.referent_to, b.note_lon, b.note_lat, b.note_ref, b.start_unread, ` + state + `
from b
` + eventRulePerRow + `
where not coalesce(k.excluded, false))`
}

// judgedOnce is the situations q (trafficEventsOf) with a traffic message's kind
// and severity, regular expressions over its record type, found once. A Land's
// list names them in its filter, its order and its columns, and the planner put
// the whole expression in each place: for all of Germany, thousands of
// situations judged up to four times (offset 0 keeps each in its own place).
func judgedOnce(q string) string {
	return rewriteExactly(q,
		rewrite{old: "         " + messageKind + ",\n         " + messageSeverity + ",", times: 1, new: "         j.kind,\n         j.severity,"},
		rewrite{old: " e\n  where e.deleted_at is null", times: 1, new: ` e
  cross join lateral (select ` + messageKind + ` kind, ` + messageSeverity + ` severity offset 0) j
  where e.deleted_at is null`})
}

// messageKind is the kind of the traffic message e (event_kind), by its record
// type.
const messageKind = `case when ` + recommended + ` then 'recommendation'
              when e.event_type ~* '(maintenance|roadworks|construction)' then 'roadworks'
              when e.event_type ~* '(accident|unfall)' then 'accident'
              when e.event_type ~* 'abnormaltraffic' then case when ` + jamShaped + ` then 'jam' else 'restriction' end
              when e.event_type ~* '(weather|environment)' then 'weather'
              when e.event_type ~* '(closure|sperrung)' then 'closure'
              when e.event_type ~* '(speedmanagement|restriction|reroutingmanagement|carriagewayorlanemanagement|networkmanagement)' then 'restriction'
              when e.event_type ~* '(obstruction|hazard|animal|vehicle|equipment)' then 'hazard'
              else 'other' end`

// messageSeverity is the severity of the traffic message e, by its record type.
const messageSeverity = `case when ` + recommended + ` then 'info'
              when e.event_type ~* '(closure|sperrung)' then 'road_closed'
              when e.event_type ~* '(accident|unfall)' then 'major'
              when e.event_type ~* '(maintenance|roadworks|construction)' then 'lane_closed'
              when e.event_type ~* '(abnormaltraffic|speedmanagement|restriction|reroutingmanagement|carriagewayorlanemanagement|networkmanagement)' then 'minor'
              when e.event_type ~* '(weather|environment|obstruction|hazard|animal|vehicle|equipment)' then 'info'
              else 'other' end`

// messagePoint is the point the traffic message e is placed at, as the index
// road_events_contract_location has it.
const messagePoint = `st_pointonsurface(e.geom)::geometry(Point,4326)`

// autobahnLocation is an Autobahn situation's location: its point, as
// stored. autobahn_events.geom is a geography(Point,4326), and a point's
// point on the surface is the point itself, so the value is the one
// st_pointonsurface(a.geom::geometry) gave; but a read by radius tests the
// location of every situation of the newest sweeps (about 1 900 on prod),
// and computing the point on the surface for each was a third of
// api_area_messages' time on prod (2026-12-21: 24 ms to 16 ms, same rows).
const autobahnLocation = `a.geom::geometry(Point,4326)`

// eventRulePerRow is trafficEvents' match of the source rules for each
// situation, by its source.
const eventRulePerRow = `left join lateral (select k.excluded, k.audience, k.display_class, k.origin_restriction from contract_source_rules k
                   where b.source_ref ~ k.pattern order by k.priority limit 1) k on true`

// trafficEventsOf is trafficEvents for a statement that keeps only the
// situations of the families $1 (text[]): the source rules are matched once
// per family of $1 (rulesOfFamilies), not once per situation, and each
// situation looks its source up there. A situation of another source finds
// no rule and is left out by the statement's own filter on $1. On prod the
// rule match per situation was most of the motorway list's and the lamps'
// time (thousands of situations, a regular expression test each).
func trafficEventsOf(in, at string) string {
	return strings.Replace(trafficEvents(in, at), eventRulePerRow, rulesOfFamilies("b.source_ref"), 1)
}

// messagesStand is which rows of road_events the situations' traffic messages
// are (trafficEventsNow): those not deleted that are not the road operator's.
var messagesStand = `where e.deleted_at is null and ` + notOperators("e")

// operatorBuilt is where the situations have read the road operator's messages
// (trafficEventsNow), before a situation is built of them.
const operatorBuilt = `
    limit 1) c on true),
b as (`

// onOperatorRoads is the situations q (trafficEventsNow) with the road
// operator's messages kept to the roads that on tells, in each table they may be in.
func onOperatorRoads(q string, on func(road string) string) string {
	q = replaceOnce(q, `where s.kind = any(`+operatorKinds+`)) x`, `where s.kind = any(`+operatorKinds+`)
      and `+on("s.road")+`) x`)
	return replaceOnce(q, `r.event_type = any(`+operatorKinds+`))`, `r.event_type = any(`+operatorKinds+`)
       and `+on("r.road_number")+`)`)
}

// trafficEventsOnRoads is trafficEventsOf for the situations of the roads
// in (text[], canonical references) alone: each branch keeps only its rows
// of those roads before it builds a situation, so a count over a few roads
// does not build every situation in the country (mcp #289 A8). A motorway's
// newest sweep is per road, so keeping its roads first changes none.
func trafficEventsOnRoads(in, at string) string {
	out := onOperatorRoads(trafficEventsOf("", at), func(road string) string { return fmt.Sprintf(canonicalRef, road) + ` = any(` + in + `)` })
	for _, r := range [][2]string{
		{messagesStand + `)`, messagesStand + ` and ` + fmt.Sprintf(canonicalRef, "e.road_number") + ` = any(` + in + `))`},
	} {
		// Each filter is found once (TestEachBranchKeepsOnlyTheRoadsAsked).
		out = strings.Replace(out, r[0], r[1], 1)
	}
	return out
}

// trafficEventsNearJunctions is trafficEventsOnRoads keeping, in each
// branch, only the rows whose point (the situation's location) lies within
// reach metres of one of the junctions codes (int4[], location codes of
// the BASt list) before a situation is built. A junction's lamp places
// only a situation within reach of that junction's own point (st_dwithin of
// the same point and the same junction), so the rows kept are a superset of
// those it places, and every situation it places is built as before. The
// whole road's situations were built for a handful of junctions: 576 rows
// built, 11 placed, 135 of 215 ms in the motorway branch's validity checks
// (prod, 2026-12-15). The junctions are one collection, read once, so a
// row's point is worked out once, not once per junction; its distance to
// the collection is found on the sphere and then measured on the spheroid,
// which may name another junction than the nearest by at most a few in a
// thousand of the distance, so the reach is widened by one in a hundred.
func trafficEventsNearJunctions(in, at, codes, reach string) string {
	near := func(point string) string {
		return `st_dwithin((select st_collect(nj.geom::geometry)::geography from tmc_locations nj
                     where nj.cid = 58 and nj.tabcd = 1 and nj.lcd = any(` + codes + `)),
                    ` + point + `::geography, 1.01 * ` + reach + `)`
	}
	out := trafficEventsOnRoads(in, at)
	for _, r := range [][2]string{
		{operatorBuilt, `
    limit 1) c on true
  where ` + near(`st_pointonsurface(e.geom::geometry)::geometry(Point,4326)`) + `),
b as (`},
		{messagesStand + ` and ` + fmt.Sprintf(canonicalRef, "e.road_number") + ` = any(` + in + `))`,
			messagesStand + ` and ` + fmt.Sprintf(canonicalRef, "e.road_number") + ` = any(` + in + `)
    and ` + near(`st_pointonsurface(e.geom)::geometry(Point,4326)`) + `)`},
	} {
		// Each filter is found once (TestEachBranchKeepsOnlyTheRowsNearTheJunctions).
		out = strings.Replace(out, r[0], r[1], 1)
	}
	return out
}

// filterArgs are the arguments $1 to $7 of situationFilter.
func filterArgs(f roads.Filter, families []string, now time.Time) []any {
	kinds, other := f.KnownKinds()
	return []any{families, now, codes(kinds), other, codes(roads.Kinds[:len(roads.Kinds)-1]), codes(roads.Ordered()), f.MinSeverity.Floor()}
}

// nextChange is, over the rows (as x) a scope read selects that have not
// ended at $2 (now), the earliest instant after now at which one starts or
// ends: its start when it starts after now, else its end, or sooner a bound
// of one of its validity windows (x.window_change: a night closure's lamp
// changes when its window opens); null when none does.
const nextChange = `min(least(case when x.valid_from > $2 then x.valid_from else x.valid_to end, x.window_change))`

// messagesSelect aggregates the lamp's view of every situation in the scope
// as a JSON array of {"r": record, "k": kind, "h": headline, "s": subtitle,
// "t": description, "p": place words, "b": blocked, "y": traffic type,
// "ds": delay in seconds, "d": delay in minutes}, null when the scope holds
// none; and the scope's next change (nextChange). It reads the scope's
// situations that have not ended, so one that starts later is seen too; only
// those active at now are aggregated.
func messagesSelect(in string) string {
	return `select ` + messagesAgg + `,
       ` + nextChange + `
` + messagesFrom(in)
}

// messagesAgg is the lamp's view of the situations of messagesFrom active
// at $2, as messagesSelect aggregates it: begun, in force, and, when a
// traffic message states validity windows, within one of them. A closure
// published for a later night is listed and gives the lamp no reason
// before its window opens.
//
// A traffic message's in_force is true, as the read contract's situations
// state it, and its start and windows are judged here at $2; the lamp does
// not read road_event_in_force, the road status's rule of a plan entry
// (motorway_sql.go, planInForce): that rule reads the validity a plan
// entry's payload states, which the situations the lamp aggregates do not
// carry, and the parity tests hold the lamp to the read contract's
// situations.
const messagesAgg = `jsonb_agg(distinct jsonb_build_object('r', e.record_class, 'k', e.event_kind, 'h', e.headline,
                                         's', e.subtitle, 't', e.description, 'p', e.place_text,
                                         'b', coalesce(e.is_blocked, false), 'y', e.traffic_type,
                                         'ds', e.delay_s, 'd', ` + roadDelayMin + `)) filter (where e.valid_from <= $2 and e.in_force
                                         and (e.valid_windows is null or e.valid_windows @> $2::timestamptz))`

// messagesFrom reads the situations of the families $1 that have not ended
// at $2, with their Land when they may lie in the Land in (trafficEvents).
func messagesFrom(in string) string {
	return `from ` + trafficEventsOf(in, "$2::timestamptz") + ` e
cross join lateral (select e.valid_from, e.valid_to,
                           (select min(b.at) from unnest(e.valid_windows) w(r)
                            cross join lateral (values (lower(w.r)), (upper(w.r))) b(at) where b.at > $2) window_change) x
where e.withdrawn_at is null
  and ` + eventOfFamilies + `
  and ` + eventPermitted + `
  and (e.valid_to is null or e.valid_to > $2::timestamptz)`
}

// storedMessage is one element of messagesSelect, in stored codes.
type storedMessage struct {
	Record      string  `json:"r"`
	Kind        string  `json:"k"`
	Headline    string  `json:"h"`
	Subtitle    *string `json:"s"`
	Description *string `json:"t"`
	PlaceText   *string `json:"p"`
	Blocked     bool    `json:"b"`
	TrafficType *string `json:"y"`
	DelayS      *int    `json:"ds"`
	DelayMin    *int    `json:"d"`
}

// sourcesSelect reads the freshness of the given families and the newest
// confirmation of those that have a freshness row. $1 families. A family is
// a registered source of the platform that its rule does not exclude and
// whose licence is not pending; it is stale after three of its cadences,
// its own or else its status row's; its freshness is its status
// row's.
var sourcesSelect = opaqueNamed("api_road_sources", `select s.source_ref,
       3 * coalesce(s.cadence_s, d.cadence_s),
       d.last_changed_at, d.key is not null, d.held_since, d.cadence_s::float8, coalesce(d.paused, false)
from contract_sources s
left join lateral (select k.excluded from contract_source_rules k where s.source_ref ~ k.pattern order by k.priority limit 1) k on true
left join (select v.key, v.last_changed_at, v.held_since, v.cadence_s, v.paused from `+feedStatus+` v where v.key = any($1)) d on d.key = s.source_ref
where s.source_ref = any($1) and not coalesce(k.excluded, false) and coalesce(s.licence_code, '') !~* '^pending'
order by s.source_ref`, "text[]")

// coverageSelect reads which of the given families cover the traffic
// messages of the given states. $1 states, $2 families. Coverage is the
// platform's own measure of the families, open to every key.
var coverageSelect = named("api_road_coverage", `
select m.state_code, m.source_ref, m.coverage_role, m.current_only
from message_coverage_sources m
where m.state_code = any((select $1::text[])::text[]) and m.source_ref = any((select $2::text[])::text[])
order by m.state_code, m.source_ref`, "text[]", "text[]")

// statesOf is the statement name of the sorted Länder, as one array, of the
// junctions the select junctions yields (one Land code a row, state_code).
func statesOf(name, junctions string, types ...string) stmt {
	return named(name, `select coalesce(array_agg(distinct state_code order by state_code) filter (where state_code is not null), '{}')
from (`+junctions+`) j`, types...)
}

// The Länder of a scope. On a road those of its junctions (a motorway
// point's reference is A and digits, as written, its canonical form); near a
// point those of the junctions within $3 metres of ($2, $1), else that of the
// junction nearest on the plane, in degrees (looked for no farther than the
// one nearest in metres lies on the plane: a degree is nowhere longer than
// 112 000 metres, so none nearer on the plane lies outside; without it every
// junction of the country was sorted); in a state the state itself, or for de every Land of
// the region register. A junction's Land is the platform's
// (contract_junction_land: the Land of the nearest municipality).
var (
	statesOnRoad = statesOf("api_states_road", `select contract_junction_land(t.geom) state_code from tmc_locations t
where t.road_number = (select $1::text) and `+motorwayJunctions, "text")
	// statesOnRoadStretch are those of the junctions of a stretch, $2 their
	// location codes.
	statesOnRoadStretch = statesOf("api_states_road_stretch", `select contract_junction_land(t.geom) state_code from tmc_locations t
where t.road_number = (select $1::text) and `+motorwayJunctions+` and t.lcd = any((select $2::int4[])::int4[])`, "text", "int4[]")
	statesNear = statesOf("api_states_near", `with here as (select st_setsrid(st_makepoint((select $2::float8), (select $1::float8)), 4326) g),
near as (select contract_junction_land(t.geom) state_code from tmc_locations t, here
         where st_dwithin(t.geom::geometry(Point,4326)::geography, here.g::geography, (select $3::float8)) and `+motorwayJunctions+`)
select state_code from near
union all
select (select contract_junction_land(t.geom) from tmc_locations t, here where `+motorwayJunctions+`
          and st_dwithin(t.geom::geometry(Point,4326)::geography, here.g::geography, (
            select n.reach from here h cross join lateral (
              select 1 + 112000 * (k.geom::geometry(Point,4326) <-> h.g) reach from tmc_locations k where `+strings.ReplaceAll(motorwayJunctions, "t.", "k.")+`
              order by k.geom::geometry(Point,4326)::geography <-> h.g::geography limit 1) n))
        order by t.geom::geometry(Point,4326) <-> here.g, t.cid || ':' || t.tabcd || ':' || t.lcd limit 1)
where not exists (select 1 from near)`, "float8", "float8", "float8")
	statesInState = named("api_states_state", `select case when (select $1::text) = 'de'
  then (select coalesce(array_agg(a.ags order by a.ags), '{}') from ags_regions a where a.level = 'land')
  else array[(select $1::text)] end`, "text")
)

// sourcesOf collects the rows of sourcesSelect: the freshness of every
// family, and into confirmations the newest confirmation of each that has a
// freshness row.
func sourcesOf(rows pgx.Rows, confirmations map[string]ampel.Confirmation) ([]provenance.Family, error) {
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (provenance.Family, error) {
		var (
			f          provenance.Family
			staleAfter *int64
			held       bool
			c          ampel.Confirmation
		)
		err := r.Scan(&f.Source.Family, &staleAfter, &f.DataAsOf, &held, &c.At, &c.IntervalS, &c.Paused)
		f.StaleAfter, f.NeverStale = threshold(staleAfter)
		if held {
			confirmations[f.Source.Family] = c
		}
		return f, err
	})
}

// roadSources is one read of sourcesSelect: the families' freshness and the
// newest confirmation of each that has a freshness row.
type roadSources struct {
	families      []provenance.Family
	confirmations map[string]ampel.Confirmation
}

// readSources reads sourcesSelect of families in tx, the confirmations into
// confirmations (sourcesOf), or answers the read of the same families at the
// same versions, or of any other read without versions, kept within
// db.provenance_status_ttl (sourcesMemo, memoKey).
func (s *Store) readSources(ctx context.Context, tx pgx.Tx, families []string, confirmations map[string]ampel.Confirmation) ([]provenance.Family, error) {
	key := memoKey(ctx, families)
	if v, ok := s.sourcesMemo.get(key, s.nowFn()); ok {
		maps.Copy(confirmations, v.confirmations)
		return slices.Clone(v.families), nil
	}
	at := s.nowFn()
	read := map[string]ampel.Confirmation{}
	res, _ := run(ctx, tx, sourcesSelect, families)
	fams, err := sourcesOf(res, read)
	maps.Copy(confirmations, read)
	if err == nil {
		s.sourcesMemo.put(key, at, roadSources{families: slices.Clone(fams), confirmations: read})
	}
	return fams, err
}

// coverageRow is one row of coverageSelect.
type coverageRow struct {
	State, Source, Role string
	CurrentOnly         bool
}

// coverageOf gathers the coverage rows of the states in scope by state.
func coverageOf(rows pgx.Rows) (map[string]ampel.Coverage, error) {
	read, err := pgx.CollectRows(rows, pgx.RowToStructByPos[coverageRow])
	out := map[string]ampel.Coverage{}
	for _, r := range read {
		c := out[r.State]
		if r.Role == "own" {
			c.Own = append(c.Own, r.Source)
			if r.CurrentOnly {
				c.CurrentOnly = append(c.CurrentOnly, r.Source)
			}
		} else {
			c.Carried = append(c.Carried, r.Source)
		}
		out[r.State] = c
	}
	return out, err
}

// lampWarnings is the statement name of the weather warnings that have not
// ended under cond, the scope's area condition over $3 onwards (of types):
// those in force are the lamp's, and the earliest start or end after now of
// any is when the scope changes. A warning is published (begun or not, not
// deleted), not withdrawn and not cancelled, of the families $1, and has not
// ended at $2. The names of the sources come after types (sourceNames).
func lampWarnings(name, cond string, types ...string) stmt {
	names := "$" + strconv.Itoa(3+len(types))
	return named(name, lampRowSelect(names)+`
from domains.weather_warnings w
where `+lampOpenFilter(names)+`
  and `+cond+`
order by w.level::int desc, 'dwd:' || w.id`, append(append([]string{"text[]", "timestamptz"}, types...), "jsonb")...)
}

// lampStateOrder is the second key of a Land's warnings, the warning's id as
// the lamp's other reads order it ('dwd:' and the number, as text), compared
// byte by byte. The id is 'dwd:' and decimal digits, which the database's own
// collation and "C" order alike (digits ascend in both, and a prefix sorts
// first), so the rows and their order are those of the plain key; the
// database's collation compares each pair through the C library, and a Land
// under a wide weather warning sorts thousands of rows (on prod 2026-12-22,
// 7 255 open warnings, 3 436 of them Bavaria's: the sort was 40 ms of a
// 65 ms read of Germany, 15 ms with this key).
const lampStateOrder = `('dwd:' || w.id) collate "C"`

// lampRowSelect is the row of a lamp's warning, of w: its family, its
// level, whether it has begun at $2, and its next start or end.
func lampRowSelect(names string) string {
	return `
select ` + warningFamily("w", names) + `, w.level::int, w.valid_from <= (select $2::timestamptz),
  case when w.valid_from > (select $2::timestamptz) then w.valid_from else w.valid_to end`
}

// lampOpenFilter is lampWarnings' condition on a warning, w, before its
// scope's.
func lampOpenFilter(names string) string {
	return `w.valid_from is not null and w.closed_at is null
  and coalesce(w.closed_reason, '') <> 'withdrawn'
  and ` + warningOfFamilies("w", "$1", names) + `
  and (w.valid_to is null or w.valid_to > (select $2::timestamptz))`
}

// The lamp's warnings by scope. On a road they are those on the location-code
// points of the road's junctions, as the platform's motorway page and its
// motorway status place a DWD warning on the points of the road, not on the
// districts the road crosses; at a point those whose own area reaches within
// the radius, as the platform's warnings at a point test the warning's area;
// in a state those whose cell key names the state in its first two digits.
// A road's points are read by the road's own reference (a motorway point's
// reference is A and digits, as written, so it is its canonical form), and
// each point finds the open warnings on it through their area's GiST.
var (
	warningsOnRoad = lampWarnings("api_lamp_warnings_road", `w.id in (select o.id from tmc_locations t
               join domains.weather_warnings o on st_intersects(o.geom, t.geom::geometry(Point,4326))
                 and o.closed_at is null
               where t.road_number = (select $3::text) and `+motorwayJunctions+`)`, "text")
	// warningsOnRoadStretch are those on the junctions of a stretch: $4
	// their location codes.
	warningsOnRoadStretch = lampWarnings("api_lamp_warnings_road_stretch", `w.id in (select o.id from tmc_locations t
               join domains.weather_warnings o on st_intersects(o.geom, t.geom::geometry(Point,4326))
                 and o.closed_at is null
               where t.road_number = (select $3::text) and `+motorwayJunctions+`
                 and t.lcd = any((select $4::int4[])::int4[]))`, "text", "int4[]")
	// warningsNear are those whose area reaches within $5 metres of the
	// point: first the open areas' index finds those whose box meets a box
	// about the point no smaller than the radius (a degree of latitude is
	// over 110 km, one of longitude over 110 km times the cosine of the
	// farthest latitude), then the distance decides on the spheroid, as the
	// platform's geography read did (without the box no index holds the
	// test: 420 ms on a million versions, 0.6 ms with it).
	warningsNear = lampWarnings("api_lamp_warnings_near", `w.geom is not null
  and w.geom && st_expand(st_setsrid(st_makepoint((select $4::float8), (select $3::float8)), 4326),
    (select $5::float8) / (110000 * cos(radians(least(89, abs((select $3::float8)) + (select $5::float8) / 110000)))), (select $5::float8) / 110000)
  and st_dwithin(w.geom::geography, st_setsrid(st_makepoint((select $4::float8), (select $3::float8)), 4326)::geography, (select $5::float8))`,
		"float8", "float8", "float8")
	// warningsInState are a Land's (lampWarnings): Germany's ("de") every
	// warning, a Land's those of its Gemeinde and coast cells (8 and 7, then
	// the Gemeinde key), whose first two digits are the Land. The two are
	// branches of a union, each guarded by the scope, so a Land reads its
	// own warnings on the open warnings' Land index (viafrei-database 0393),
	// not every open warning of the country, as one condition with an or
	// read them (on prod 11 ms for a Land with no warning, 4 227 rows read).
	warningsInState = named("api_lamp_warnings_state", lampRowSelect("$4")+`
from (select w.id, w.source_id, w.level, w.valid_from, w.valid_to
        from domains.weather_warnings w
       where `+lampOpenFilter("$4")+` and (select $3::text) = 'de'
      union all
      select w.id, w.source_id, w.level, w.valid_from, w.valid_to
        from domains.weather_warnings w
       where `+lampOpenFilter("$4")+` and (select $3::text) <> 'de'
         and left(w.warncell_id, 1) in ('7', '8') and substr(w.warncell_id, 2, 2) = (select $3::text)) w
order by w.level::int desc, `+lampStateOrder, "text[]", "timestamptz", "text", "jsonb")
)

// scope is one read of the lamp's scope, run in the page's snapshot.
type scope struct {
	messages stmt
	args     []any
	// warnings reads the weather warnings of the scope (lampWarnings), its
	// area condition over $3 onwards of warningArgs.
	warnings    stmt
	warningArgs []any
	// states selects the codes of the states in scope, over stateArgs.
	states    stmt
	stateArgs []any
	// placed selects the families that placed the scope's situations in a
	// Land, over args; empty when the scope is no Land.
	placed stmt
	// covering selects, over coveringArgs, the families read that hold a
	// situation on a road of an unregistered road's class; empty for any
	// other scope.
	covering     stmt
	coveringArgs []any
	// byRoad marks a Land's list, which also counts its situations by road
	// and, on those roads, anywhere (listedRoads).
	byRoad bool
	// elsewhere marks a Land's read that answers the situations its roads
	// hold elsewhere: every Land but de.
	elsewhere bool
	// motorways is, for a Land's read, the Land (de: every Land) whose
	// motorways are counted (stateMotorways); empty for any other scope.
	motorways string
	// twinned marks the list near a point, which names the families of the
	// works each situation stands for (domainTwins) and a city roadwork's
	// place and parties (worksListed).
	twinned bool
}

// coveringSelect reads which of the given families hold a situation that
// has not ended on a road of a class, in name order. $1 families, $2 the
// stored class, $3 now.
var coveringSelect = opaqueNamed("api_road_covering", `select coalesce(array_agg(f order by f), '{}')
from unnest($1::text[]) f
where exists (select 1 from `+trafficEvents("", "$3::timestamptz")+` e
              where e.source_ref = f and e.withdrawn_at is null and e.road_class = $2
                and (e.valid_to is null or e.valid_to > $3)
                and `+eventPermitted+`)`, "text[]", "text", "timestamptz")

// counted is a listed situation and, by family, how many situations the
// list's filters keep before the limit.
type counted struct {
	situation roads.Situation
	counts    map[string]int
	// byRoad are the kept situations by road, and anywhere those on the
	// same roads wherever they lie, for a list that counts them.
	byRoad, anywhere map[string]int
}

// scanCounted reads a listed situation and the counts by family.
func scanCounted(r pgx.CollectableRow) (counted, error) {
	var c counted
	s, err := scanSituationWith(r, &c.counts, &c.situation.AlsoFrom)
	s.AlsoFrom = c.situation.AlsoFrom
	c.situation = s
	return c, err
}

// scanCountedTwinned reads a listed situation near a point, the counts by
// family, the families of the works it stands for (domainTwins) and a city
// roadwork's place, parties and facts (worksListed). A party's name not on the
// reviewed list ends here: only their number goes on (roads.WorksParties).
func scanCountedTwinned(r pgx.CollectableRow) (counted, error) {
	var (
		c     counted
		also  []string
		place *string
		names map[string]*string
		work  *roads.PublishedWork
		parts []storedSection
	)
	s, err := scanSituationWith(r, &c.counts, &also, &place, &names, &work, &parts)
	s.AlsoFrom = also
	s.CleanCityWork(place)
	s.Works, s.WorksUnlisted = roads.WorksParties(names)
	if work != nil {
		s.StateWork(*work)
	}
	for _, p := range parts {
		s.AddSection(p.situation(s))
	}
	c.situation = s
	return c, err
}

// storedSection is a section of a city roadwork as worksListed answers it.
type storedSection struct {
	ID, Key, Kind, Severity string
	Lat, Lon                float64
	From, Updated           time.Time
	Until                   *time.Time
	Place                   *string
	Distance                int
	Parties                 map[string]*string
	Work                    roads.PublishedWork
}

// situation is p, a section of the work of, as a situation of its own.
func (p storedSection) situation(of roads.Situation) roads.Situation {
	v := roads.Situation{ID: p.ID, Family: of.Family, OriginKey: p.Key, Kind: roads.MapKind(p.Kind), Severity: roads.MapSeverity(p.Severity),
		Location: &geo.Point{Lat: p.Lat, Lon: p.Lon}, From: p.From, Until: p.Until, UpdatedAt: p.Updated, DistanceM: &p.Distance,
		Description: of.Description, PlaceText: roads.WorksPlace(p.Place)}
	v.Works, v.WorksUnlisted = roads.WorksParties(p.Parties)
	v.StateWork(p.Work)
	return v
}

// scanCountedByRoad reads a listed situation, the counts by family, the
// counts by road and those on the same roads anywhere.
func scanCountedByRoad(r pgx.CollectableRow) (counted, error) {
	var c counted
	s, err := scanSituationWith(r, &c.counts, &c.byRoad, &c.anywhere, &c.situation.AlsoFrom)
	s.AlsoFrom = c.situation.AlsoFrom
	c.situation = s
	return c, err
}

// scanSituation reads one situation.
func scanSituation(r pgx.CollectableRow) (roads.Situation, error) {
	return scanSituationWith(r)
}

// scanSituationWith reads one situation, then the extra columns into extra.
func scanSituationWith(r pgx.CollectableRow, extra ...any) (roads.Situation, error) {
	var (
		v                                      roads.Situation
		kind, severity, class, direction       string
		road                                   *string
		lat, lon                               *float64
		from, updated                          time.Time
		until                                  *time.Time
		headline, lang                         string
		lanesClosed, lanesTotal, delay, length *int
		scope                                  *string
		noteLon, noteLat                       *float64
	)
	err := r.Scan(append([]any{&v.ID, &v.Family, &kind, &severity, &road, &class,
		&direction, &v.Towards, &lat, &lon, &from, &until,
		&lanesClosed, &lanesTotal, &delay, &length, &headline, &v.Description,
		&lang, &updated, &v.Subtitle, &v.Blocked, &scope, &v.OriginKey, &v.State,
		&v.Note.EventType, &v.Note.PlaceWords, &v.Note.ReferentFrom, &v.Note.ReferentTo, &noteLon, &noteLat, &v.Note.JamRecord, &v.Note.WorksText, &v.Note.WorksKind, &v.WordsPhase, &v.StartUnknown, &v.AtKm, &v.DistanceM}, extra...)...)
	if noteLat != nil && noteLon != nil {
		v.Note.Road, v.Note.At = road, &geo.Point{Lat: *noteLat, Lon: *noteLon}
	}
	if scope != nil {
		v.ClosureScope = roads.ClosureScope(*scope)
	}
	v.EventKey = eventKey(v.ID, v.Family, v.OriginKey)
	// The road operator's rows hold the list it published them in as
	// their note's type.
	if v.Family == roads.MotorwayFamily {
		v.AutobahnList = v.Note.EventType
	}
	// The road operator publishes no direction label: its subtitle signs
	// the destination, as the platform's motorway page reads it.
	if v.Towards == nil && v.Family == roads.MotorwayFamily {
		v.Towards = roads.OperatorTowards(v.Subtitle)
	}
	s := &v
	if kind == "jam" {
		s.JamEnd = roads.JamEndOf(s.Description)
	}
	s.Kind, s.Severity, s.Class, s.Direction = roads.MapKind(kind), roads.MapSeverity(severity), roads.MapClass(class), roads.MapDirection(direction)
	if road != nil {
		c := roads.Canonical(*road)
		s.Road = &c
	}
	if lat != nil && lon != nil {
		s.Location = &geo.Point{Lat: *lat, Lon: *lon}
	}
	s.From, s.UpdatedAt = from.UTC(), updated.UTC()
	if until != nil {
		u := until.UTC()
		s.Until = &u
	}
	s.LanesClosed, s.LanesTotal, s.DelayMin, s.LengthM = lanesClosed, lanesTotal, delay, length
	s.Headline, s.TextLanguage = roads.PublishedHeadline(v.ID, headline, v.Note.EventType), lang
	return v, err
}

// scanOne scans the one row of rows (a statement run) into dest: no row is
// pgx.ErrNoRows, as a QueryRow scan answers.
func scanOne(rows pgx.Rows, _ error) func(dest ...any) error {
	return func(dest ...any) error {
		_, err := pgx.CollectExactlyOneRow(rows, func(r pgx.CollectableRow) (struct{}, error) { return struct{}{}, r.Scan(dest...) })
		return err
	}
}

// read runs the page query and the reads of the lamp's scope (its
// situations, the weather warnings in force there when a weather family is
// read, the freshness and newest confirmation of every family read, the
// states in scope and which roads families read cover their traffic
// messages) in one snapshot.
func (s *Store) read(ctx context.Context, list stmt, listArgs []any, limit int, fams roads.Families, now time.Time, sc scope) (roads.Page, error) {
	// The page and its messages are built inside the read and handed back
	// by ReadValue, so nothing the caller holds is written after a read that
	// ran past its deadline.
	type snapshot struct {
		scope  roads.Page
		list   listRead
		stored []storedMessage
	}
	// The registers the situations are placed on, from the road shapes.
	shapes, err := s.roadShapes(ctx)
	if err != nil {
		return roads.Page{}, err
	}
	snap, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (snapshot, error) {
		l, err := s.readList(ctx, tx, shapes, list, listArgs, sc)
		if err != nil {
			return snapshot{}, err
		}
		out := roads.Page{Confirmations: map[string]ampel.Confirmation{}}
		stored, err := s.readScope(ctx, tx, fams, now, sc, &out)
		if err != nil {
			return snapshot{}, err
		}
		return snapshot{out, l, stored}, nil
	})
	if err != nil {
		return roads.Page{}, err
	}
	return pageOf(snap.scope, snap.list, snap.stored, limit), nil
}

// listRead is one list of a read: its rows, placed on their registers, the
// counts of its whole filtered set by family, and, for a Land but de, the
// situations its roads hold elsewhere (nil for any other scope).
type listRead struct {
	items     []roads.Situation
	counts    map[string]int
	elsewhere map[string]int
}

// readList reads one list of sc's scope in tx and places its situations.
func (s *Store) readList(ctx context.Context, tx pgx.Tx, shapes map[string]roadShape, list stmt, listArgs []any, sc scope) (listRead, error) {
	res, _ := run(ctx, tx, list, listArgs...)
	scan := scanCounted
	if sc.byRoad {
		scan = scanCountedByRoad
	}
	if sc.twinned {
		scan = scanCountedTwinned
	}
	rows, err := pgx.CollectRows(res, scan)
	// Every row carries the counts of the whole filtered set, the families
	// past the limit too; none listed is none counted.
	out := listRead{items: make([]roads.Situation, len(rows)), counts: map[string]int{}}
	byRoad, anywhere := map[string]int{}, map[string]int(nil)
	for i, r := range rows {
		out.items[i], out.counts = r.situation, r.counts
		if r.byRoad != nil {
			byRoad = r.byRoad
		}
		if r.anywhere != nil {
			anywhere = r.anywhere
		}
	}
	if err != nil {
		return listRead{}, err
	}
	if err := s.placeSituations(ctx, tx, shapes, out.items); err != nil {
		return listRead{}, err
	}
	if sc.elsewhere {
		out.elsewhere = map[string]int{}
		for road, n := range anywhere {
			if n > byRoad[road] {
				out.elsewhere[road] = n - byRoad[road]
			}
		}
	}
	return out, nil
}

// readScope reads in tx what the lamp and the answer read over sc's whole
// scope, whatever a list keeps, into out: the lamp's view of the situations,
// the warnings, the families' freshness, the states, the placing families,
// a Land's motorway counts, an unregistered road's covering families and the
// coverage. It answers the stored messages.
func (s *Store) readScope(ctx context.Context, tx pgx.Tx, fams roads.Families, now time.Time, sc scope, out *roads.Page) ([]storedMessage, error) {
	var stored []storedMessage
	// The scope's situations, warnings and states need nothing of each other.
	calls := []call{{sc.messages, sc.args}, {sc.states, sc.stateArgs}}
	if len(fams.Weather) > 0 {
		// One read of the warnings that have not ended: those in force are
		// the lamp's, and the earliest start or end after now of any is when
		// the scope changes.
		calls = append(calls, call{sc.warnings, append(append([]any{fams.Weather, now}, sc.warningArgs...), s.sourceNames())})
	}
	scans := []func(pgx.Rows) error{
		func(rows pgx.Rows) error { return scanOne(rows, nil)(&stored, &out.NextChange) },
		func(rows pgx.Rows) (err error) {
			out.States, err = pgx.CollectExactlyOneRow(rows, pgx.RowTo[[]string])
			return err
		},
		func(res pgx.Rows) error {
			// A read that found none is an empty list, never nil: nil
			// means the warnings were not read.
			out.Warnings = []roads.Warning{}
			var w roads.Warning
			var inForce bool
			var next *time.Time
			_, err := pgx.ForEachRow(res, []any{&w.Family, &w.Level, &inForce, &next}, func() error {
				if inForce {
					out.Warnings = append(out.Warnings, w)
				}
				if next != nil && (out.NextChange == nil || next.Before(*out.NextChange)) {
					out.NextChange = next
				}
				return nil
			})
			return err
		},
	}
	if err := runAll(ctx, tx, calls, false, func(i int, rows pgx.Rows) error { return scans[i](rows) }); err != nil {
		return nil, err
	}
	// The other reads in order; the first that fails ends the snapshot.
	for _, step := range []func() error{
		func() (err error) {
			out.Sources, err = s.readSources(ctx, tx, append(slices.Clone(fams.Roads), fams.Weather...), out.Confirmations)
			return err
		},
		func() error {
			if sc.placed.Name == "" {
				return nil
			}
			return scanOne(run(ctx, tx, sc.placed, sc.args...))(&out.Placed)
		},
		func() (err error) {
			if sc.motorways == "" {
				return nil
			}
			out.Motorways, err = stateMotorwayCounts(ctx, tx, fams.Roads, now, sc.motorways)
			return err
		},
		func() error {
			if sc.covering.Name == "" {
				return nil
			}
			return scanOne(run(ctx, tx, sc.covering, sc.coveringArgs...))(&out.Covering)
		},
		func() (err error) {
			res, _ := run(ctx, tx, coverageSelect, out.States, fams.Roads)
			out.Coverage, err = coverageOf(res)
			return err
		},
	} {
		if err := step(); err != nil {
			return nil, err
		}
	}
	return stored, nil
}

// pageOf is the page of one list over its scope's read, at most limit
// situations of it. Nothing of scope or l is shared with the page: a kept
// read answers many pages, and the service writes into a page's situations
// (placedFor).
func pageOf(scope roads.Page, l listRead, stored []storedMessage, limit int) roads.Page {
	out := scope
	out.Items, out.Counts, out.Elsewhere = slices.Clone(l.items), maps.Clone(l.counts), maps.Clone(l.elsewhere)
	out.Confirmations, out.Coverage = maps.Clone(scope.Confirmations), maps.Clone(scope.Coverage)
	out.Warnings, out.Sources, out.States = slices.Clone(scope.Warnings), slices.Clone(scope.Sources), slices.Clone(scope.States)
	out.Motorways, out.Covering, out.Placed = slices.Clone(scope.Motorways), slices.Clone(scope.Covering), slices.Clone(scope.Placed)
	out.Messages = messagesOf(stored)
	if len(out.Items) > limit {
		out.Items, out.HasMore = out.Items[:limit], true
	}
	return out
}

// messagesOf maps the lamp's view of the situations from stored codes; nil
// when there is none.
func messagesOf(stored []storedMessage) []roads.Message {
	var out []roads.Message
	for _, m := range stored {
		out = append(out, roads.Message{Record: roads.MapRecord(m.Record), Kind: roads.MapKind(m.Kind),
			Headline: m.Headline, Subtitle: m.Subtitle, Description: m.Description, PlaceText: m.PlaceText,
			Blocked: m.Blocked, TrafficType: m.TrafficType, DelayS: m.DelayS, DelayMin: m.DelayMin})
	}
	return out
}

// listedRoads are the roads a Land's list keeps (its answering rows), in
// their canonical form: the list's last column counts the situations its
// filters keep on them anywhere, by road, so the Land's own subtracted are
// those its roads hold elsewhere (mcp #289 A8), in the list's own statement.
// It is empty for de, every situation of which is in it.
const listedRoads = `(select coalesce(array_agg(distinct upper(replace(a.road_ref, ' ', ''))), '{}') from answering a where a.road_ref is not null)::text[]`

// The situation lists by scope (filterArgs $1 to $7, then the scope's):
// on a road $8 the road, $9 the direction, $10 the compass directions, $11
// the limit, $12 and $13 the window, $14 the offset, $15 whether the road
// may be unregistered; near a point $8 and $9 the position, $10 the radius,
// $11 the classes kept, $12 whether unmapped classes are kept, $13 every
// mapped class, $14 the limit, $15 and $16 the window, $17 the offset; in a
// Land $8 the Land, $9 to $11 the classes as near a point, $12 the limit,
// $13 and $14 the window, $15 the offset, $16 the least duration in hours
// (0 for none, stateLongEnough), $17 the least age in hours (0 for none,
// stateOldEnough), $18 whether only the situations starting in the window
// are kept (stateStarting). A road's line is its shape
// (contract_road_shape), its parts in their stored order.
//
//nolint:misspell // materialized is the SQL keyword
var (
	situationsOnRoad        = roadSituations("api_road_situations", "")
	situationsOnRoadStretch = roadSituations("api_road_situations_stretch", `
    and `+inStretch("e.location", 20), "float8[]", "float8[]", "int4", "int4")
	situationsNear = areaSituations("api_area_situations", trafficEventsOf("", "$2::timestamptz"), areaCityRows(cityWorksNear), areaCityRows(domainWorksNear))
	// situationsNearSweeps is situationsNear with the Autobahn rows of the
	// roads $30 alone (sweepRoadsNear).
	situationsNearSweeps  = areaSituations("api_area_situations_sweeps", ofSweepRoads(trafficEventsOf("", "$2::timestamptz"), "$30"), areaCityRows(cityWorksNear), areaCityRows(domainWorksNear), "text[]")
	situationsInStateList = opaqueNamed("api_state_situations", `
with kept as materialized (
  select `+eventRowKind(stateKind)+`
  from `+judgedOnce(trafficEventsOf("$8", "$2::timestamptz"))+` e
  where `+stateFilter+` and `+stateLongEnough+` and `+stateOldEnough+` and `+stateStarting+`
    and ($8 = 'de' or e.state_code = $8)
    and (e.road_class = any($9) or ($10 and not e.road_class = any($11)))),
`+copiesIn("kept", "$1", "$20", "$21", "$22", "$23")+`,
answering as materialized (select `+eventRow+` from kept e where `+notCopied+`)
`+situationSelectListed("$2::timestamptz", `null::float8 x1, null::int x2,
       (select jsonb_object_agg(c.source_ref, c.n) from (select source_ref, count(*)::int n from answering group by source_ref) c) x3,
       (select jsonb_object_agg(c.road, c.n) from (select `+fmt.Sprintf(canonicalRef, "road_ref")+` road, count(*)::int n from answering
          where road_ref is not null group by 1) c) x4,
       (with anywhere as materialized (
          select `+copyRow+`
          from `+judgedOnce(trafficEventsOnRoads(listedRoads, "$2::timestamptz"))+` e
          where $8 <> 'de' and `+stateFilter+` and `+stateLongEnough+` and `+stateOldEnough+` and `+stateStarting+`
            and e.road_ref is not null and `+fmt.Sprintf(canonicalRef, "e.road_ref")+` = any(`+listedRoads+`)
            and (e.road_class = any($9) or ($10 and not e.road_class = any($11)))),
        `+copiesIn("anywhere", "$1", "$20", "$21", "$22", "$23")+`
        select coalesce(jsonb_object_agg(k.road, k.n), '{}') from (
          select `+fmt.Sprintf(canonicalRef, "e.road_ref")+` road, count(*)::int n from anywhere e where `+notCopied+` group by 1) k) x5`, 5, copiedFrom, `from answering e`,
		begunFirst(13)+`coalesce(array_position($6::text[], e.severity), 0) desc, e.road_ref, e.event_id`, `
  limit $12 offset $15`),
		"text[]", "timestamptz", "text[]", "bool", "text[]", "text[]", "int8", "text", "text[]", "bool", "text[]", "int8", "timestamptz", "timestamptz", "int8", "int4", "int4", "bool", "text[]", "text[]", "text[]", "text[]", "text[]")
)

// inStretch is the stretch condition on a situation's point loc, its
// arguments from $n: $n and $n+1 every named junction of the road in its
// order (latitudes, longitudes), $n+2 and $n+3 the stretch's bounds in that
// order from 1. The point is in the stretch when the junction nearest it
// by the haversine (the platform's metresBetween), within 15 km, the later
// one on a tie, lies inside, as the platform's motorway page places a row at
// a junction (junctionOf); a point at no junction, or none, is in no stretch.
func inStretch(loc string, n int) string {
	lat, lon, lo, hi := "$"+strconv.Itoa(n), "$"+strconv.Itoa(n+1), "$"+strconv.Itoa(n+2), "$"+strconv.Itoa(n+3)
	m := `2 * 6371008.8 * asin(least(1, sqrt(power(sin(radians(j.lat - st_y(` + loc + `)) / 2), 2)
              + cos(radians(st_y(` + loc + `))) * cos(radians(j.lat)) * power(sin(radians(j.lon - st_x(` + loc + `)) / 2), 2))))`
	return `exists (select 1 from (
      select j.i from unnest(` + lat + `::float8[], ` + lon + `::float8[]) with ordinality j(lat, lon, i)
      where ` + loc + ` is not null and ` + m + ` <= 15000
      order by ` + m + `, j.i desc limit 1) n
    where n.i between ` + lo + `::int4 and ` + hi + `::int4)`
}

// roadSituations is the statement name of the situations on a road
// (situationsOnRoad's arguments), stretch the extra condition on each
// situation e, over the types after them.
//
//nolint:misspell // materialized is the SQL keyword
func roadSituations(name, stretch string, types ...string) stmt {
	return opaqueNamed(name, `with road as (
  select k.road road_ref from autobahn_roads k
  where upper(replace(k.road, ' ', '')) = $8 order by k.road limit 1),
parts as (
  select r.road_ref, d.path[1] n, d.geom g, st_length(d.geom::geography) len, l.length_km::numeric(6,1)::float8 km
  from road r
  cross join lateral contract_road_shape(r.road_ref) l(line, length_km, states)
  cross join lateral st_dump(l.line::geometry(MultiLineString,4326)) d),
line as (
  select road_ref, max(km) km, sum(len) total
  from parts group by road_ref),
kept as materialized (
  select `+eventRow+`, line.km road_km, line.total road_total
  from `+trafficEventsOf("", "$2::timestamptz")+` e left join line on true
  where `+situationFilter(12)+`
    and ($15 or exists (select 1 from road))
    and `+fmt.Sprintf(canonicalRef, "e.road_ref")+` = $8 and `+roadKeyIs("e.road_ref", "$8")+`
    and ($9::text = 'both' or e.direction = $9::text or not e.direction = any($10))`+stretch+`),
`+copiesIn("kept", "$1", "$16", "$17", "$18", "$19")+`,
answering as materialized (select `+eventRow+`, e.road_km, e.road_total from kept e where `+notCopied+`),
placed as (
  select `+strings.ReplaceAll(eventRow, "e.", "a.")+`, a.road_km, a.road_total, at.share
  from answering a
  left join lateral (
    select ((select coalesce(sum(q.len), 0) from parts q where q.n < p.n)
            + st_linelocatepoint(p.g, a.location) * p.len) / nullif(a.road_total, 0) share
    from parts p
    where a.location is not null
    order by p.g <-> a.location, p.n
    limit 1) at on true)
`+situationSelectListed("$2::timestamptz", `case when e.share is null or e.road_km is null then null
            else round((e.share * e.road_km)::numeric, 1)::float8 end x1,
       null::int x2,
       (select jsonb_object_agg(c.source_ref, c.n) from (select source_ref, count(*)::int n from answering group by source_ref) c) x3`, 3, copiedFrom,
		`from placed e`, begunFirst(12)+`case when e.event_kind = 'jam' then 0 when e.event_kind = 'closure' then 1
              when e.event_kind = 'roadworks' then 3 else 2 end,
         case e.traffic_type when 'QUEUING_TRAFFIC' then 0 when 'STATIONARY_TRAFFIC' then 1
              when 'HEAVY_TRAFFIC' then 2 when 'SLOW_TRAFFIC' then 3 else 4 end,
         e.delay_s desc nulls last, e.headline, e.origin_key, e.event_id`, `
  limit $11 offset $14`),
		append([]string{"text[]", "timestamptz", "text[]", "bool", "text[]", "text[]", "int8", "text", "text", "text[]", "int8", "timestamptz", "timestamptz", "int8", "bool", "text[]", "text[]", "text[]", "text[]"}, types...)...)
}

// stateKind is the kind of a situation in a Land's list: with starting
// ($18), a row of a motorway planning family ($19) is a works whatever its
// record type, as the platform's week of a Land lists every plan of the
// motorway planning families (a plan typed as lane management among them) as a
// works (viafrei-api#382); otherwise its own kind.
const stateKind = `case when $18::bool and e.source_ref = any($19::text[]) then 'roadworks' else e.event_kind end`

// stateFilter is situationFilter(13) with its kinds judged on stateKind.
var stateFilter = trafficFilterKind(13, stateKind)

// stateLongEnough is the Land list's duration filter ($16 hours, 0 for
// none): a stated end still to come at $2, before the open-ended sentinel
// year, at least $16 hours after the earlier of the start and $2 (after $2
// when no start is stated), the platform's long-closure rule.
var stateLongEnough = `($16::int4 = 0 or (e.valid_to > $2::timestamptz
    and e.valid_to < make_timestamptz(` + strconv.Itoa(roads.OpenEndedYear) + `, 1, 1, 0, 0, 0, 'UTC')
    and e.valid_to >= least(coalesce(e.valid_from, $2::timestamptz), $2::timestamptz) + make_interval(hours => $16::int4)))`

// stateOldEnough is the Land list's age filter ($17 hours, 0 for none): a
// stated start at least $17 hours before $2; a situation with no stated
// start is not kept (the platform's Land long-closure rule). An Autobahn
// row that states no start as a time is dated by its newest sweep
// (autobahnStarted), at most 30 minutes old, so it is not kept either.
var stateOldEnough = `($17::int4 = 0 or e.valid_from <= $2::timestamptz - make_interval(hours => $17::int4))`

// stateStarting is the Land list's start filter ($18, false for none): the
// start a situation is shown with (shown_from, judged at $2) after $2 and
// within the window ($13 to $14, both included), so a works already begun,
// one starting before a later window, or one whose next window opens past
// the window, is not kept (viafrei-web#100).
var stateStarting = `(not $18::bool or (e.shown_from > $2::timestamptz and e.shown_from >= $13::timestamptz and e.shown_from <= $14::timestamptz))`

// motorwayNear is the situations q (trafficEventsOf) with the motorway
// rows kept, before a situation is built of them, to those whose point
// may lie within r metres of at (geography): the bounding-box test of
// st_dwithin's own index condition, which every point within r passes.
// A motorway row's geom is a point (geography(Point)), and its situation's
// location is that point (st_pointonsurface), so the radius test after it
// keeps the same rows; without it each motorway row of the newest sweeps,
// nationwide, was built and measured for every area read.
func motorwayNear(q, at, r string) string {
	return replaceOnce(q, operatorBuilt, `
    limit 1) c on true
  where e.geom && _st_expand(`+at+`, `+r+`)),
b as (`)
}

// messagesBuiltNear is the situations q (trafficEventsOf) with the traffic messages
// kept, before a situation is built of them, to those placed within r metres
// of at (geography) that the list near a point keeps by its families $1 and
// its window ($2, $15, $16). A message's kind and severity are regular
// expressions over its record type, the kind of an abnormal traffic a path
// through its payload, and the filter names them several times: each is found
// once (offset 0).
func messagesBuiltNear(q, at, r string) string {
	return rewriteExactly(q,
		rewrite{old: messageKind, times: 1, new: "e.kind"},
		rewrite{old: messageSeverity, times: 1, new: "e.severity"},
		rewrite{old: messagePoint, times: 1, new: "e.at"},
		rewrite{old: `
  from road_events e
  ` + messagesStand + `)`, times: 1, new: `
  from (select ` + strings.NewReplacer("r.payload, ", "", "r.", "e.").Replace(messageColumns) + `, ` + messageKind + ` kind, ` + messageSeverity + ` severity, ` + messagePoint + ` at
    from road_events e
    ` + messagesStand + ` and e.closed_at is null and (e.source_feed = any($1::text[])) is true
      and (e.overall_end is null or e.overall_end > $15)
      and (coalesce(e.overall_start, e.first_seen_at) < $16 or coalesce(e.overall_start, e.first_seen_at) <= $2::timestamptz)
      and st_dwithin(` + messagePoint + `::geography, ` + at + `, ` + r + `)
    offset 0) e)`})
}

// areaMessages is the lamp's view sel (messagesSelect) near the point $3, $4
// (latitude, longitude), within $5 metres.
func areaMessages(sel string) string {
	const at = "st_setsrid(st_makepoint($4, $3), 4326)::geography"
	return motorwayNear(sel, at, "$5") + `
  and e.location is not null
  and st_dwithin(e.location::geography, ` + at + `, $5)`
}

// areaCityRows are the city roadworks rel (cityWorksNear, domainWorksNear)
// the list near a point keeps, each with its distance and its drawn geometry.
//
// A work that closes its road is told as a closure; where $3 names
// closingWorks it is kept too (roads.Filter.ClosingWorks decides).
func areaCityRows(rel string) string {
	return `
  select ` + eventRow + `, round(e.dist)::int dist, e.reach
  from ` + rel + ` e
  where ` + situationFilterKind(15, `case when e.event_kind = 'closure' and '`+closingWorks+`' = any($3) then '`+closingWorks+`' else e.event_kind end`) + `
    and (e.road_class = any($11) or ($12 and not e.road_class = any($13)))`
}

// closingWorks is, among the kinds a list keeps, the city roadworks that close
// their road.
const closingWorks = "closing_works"

// areaSituations is the statement name of the situations near a point
// (situationsNear's arguments, then those of the types more), the traffic
// situations traffic (trafficEventsOf) with the rows of city
// (cityWorksNear) and those of domain (domainWorksNear), counted and
// ordered as one list. A message that repeats another of the list (copiesIn)
// is left out of it, and the other carries its family (x4). A work of domain
// that a situation of the others states too (domainTwins) is listed once, as the stricter of the two, which carries
// the other's family (x4) so both are credited. The sections of one work are
// listed and counted as one (workGroups), with each section beside it
// (worksListed). A city roadwork carries its
// place words (x5) and, for the rows listed alone, its parties
// (worksListed). The city rows measure to the asked point themselves:
// here, named once, is inlined into the traffic situations' read, whose
// radius test then takes the situations' location index; named twice it
// would be materialised and that index lost.
//
//nolint:misspell // materialized is the SQL keyword
func areaSituations(name, traffic, city, domain string, more ...string) stmt {
	return opaqueNamed(name, `
with here as (select st_setsrid(st_makepoint($9, $8), 4326)::geography g),
asked as materialized (
  select `+eventRowKind(planKind)+`, round(st_distance(e.location::geography, here.g))::int dist, null::geometry reach
  from `+messagesBuiltNear(motorwayNear(traffic, cityPoint+"::geography", "$10"), cityPoint+"::geography", "$10")+` e, here
  where `+trafficFilterKind(15, planKindAsked)+`
    and e.location is not null
    and st_dwithin(e.location::geography, here.g, $10)
    and (e.road_class = any($11) or ($12 and not e.road_class = any($13)))
  union all`+city+`),
`+copiesIn("asked", "$1", "$26", "$27", "$28", "$29")+`,
listed as materialized (select `+eventRow+`, e.dist, e.reach from asked e where `+notCopied+`),
works as materialized (`+domain+`),
twins as materialized (`+domainTwins+`),
stood as (select case when t.stricter then t.work else t.twin end shown, case when t.stricter then t.twin else t.work end folded,
                 case when t.stricter then t.twin_family else t.family end family from twins t),
also as (select s.shown, s.family from stood s
  union all
  select coalesce(s.shown, c.original), c.family from copies c left join stood s on s.folded = c.original),
told as (
  select `+eventRow+`, e.dist, e.reach from listed e where not exists (select from twins t where t.twin = e.event_id and t.stricter)
  union all
  select `+eventRow+`, e.dist, e.reach from works e where not exists (select from twins t where t.work = e.event_id and not t.stricter)),
groups as materialized (`+workGroups+`),
parts as materialized (select `+eventRow+`, e.dist, coalesce(g.stands, e.event_id) stands, coalesce(g.sections, 1) sections from told e left join groups g using (event_id)),
credited as materialized (select f.stands, array_agg(distinct a.family) families from also a join parts f on f.event_id = a.shown group by f.stands),
several as materialized (select e.event_id, e.source_ref, e.event_kind, e.severity, e.location, e.shown_from, e.valid_to, e.changed_at, e.origin_key, e.place_text, e.dist, e.stands
  from parts e where e.sections > 1),
answering as (select `+eventRow+`, e.dist from parts e where e.stands = e.event_id)
`+situationSelectListed("$2::timestamptz", `null::float8 x1, e.dist x2,
       (select jsonb_object_agg(c.source_ref, c.n) from (select source_ref, count(*)::int n from answering group by source_ref) c) x3,
       (select c.families from credited c where c.stands = e.event_id) x4,
       case when starts_with(e.event_id, 'roadworks:') then e.place_text end x5`, 5, worksListed,
		`from answering e`, begunFirst(15)+`coalesce(array_position($6::text[], e.severity), 0) desc, e.dist, e.event_id`, `
  limit $14 offset $17`),
		append([]string{"text[]", "timestamptz", "text[]", "bool", "text[]", "text[]", "int8", "float8", "float8", "float8", "text[]", "bool", "text[]", "int8", "timestamptz", "timestamptz", "int8",
			"text[]", "text[]", "text[]", "text[]", "text[]", "text[]", "float8", "text[]", "text[]", "text[]", "text[]", "text[]"}, more...)...)
}

// planKind is the kind of a traffic situation in the list near a point: a row
// of a motorway planning family ($25, given over a window ahead alone) is a
// works whatever its record type, as in a Land's list (stateKind); one that
// closes its road stays a closure, as a city's. Where roadworks are not asked
// it keeps its own kind: a window never hides what the present shows.
const planKind = `case when e.source_ref = any($25::text[]) and e.event_kind <> 'closure' and 'roadworks' = any($3) then 'roadworks' else e.event_kind end`

// planKindAsked is planKind as the asked kinds are judged on it: a planned
// closure is kept where closingWorks are.
const planKindAsked = `case when e.source_ref = any($25::text[]) and e.event_kind = 'closure' and '` + closingWorks + `' = any($3) then '` + closingWorks + `' else ` + planKind + ` end`

// copiesIn are the situations of the list in (a relation of copyRow's columns, at least)
// that repeat another of it, as the register states whose copies a source
// publishes (answers.Copies: source, of, by and worded its lists, as the
// statement spells them; families the families the key may read): by the same
// id, by the id the row's payload names, by the location register's node
// (road_event_twins), or by the publisher's number of the works (worksNumber).
// An original the list does not hold, for the key may not read it or it lies
// outside the circle, the window or the filter, folds nothing; nor does one
// that is itself a copy. By the number an original is one part of the works and
// no twin of the copy, so one that says less folds nothing either: a graver
// copy, or one that has begun before the part does, stays beside it, and no
// closure and nothing in force hides behind a later part (grave, null for the
// other ways, which name the one same record). A copy whose type or, of a source in
// worded, whose words close the road (messageCloses) is a closure there: the
// words are read only where an original that closes nothing would hide it.
//
// copying are the rows of the copying sources with what they name of the
// original: its publisher's key or number (id), its node's row (node). repeats
// finds the originals by one sort of both by what is named, not by a join: the
// planner takes a list for a row or two, and compared every copying row with
// every row of the list, 200 with 900 in Berlin. Only the rows a copy names are
// sorted; that is written "is true" so that it stays a hashed list and becomes
// no join, for the same reason.
//
//nolint:misspell // materialized is the SQL keyword
func copiesIn(in, families, source, of, by, worded string) string {
	// told is whether the situation o is of a source whose copies are told so.
	told := func(ways string) string {
		return `o.source_ref = any(array(select k.o from unnest(` + of + `::text[], ` + by + `::text[]) k(o, b) where k.b = any('{` + ways + `}')))`
	}
	// An original announced with no start to read has not begun: nothing in
	// force hides behind it.
	const begins = `case when o.start_unread then 'infinity' else o.shown_from end`
	return `copying as materialized (
  select c.event_id, c.source_ref, k.o, case when k.b = 'number' then case when ` + typeCloses("c.note_type") + ` then ` + closedGrave + ` else ` + graveOf("c") + ` end end grave, c.shown_from starts, c.note_ref,
         case k.b when 'place' then (select e.payload ->> 'twinOf' from road_events e where e.id = c.note_ref and ` + messagesGiven("e", families) + `)
                  when 'number' then ` + worksNumber("c") + ` else c.origin_key end id,
         case when k.b = 'node' then (select t.origin_id from road_event_twins t where t.twin_id = c.note_ref) end node
  from ` + in + ` c join unnest(` + source + `::text[], ` + of + `::text[], ` + by + `::text[]) k(f, o, b) on k.f = c.source_ref),
repeats as materialized (
  select distinct w.copy collate "C" copy, w.family collate "C" family, o.original collate "C" original
  from (select s.copy, s.family, s.grave, s.starts, s.note_ref,
               array_agg(s.original) filter (where s.copy is null) over same originals,
               array_agg(s.grave) filter (where s.copy is null) over same graves,
               array_agg(s.starts) filter (where s.copy is null) over same begins
        from (select c.event_id copy, c.source_ref family, null::text original, c.o, c.id, null::bigint node, c.grave, c.starts, c.note_ref from copying c where c.id is not null
              union all
              select c.event_id, c.source_ref, null, c.o, null, c.node, c.grave, c.starts, c.note_ref from copying c where c.node is not null
              union all
              select null, null, o.event_id, o.source_ref, o.origin_key, null, ` + graveOf("o") + `, ` + begins + `, null from ` + in + ` o where ` + told("id,place,node") + ` and (o.origin_key in (select c.id from copying c)) is true
              union all
              select null, null, o.event_id, o.source_ref, ` + worksNumber("o") + `, null, ` + graveOf("o") + `, ` + begins + `, null from ` + in + ` o where ` + told("number") + ` and (` + worksNumber("o") + ` in (select c.id from copying c)) is true
              union all
              select null, null, o.event_id, o.source_ref, null, o.note_ref, ` + graveOf("o") + `, ` + begins + `, null from ` + in + ` o where ` + told("node") + ` and (o.note_ref in (select c.node from copying c)) is true) s
        window same as (partition by s.o collate "C", s.id collate "C", s.node)) w
  cross join unnest(w.originals, w.graves, w.begins) o(original, grave, starts)
  where w.copy is not null and case when w.grave is null then true when o.grave < w.grave or o.starts > greatest(w.starts, $2::timestamptz) then false
        when o.grave >= ` + closedGrave + ` or not w.family = any(` + worded + `::text[]) then true
        else not coalesce((select ` + wordsCloseFrom("e", "$2::timestamptz") + ` from road_events e where e.id = w.note_ref and ` + messagesGiven("e", families) + `), false) end),
copies as materialized (select r.copy, r.family, r.original from repeats r where not exists (select from repeats q where q.copy = r.original))`
}

// copyRow are the columns of a situation e that copiesIn reads, for a list that
// is counted and not shown.
const copyRow = `e.event_id, e.source_ref, e.origin_key, e.note_ref, e.note_type, e.severity, e.shown_from, e.start_unread, e.road_ref, e.state_code`

// notCopied is whether the row e of a list is no copy of another of it (copiesIn).
// It is written as a list, which is hashed once: as a condition on each row the
// planner compared every row of the country with every copy. No copy is null.
const notCopied = `e.event_id not in (select c.copy from copies c)`

// copiedFrom are the families of the copies the listed row s stands for
// (copiesIn), null for none.
const copiedFrom = `,
       (select array_agg(distinct c.family order by c.family) from copies c where c.original = s.c1)`

// graveOf is how grave the situation e is, 0 for a severity that is none.
func graveOf(e string) string {
	return `coalesce(array_position('{` + strings.Join(codes(roads.Ordered()), ",") + `}'::text[], ` + e + `.severity), 0)`
}

// closedGrave is how grave a closed road is (graveOf).
var closedGrave = strconv.Itoa(roads.SeverityRoadClosed.Rank())

// worksNumber is what tells the works of the situation e by the publisher's
// number: the motorway operator publishes the parts and phases of one works
// each under the works' number, and the national access point the works itself.
// The road and the Land are part of it: one works may lie on two roads, and a
// list of the one must not lose it to the other. Null without a road.
func worksNumber(e string) string {
	return `'number:' || regexp_replace(` + e + `.origin_key, '(--|#).*$', '') || '|' || ` + fmt.Sprintf(canonicalRef, e+".road_ref") + ` || '|' || coalesce(` + e + `.state_code, '')`
}

// The lamp's view of the situations by scope (messagesSelect: $1 families,
// $2 now): on a road $3 the road, $4 the direction, $5 the compass
// directions; near a point $3 and $4 the position, $5 the radius; in a Land
// $3 the Land (de: every situation).
var (
	messagesOnRoad = opaqueNamed("api_road_messages", messagesSelect("")+`
  and `+fmt.Sprintf(canonicalRef, "e.road_ref")+` = $3 and `+roadKeyIs("e.road_ref", "$3")+`
  and ($4::text = 'both' or e.direction = $4::text or not e.direction = any($5))`, "text[]", "timestamptz", "text", "text", "text[]")
	// messagesOnRoadStretch are those of a stretch of the road: $6 to $9
	// its junctions and bounds (inStretch).
	messagesOnRoadStretch = opaqueNamed("api_road_messages_stretch", messagesSelect("")+`
  and `+fmt.Sprintf(canonicalRef, "e.road_ref")+` = $3 and `+roadKeyIs("e.road_ref", "$3")+`
  and ($4::text = 'both' or e.direction = $4::text or not e.direction = any($5))
  and `+inStretch("e.location", 6), "text[]", "timestamptz", "text", "text", "text[]", "float8[]", "float8[]", "int4", "int4")
	// The motorway rows near the point are narrowed before their situations
	// are built, as the list's are (motorwayNear).
	messagesNear = opaqueNamed("api_area_messages", areaMessages(messagesSelect("")), "text[]", "timestamptz", "float8", "float8", "float8")
	// messagesNearSweeps is messagesNear with the Autobahn rows of the roads
	// $6 alone (sweepRoadsNear).
	messagesNearSweeps = opaqueNamed("api_area_messages_sweeps", areaMessages(ofSweepRoads(messagesSelect(""), "$6")), "text[]", "timestamptz", "float8", "float8", "float8", "text[]")
	messagesInState    = opaqueNamed("api_state_messages", messagesSelect("$3")+`
  and ($3 = 'de' or e.state_code = $3)`, "text[]", "timestamptz", "text")
	// placedInState are the families that placed the Land's situations in
	// it (over the messages' arguments), none for de.
	placedInState = opaqueNamed("api_state_placed", `select coalesce(array_agg(distinct e.placement_source_ref order by e.placement_source_ref) filter (where e.placement_source_ref is not null), '{}')
from `+trafficEventsOf("$3", "$2::timestamptz")+` e
where $3 <> 'de' and e.state_code = $3 and e.withdrawn_at is null and e.source_ref = any($1)
  and `+eventPermitted+` and (e.valid_to is null or e.valid_to > $2)`, "text[]", "timestamptz", "text")
)

// situationByID is the published situation $1 of the families $2 that is
// active or ended after $3.
var situationByID = opaqueNamed("api_situation", `
`+situationSelect("$3::timestamptz", `null::float8 x1, null::int x2`, 2,
	`from `+trafficEvents("", "$3::timestamptz")+` e
  where e.event_id = $1 and e.withdrawn_at is null and e.source_ref = any($2)
    and `+eventPermitted+`
    and (e.valid_to is null or e.valid_to > $3)`, "", ""), "text", "text[]", "timestamptz")

// situationsByID are the published situations of the ids $1 of the
// families $2 that are active or ended after $3: situationByID's rows for
// many ids in one statement.
var situationsByID = opaqueNamed("api_situations", `
`+situationSelect("$3::timestamptz", `null::float8 x1, null::int x2`, 2,
	`from `+trafficEvents("", "$3::timestamptz")+` e
  where e.event_id = any($1) and e.withdrawn_at is null and e.source_ref = any($2)
    and `+eventPermitted+`
    and (e.valid_to is null or e.valid_to > $3)`, `e.event_id`, ""), "text[]", "text[]", "timestamptz")

// recommendationIDs are the stored ids of the strategies of the families $1.
var recommendationIDs = opaqueNamed("api_recommendation_ids", `select '`+messagePrefix+`' || e.source_id || ':' || e.publication_id
from road_events e
where `+messagesGiven("e", "$1")+` and e.deleted_at is null and `+recommended, "text[]")

// recommendationOf is the stored id of the recommendation whose public id is
// id, among those of the families; empty when none has it. The public id is a
// digest of the stored one (roads.RecommendationID), so the few there are, are
// read and compared.
func recommendationOf(ctx context.Context, tx pgx.Tx, id string, families []string) (string, error) {
	rows, _ := run(ctx, tx, recommendationIDs, slices.DeleteFunc(slices.Clone(families), func(f string) bool { return !answers.Of(f).Strategy }))
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if i := slices.IndexFunc(ids, func(s string) bool { return roads.RecommendationID(s) == id }); i >= 0 {
		return ids[i], err
	}
	return "", err
}

// SituationsOnRoad reads the active situations on one road in the order of
// travel (FR-ROAD-003). The chainage runs across every part of the road's
// line in their stored order: a situation is placed on the nearest part, at
// the length of the parts before it plus its position on that part, as a
// share of the road's length and then in the road's published kilometres.
// For both directions the order is ascending chainage; for one direction it
// starts where the carriageway's traffic comes from, decided by the line's
// own ends (a road whose last part ends further north than its first part
// starts is driven north with rising chainage). Those that cannot be placed
// (no position, or a road with no line) come last, then severity descending, then id; and it returns, for the
// lamp, the view of every situation in the scope (the road and direction),
// the weather warnings in force in an area the road's line crosses, and the
// states of the road's junctions.
// A situation's road reference is compared in its canonical form, as the
// road's is: A1 and A 1 are one road.
//
// The question of a motorway's page (the whole registered road, every
// situation in force, the first page) is answered from its kept read while
// it holds one (motorwayKeptRead), as of that read (Page.ReadAt).
func (s *Store) SituationsOnRoad(ctx context.Context, q roads.CorridorQuery, fams roads.Families, now time.Time) (roads.Page, error) {
	if !onePageQuestion(q) {
		return s.situationsOnRoadAt(ctx, q, fams, now)
	}
	p, at, err := motorwayKeptRead(ctx, s, "road_situations",
		[]string{q.Road, string(q.Direction), strconv.Itoa(q.Limit), familiesOf(fams)}, now,
		func(ctx context.Context, at time.Time) (roads.Page, error) {
			return s.situationsOnRoadAt(ctx, q, fams, at)
		}, clonePage)
	p.ReadAt = at
	return p, err
}

// onePageQuestion reports whether q is the question of a motorway's page:
// a registered road, whole, every situation in force, from the first one.
// Any other is read on its request.
func onePageQuestion(q roads.CorridorQuery) bool {
	f := q.Filter
	return !q.Unregistered && q.Stretch == nil && q.Offset == 0 && len(f.Kinds) == 0 && f.MinSeverity == "" &&
		f.From.IsZero() && f.Until.IsZero() && f.Horizon == 0 && !f.Ahead && f.Listed == nil
}

// familiesOf is a read's family sets in a fixed form, each sorted.
func familiesOf(f roads.Families) string {
	return "roads=" + familiesKey(f.Roads) + " weather=" + familiesKey(f.Weather) + " plans=" + familiesKey(f.MotorwayPlans)
}

// clonePage copies what a caller may change of a kept page: its lists and
// maps; their elements are never changed.
func clonePage(p roads.Page) roads.Page {
	p.Items, p.Messages, p.Warnings, p.Sources = slices.Clone(p.Items), slices.Clone(p.Messages), slices.Clone(p.Warnings), slices.Clone(p.Sources)
	p.Motorways, p.States = slices.Clone(p.Motorways), slices.Clone(p.States)
	p.Counts, p.Elsewhere, p.Coverage, p.Confirmations = maps.Clone(p.Counts), maps.Clone(p.Elsewhere), maps.Clone(p.Coverage), maps.Clone(p.Confirmations)
	return p
}

// situationsOnRoadAt reads q's situations on the road at now (SituationsOnRoad).
func (s *Store) situationsOnRoadAt(ctx context.Context, q roads.CorridorQuery, fams roads.Families, now time.Time) (roads.Page, error) {
	start, end := q.Window(now)
	copies := answers.Current().Copies()
	args := append(filterArgs(q.Filter, fams.Roads, now), q.Road, string(q.Direction), codes(roads.Compass()), q.Limit+1, start, end, q.Offset, q.Unregistered, copies.Source, copies.Of, copies.By, copies.Worded)
	var sc scope
	if q.Unregistered {
		sc.covering, sc.coveringArgs = coveringSelect, []any{fams.Roads, string(q.Class), now}
	}
	on := scope{
		covering: sc.covering, coveringArgs: sc.coveringArgs,
		messages: messagesOnRoad,
		args:     []any{fams.Roads, now, q.Road, string(q.Direction), codes(roads.Compass())},
		// A warning is on the road when its own area holds one of the
		// road's junction points, as the platform's motorway page and its
		// motorway status place a DWD warning on the location-code points
		// of the road, not on the districts the road crosses.
		warnings:    warningsOnRoad,
		warningArgs: []any{q.Road},
		states:      statesOnRoad,
		stateArgs:   []any{q.Road},
	}
	if q.Stretch == nil {
		return s.read(ctx, situationsOnRoad, args, q.Limit, fams, now, on)
	}
	// A stretch is read on the road's register; a road the register does
	// not hold has no junction to name.
	var reg roads.Register
	if !q.Unregistered {
		shapes, err := s.roadShapes(ctx)
		if err != nil {
			return roads.Page{}, err
		}
		reg = shapes[q.Road].register
	}
	st, err := roads.StretchOf(reg, *q.Stretch)
	if err != nil {
		return roads.Page{}, err
	}
	if st == nil { // the whole road
		return s.read(ctx, situationsOnRoad, args, q.Limit, fams, now, on)
	}
	at := []any{st.Lats, st.Lons, st.Lo, st.Hi}
	on.messages, on.args = messagesOnRoadStretch, append(on.args, at...)
	on.warnings, on.warningArgs = warningsOnRoadStretch, []any{q.Road, st.Codes}
	on.states, on.stateArgs = statesOnRoadStretch, []any{q.Road, st.Codes}
	return s.read(ctx, situationsOnRoadStretch, append(args, at...), q.Limit, fams, now, on)
}

// SituationsNear reads the active situations within the radius of a
// position, those in force before those to come (begunFirst), by severity
// descending, then distance, then id, past q's
// offset; and, for the
// lamp, the view of every situation in the scope (the radius), the weather
// warnings in force in an area within the radius, and the states of the
// junctions within the radius, else of the junction nearest the position.
//
// The read is held (askHeld), as of its read (Page.ReadAt): one of the road
// sources moves every few seconds, and a place is asked in every language.
func (s *Store) SituationsNear(ctx context.Context, q roads.AreaQuery, fams roads.Families, now time.Time) (roads.Page, error) {
	if q.State != "" {
		return s.situationsInState(ctx, q, fams, now)
	}
	ask := placeAsk{name: "api_situations_near", asked: []any{lastingQuestion(q), fams}, families: slices.Concat(fams.Roads, fams.Weather, fams.MotorwayPlans), now: now, lasts: s.movingFor()}
	kctx := provenance.WithKept(ctx)
	p, err := heldOne(kctx, s, ask, func(ctx context.Context) (roads.Page, error) { return s.situationsNear(ctx, q, fams, now) })
	if p.ReadAt = provenance.KeptReadAt(kctx); !p.ReadAt.IsZero() {
		// What starts or ends with the clock alone ends a held read.
		if at := p.ChangesAt(p.ReadAt); at != nil && !at.After(now) {
			return s.situationsNear(ctx, q, fams, now)
		}
	}
	return clonePage(p), err
}

// lastingQuestion is q as its kept answer is found again: a window told by its
// horizon is that horizon, not the instants it had when it was asked, or no
// second request would ever ask the same.
func lastingQuestion(q roads.AreaQuery) roads.AreaQuery {
	if q.Horizon > 0 {
		q.From, q.Until = time.Time{}, time.Time{}
	}
	return q
}

func (s *Store) situationsNear(ctx context.Context, q roads.AreaQuery, fams roads.Families, now time.Time) (roads.Page, error) {
	classes, other := q.KnownClasses()
	filter := filterArgs(q.Filter, fams.Roads, now)
	if q.ClosingWorks() {
		filter[2] = append(filter[2].([]string), closingWorks)
	}
	args := append(filter, q.At.Lat, q.At.Lon, q.RadiusM,
		codes(classes), other, codes(roads.Classes[:len(roads.Classes)-1]), q.Limit+1)
	start, end := q.Window(now)
	parties, works, copies := answers.Current().Parties(), answers.Current().Works(), answers.Current().Copies()
	args = append(args, start, end, q.Offset, parties.Source, parties.Role, parties.Property, works.Source, works.Role, works.Property, float64(q.SectionsM),
		fams.MotorwayPlans, copies.Source, copies.Of, copies.By, copies.Worded)
	list, messages, messageArgs := situationsNear, messagesNear, []any{fams.Roads, now, q.At.Lat, q.At.Lon, q.RadiusM}
	if swept, ok := s.sweepRoadsNear(ctx, q.At, float64(q.RadiusM), now); ok {
		list, messages = situationsNearSweeps, messagesNearSweeps
		args, messageArgs = append(args, swept), append(messageArgs, swept)
	}
	return s.read(ctx, list, args, q.Limit, fams, now, scope{
		messages: messages,
		args:     messageArgs,
		// A warning is near when its own area reaches within the radius, as
		// the platform's warnings at a point test the warning's area.
		warnings:    warningsNear,
		warningArgs: []any{q.At.Lat, q.At.Lon, q.RadiusM},
		states:      statesNear,
		stateArgs:   []any{q.At.Lat, q.At.Lon, q.RadiusM},
		twinned:     true,
	})
}

// situationsInState reads the active situations of one Land (the Land of
// the nearest Gemeinde to each situation's point, trafficEvents'
// state_code; de: every situation), those in force first (begunFirst), by severity descending, then road and id, past q's offset; the lamp's scope is
// the Land: its situations, the weather warnings of its areas and the Land.
func (s *Store) situationsInState(ctx context.Context, q roads.AreaQuery, fams roads.Families, now time.Time) (roads.Page, error) {
	if p, ok := s.keptLand(ctx, q, fams); ok {
		return p, nil
	}
	p, err := liveOnce(ctx, s, "land", []any{lastingQuestion(q), familiesOf(fams)}, func(ctx context.Context) (roads.Page, error) {
		return s.read(ctx, situationsInStateList, stateListArgs(q, fams, now), q.Limit, fams, now, stateScope(q.State, fams, now))
	})
	return clonePage(p), err
}

// stateListArgs are the arguments of a Land's list for q at now.
func stateListArgs(q roads.AreaQuery, fams roads.Families, now time.Time) []any {
	classes, other := q.KnownClasses()
	args := append(filterArgs(q.Filter, fams.Roads, now), q.State,
		codes(classes), other, codes(roads.Classes[:len(roads.Classes)-1]), q.Limit+1)
	start, end := q.Window(now)
	copies := answers.Current().Copies()
	return append(args, start, end, q.Offset, int(q.MinDuration/time.Hour), int(q.MinAge/time.Hour), q.Starting, fams.MotorwayPlans, copies.Source, copies.Of, copies.By, copies.Worded)
}

// stateScope is the scope of a Land's read at now: everything it reads
// but its list, the same for every list of the Land.
func stateScope(state string, fams roads.Families, now time.Time) scope {
	return scope{
		messages: messagesInState,
		args:     []any{fams.Roads, now, state},
		// A Land's warnings are those of its warn cells: the DWD's Gemeinde
		// and coast cells are 8 or 7 and the Gemeinde key, so the Land is
		// the key's first two digits, as the platform's warnings in an area
		// read them.
		warnings:    warningsInState,
		warningArgs: []any{state},
		states:      statesInState,
		stateArgs:   []any{state},
		// The Land form places every situation of the scope by its nearest
		// municipality: the families that placed them are credited.
		placed:    placedInState,
		byRoad:    true,
		elsewhere: state != "de",
		motorways: state,
	}
}

// Situation reads one published situation of the given families that is
// active or ended after endedSince (roads.ended_retention_h).
func (s *Store) Situation(ctx context.Context, id string, families []string, endedSince time.Time) (roads.Situation, error) {
	shapes, err := s.roadShapes(ctx)
	if err != nil {
		return roads.Situation{}, err
	}
	rows, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]roads.Situation, error) {
		if roads.IsRecommendationID(id) {
			stored, err := recommendationOf(ctx, tx, id, families)
			if err != nil || stored == "" {
				return nil, err
			}
			id = stored
		}
		res, _ := run(ctx, tx, situationByID, id, families, endedSince)
		rows, err := pgx.CollectRows(res, scanSituation)
		if err != nil {
			return nil, err
		}
		return rows, s.placeSituations(ctx, tx, shapes, rows)
	})
	if err == nil && len(rows) == 0 {
		err = roads.ErrUnknownSituation
	}
	if err != nil {
		return roads.Situation{}, err
	}
	return rows[0], nil
}

// Situations reads the situations of ids as Situation reads each, in one
// statement: an id unknown, withdrawn, of another family or ended before
// endedSince is absent. No ids reads nothing.
func (s *Store) Situations(ctx context.Context, ids []string, families []string, endedSince time.Time) ([]roads.Situation, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	shapes, err := s.roadShapes(ctx)
	if err != nil {
		return nil, err
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]roads.Situation, error) {
		res, _ := run(ctx, tx, situationsByID, ids, families, endedSince)
		rows, err := pgx.CollectRows(res, scanSituation)
		if err != nil {
			return nil, err
		}
		return rows, s.placeSituations(ctx, tx, shapes, rows)
	})
}
