package store

import "github.com/mavrovde/viafrei-api/internal/domain/access"

// The city roadworks of a place, as the platform's place answers read them:
// Hamburg's Bauweiser sites and the cities' and Länder's open roadworks
// portals. The statement reads the stores' own tables and applies the
// filters of the views the platform reads them through, as the API reads
// every store: a Bauweiser site that is open and released
// (hh_roadworks_live), a portal's site that is open, answerable and affects
// traffic (opendata_roadworks_live); the same conditions are the predicates
// of the stores' partial GiST indexes, which the radius test uses. The
// families' rules (contract_source_rules: excluded, audience, display) are
// applied as on every situation. Neither store holds a road reference a
// road's answer could ask by, and the platform reads them by a point alone,
// so only the list around a position (situationsNear) reads them. The city
// roadworks the platform keeps in domains.road_works are read beside
// them by the same rules (domainWorksNear, roads_domain.go).

// cityPoint is the asked position of situationsNear ($9 lon, $8 lat).
const cityPoint = `st_setsrid(st_makepoint($9, $8), 4326)`

// cityBox is the bounding-box prefilter on a geometry column that lets the
// planner use the store's partial GiST index (st_dwithin over a geography
// cast cannot): the radius $10 in degrees of longitude at the asked
// latitude on both axes, wider north to south, never narrower, the
// platform's own prefilter.
func cityBox(col string) string {
	return col + ` && st_expand(` + cityPoint + `, $10 / 111320.0 / greatest(cos(radians($8)), 0.2))`
}

// cityClosure is whether a portal's site (aliased w) is a closure in the
// asked window: it says it is one, and a closure its own words date
// (closure_starts_at, closure_ends_at) is one only while that window
// overlaps the asked one ($15, $16) and has not ended at $2, the
// platform's rule.
var cityClosure = cityClosureOf("w.closure")

// cityClosureOf is cityClosure of a site that says closed (an expression
// over w) it is one.
func cityClosureOf(closed string) string {
	return `(` + closed + `
     and (w.closure_ends_at is null or (w.closure_ends_at > $2 and w.closure_ends_at > $15))
     and (w.closure_starts_at is null or w.closure_starts_at < $16))`
}

// cityClass is a stored road reference's class, as a traffic message's is
// read (trafficEvents).
func cityClass(col string) string {
	return `case when ` + col + ` ~ '^A ?[0-9]' then 'motorway' when ` + col + ` ~ '^B ?[0-9]' then 'federal'
              when ` + col + ` ~ '^(L|S|St) ?[0-9]' then 'state' else 'other' end`
}

// cityWorksNear are the city roadworks of the families $1 within $10 metres
// of the asked position, as situations: the columns of eventRow and reach,
// the drawn geometry the radius and the distance are measured to (a
// portal's site is drawn as its stretch and placed at its anchor point).
//
// A Bauweiser site runs by Berlin calendar day: from the start of its first
// day to the end of its last, and the copies of one site (the same title,
// point and days) are one, the first by id. A portal's site runs from its
// start to its end, an instant (a day-precise publisher's last day is stored
// as the start of the day after it); one ended at $2 is not listed. A site
// that states no start is in force since it was first seen. Each keeps its
// own family, the one credited for it.
var cityWorksNear = citySituations(`
  select hh.event_id, hh.event_kind, hh.severity, hh.road_ref, hh.road_class, hh.direction, hh.direction_label, hh.location, hh.valid_from, hh.valid_to, hh.lanes_closed, hh.lanes_total, hh.delay_min, hh.affected_length_m, hh.headline, hh.description, hh.text_lang, hh.source_ref, hh.origin_key, hh.published_at, hh.recorded_at, hh.changed_at, hh.withdrawn_at, hh.record_class, hh.subtitle, hh.place_text, hh.is_blocked, hh.traffic_type, hh.delay_s, hh.reach from (
    select distinct on (h.title, st_astext(h.geom), h.starts_on, h.ends_on)
           'roadworks:' || h.source_feed || ':' || h.site_id event_id, 'roadworks' event_kind, 'lane_closed' severity,
           null::text road_ref, 'other' road_class, 'unknown' direction, null::text direction_label, h.geom location,
           coalesce(h.starts_on::timestamp at time zone 'Europe/Berlin', h.first_seen_at) valid_from,
           (h.ends_on + 1)::timestamp at time zone 'Europe/Berlin' valid_to,
           null::int lanes_closed, null::int lanes_total, null::int delay_min, null::int affected_length_m,
           h.title headline, nullif(concat_ws(' · ', h.cause, h.scope), '') description, 'de' text_lang,
           h.source_feed source_ref, h.site_id origin_key, h.provider_updated_at published_at, h.first_seen_at recorded_at,
           coalesce(h.provider_updated_at, h.first_seen_at) changed_at, null::timestamptz withdrawn_at,
           'traffic_message' record_class, null::text subtitle, null::text place_text, null::boolean is_blocked,
           null::text traffic_type, null::int delay_s, h.geom::geometry reach
    from hh_roadworks h
    where h.closed_at is null and h.released
      and h.source_feed = any($1)
      and `+cityBox("h.geom")+`
      and st_dwithin(h.geom::geography, `+cityPoint+`::geography, $10)
    order by h.title, st_astext(h.geom), h.starts_on, h.ends_on, h.site_id) hh
  union all
  select 'roadworks:' || w.source_feed || ':' || w.site_id,
         case when `+cityClosure+` then 'closure' when w.kind = 'roadworks' then 'roadworks'
              when w.kind = 'event' then 'restriction' else 'other' end,
         case when `+cityClosure+` then 'road_closed' when w.kind = 'roadworks' then 'lane_closed'
              when w.kind = 'event' then 'minor' else 'other' end,
         w.road_number, `+cityClass("w.road_number")+`, 'unknown', null::text, w.anchor,
         coalesce(w.starts_at, w.first_seen_at), w.ends_at,
         null::int, null::int, null::int, null::int,
         w.title, w.detail_text, 'de',
         w.source_feed, w.site_id, w.provider_updated_at, w.first_seen_at,
         coalesce(w.provider_updated_at, w.first_seen_at), null::timestamptz,
         'traffic_message', null::text, w.place_text, `+cityClosure+`,
         null::text, null::int, w.geom
  from opendata_roadworks w
  where w.closed_at is null and w.answerable and w.affects_traffic
    and w.source_feed = any($1)
    and (w.ends_at is null or w.ends_at > $2)
    and `+cityBox("w.geom")+`
    and st_dwithin(w.geom::geography, `+cityPoint+`::geography, $10)`, noNote)

// noNote is no point to read a row's note at (citySituations).
const noNote = `null::float8 note_lon, null::float8 note_lat`

// citySituations is the city roadworks rows (a select of eventRow's columns
// to delay_s, then reach) as situations: each under its family's rule, the
// excluded families' left out. noteAt is the longitude and the latitude (over
// b) their notes are read at for a translation (roads.NoteTranslated), noNote
// for rows the cards never translate.
func citySituations(rows, noteAt string) string {
	return `(select b.event_id, b.event_kind, b.severity, b.road_ref, b.road_class, b.direction, b.direction_label, b.location, b.valid_from, b.valid_to, b.lanes_closed, b.lanes_total, b.delay_min, b.affected_length_m, b.headline, b.description, b.text_lang, b.source_ref, b.origin_key, b.published_at, b.recorded_at, b.changed_at, b.withdrawn_at, b.record_class, b.subtitle, b.place_text, b.is_blocked, b.traffic_type, b.delay_s, b.reach,
       array[b.source_ref] source_refs,
       coalesce(k.display_class, 'open') display_class, coalesce(k.audience, 'public') audience,
       null::text confidentiality, k.origin_restriction, b.valid_from shown_from, null::text closure_scope, null::text state_code,
       null::text note_type, null::text referent_from, null::text referent_to, ` + noteAt + `,
       null::bigint note_ref
from (` + rows + `) b
` + rulesOfFamilies("b.source_ref") + `
where not coalesce(k.excluded, false))`
}

// worksListed are the columns of a listed city roadwork (the row s: its
// family c2, its publisher's key c24) that its own row alone holds, read by
// its primary key: the names it gives for its parties, by role
// (roads.WorksRoles), null for a store that publishes none. $18 to $20 are
// where the sources state them (answers.Parties): the source, the role and
// the property. The organisation column names the client only in the table of
// Hamburg's works; in the other stores it may be the publishing authority.
const worksListed = `,
       coalesce((select jsonb_build_object('client', h.organisation) from hh_roadworks h where h.source_feed = s.c2 and h.site_id = s.c24),
                (select jsonb_object_agg(k.r, p.props ->> k.p) from unnest($18::text[], $19::text[], $20::text[]) k(f, r, p)
                   join opendata_roadworks p on p.source_feed = k.f and p.site_id = s.c24 where k.f = s.c2),
                (select jsonb_object_agg(k.r, case k.p when 'organisation' then w.organisation else w.extras ->> k.p end)
                   from unnest($18::text[], $19::text[], $20::text[]) k(f, r, p)
                   join lateral (select w.organisation, w.extras from domains.road_works w
                                  where w.source_id = k.f and split_part(w.external_id, ':', 1) = s.c24 and w.closed_at is null
                                  order by w.external_id limit 1) w on true
                  where k.f = s.c2))`

// rowKinds is, of the family ref, the kinds of rows it has that say which
// answers read it (access.Terms.Rows). A large table is asked for the family's
// first row by its key's order, so its index answers: as an exists, a table of
// one source is scanned whole for every other family (lorry_sevas, 246 MB on
// prod: past 5 s, 2026-12-23). A small one is read once for all families.
func rowKinds(ref string) string {
	return `array(select '` + access.RowsRoadEvents + `' where exists (select from road_events e where e.source_feed = ` + ref + ` and e.deleted_at is null)
             union all select '` + access.RowsCityWorks + `' where (select w.site_id from opendata_roadworks w where w.source_feed = ` + ref + ` order by w.site_id limit 1) is not null
                                    or ` + ref + ` in (select w.source_id from domains.road_works w)
             union all select '` + access.RowsStopSurvey + `' where exists (select from bfrk_stops b where b.source_feed = ` + ref + `)
             union all select '` + access.RowsLorry + `sevas' where (select l.feature_key from lorry_sevas l where l.source_feed = ` + ref + ` order by l.feature_key limit 1) is not null
             union all select '` + access.RowsLorry + `ivm' where (select l.feature_key from lorry_ivm l where l.source_feed = ` + ref + ` order by l.feature_key limit 1) is not null
             union all select '` + access.RowsLorry + `hb' where (select l.feature_key from lorry_hb l where l.source_feed = ` + ref + ` order by l.feature_key limit 1) is not null
             union all select '` + access.RowsLorry + `city' where (select l.feature_key from lorry_city l where l.source_feed = ` + ref + ` order by l.feature_key limit 1) is not null
             union all select '` + access.RowsLongLorry + `' where ` + ref + ` in (select l.source_feed from lorry_long_network l)
             union all select c.kind from (select distinct c.source_feed, c.kind from road_context_features c
                                            where c.closed_at is null and c.kind in ('` + access.RowsBorderCrossing + `', '` + access.RowsMotorwayDetour + `')) c
                        where c.source_feed = ` + ref + `
             union all select '` + access.RowsMotorwayDetour + `' where ` + ref + ` in (select d.source_feed from bw_detours d)
             union all select '` + access.RowsWebcam + `' where ` + ref + ` in (select c.source_feed from hh_cameras c)
             union all select '` + access.RowsMeasured + `' where ` + ref + ` in (select l.source_feed from los_sites l union all select l.source_feed from los_state l)
             union all select '` + access.RowsMeasuredLanes + `' where ` + ref + ` in (select l.source_feed from los_lane_sites l union all select l.source_feed from los_lane_state l)
             union all select '` + access.RowsPlatform + `' where ` + ref + ` in (select a.source_feed from station_accessibility a)
             union all select '` + access.RowsRoadStation + `' where ` + ref + ` in (select s.source_feed from road_weather_stations s) order by 1)`
}
