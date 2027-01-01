package store

// The city roadworks of a place, as the platform's place answers read them:
// Hamburg's Bauweiser sites and the cities' and Länder's open roadworks
// portals. The statement reads the stores' own tables and applies the
// filters of the views the platform reads them through, as the API reads
// every store: a Bauweiser site that is open and released
// (hh_roadworks_live), a portal's site that is open, answerable and affects
// traffic (opendata_roadworks_live); the same conditions are the predicates
// of the stores' partial GiST indexes, which the radius test uses. The
// families' rules (contract_source_rules: excluded, audience, display) are
// applied as on every situation. The list around a
// position (situationsNear) reads them by their point; a road's page reads
// the portals' by the road number some of them give (road_works.go). The city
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
//
// A portal's site is an area of many points, and measuring it on the ellipsoid
// is most of the read's cost in a large city: it is measured once (offset 0),
// for the radius and for the list, and only if it is in the asked window and
// no further north or south than the radius (cityBox reaches further; a degree
// of latitude is never shorter than 110 570 metres).
var cityWorksNear = citySituations(`
  select hh.event_id, hh.event_kind, hh.severity, hh.road_ref, hh.road_class, hh.direction, hh.direction_label, hh.location, hh.valid_from, hh.valid_to, hh.lanes_closed, hh.lanes_total, hh.delay_min, hh.affected_length_m, hh.headline, hh.description, hh.text_lang, hh.source_ref, hh.origin_key, hh.published_at, hh.recorded_at, hh.changed_at, hh.withdrawn_at, hh.record_class, hh.subtitle, hh.place_text, hh.is_blocked, hh.traffic_type, hh.delay_s, hh.reach, hh.dist from (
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
           null::text traffic_type, null::int delay_s, h.geom::geometry reach, st_distance(h.geom::geography, `+cityPoint+`::geography) dist
    from hh_roadworks h
    where h.closed_at is null and h.released
      and h.source_feed = any($1)
      and `+cityBox("h.geom")+`
      and st_dwithin(h.geom::geography, `+cityPoint+`::geography, $10)
    order by h.title, st_astext(h.geom), h.starts_on, h.ends_on, h.site_id) hh
  union all
  select 'roadworks:' || w.source_feed || ':' || w.site_id,
         case when w.closed then 'closure' when w.kind = 'roadworks' then 'roadworks'
              when w.kind = 'event' then 'restriction' else 'other' end,
         case when w.closed then 'road_closed' when w.kind = 'roadworks' then 'lane_closed'
              when w.kind = 'event' then 'minor' else 'other' end,
         w.road_number, `+cityClass("w.road_number")+`, 'unknown', null::text, w.anchor,
         coalesce(w.starts_at, w.first_seen_at), w.ends_at,
         null::int, null::int, null::int, null::int,
         w.title, w.detail_text, 'de',
         w.source_feed, w.site_id, w.provider_updated_at, w.first_seen_at,
         coalesce(w.provider_updated_at, w.first_seen_at), null::timestamptz,
         'traffic_message', null::text, w.place_text, w.closed,
         null::text, null::int, w.geom, w.dist
  from (select w.source_feed, w.site_id, w.kind, w.road_number, w.anchor, w.starts_at, w.ends_at, w.first_seen_at, w.title, w.detail_text, w.provider_updated_at, w.place_text, w.geom,
               `+cityClosure+` closed, st_distance(w.geom::geography, `+cityPoint+`::geography) dist
  from opendata_roadworks w
  where w.closed_at is null and w.answerable and w.affects_traffic
    and w.source_feed = any($1)
    and (w.ends_at is null or w.ends_at > $2)
    and (w.ends_at is null or w.ends_at > $15)
    and (coalesce(w.starts_at, w.first_seen_at) < $16 or coalesce(w.starts_at, w.first_seen_at) <= $2)
    and `+cityBox("w.geom")+`
    and w.geom && st_expand(`+cityPoint+`, 180, $10 / 110570)
  offset 0) w
  where w.dist <= $10`, "b.dist", noNote)

// noNote is no point to read a row's note at (citySituations).
const noNote = `null::float8 note_lon, null::float8 note_lat`

// citySituations is the city roadworks rows (a select of eventRow's columns
// to delay_s, then reach) as situations, dist (over b) their distance to the
// asked point: each under its family's rule, the
// excluded families' left out. noteAt is the longitude and the latitude (over
// b) their notes are read at for a translation (roads.NoteTranslated), noNote
// for rows the cards never translate.
func citySituations(rows, dist, noteAt string) string {
	return `(select b.event_id, b.event_kind, b.severity, b.road_ref, b.road_class, b.direction, b.direction_label, b.location, b.valid_from, b.valid_to, b.lanes_closed, b.lanes_total, b.delay_min, b.affected_length_m, b.headline, b.description, b.text_lang, b.source_ref, b.origin_key, b.published_at, b.recorded_at, b.changed_at, b.withdrawn_at, b.record_class, b.subtitle, b.place_text, b.is_blocked, b.traffic_type, b.delay_s, b.reach, ` + dist + ` dist,
       array[b.source_ref] source_refs,
       coalesce(k.display_class, 'open') display_class, coalesce(k.audience, 'public') audience,
       null::text confidentiality, k.origin_restriction, null::tstzmultirange valid_windows, b.valid_from shown_from, null::text closure_scope, null::text state_code,
       null::text note_type, null::text referent_from, null::text referent_to, ` + noteAt + `,
       null::bigint note_ref, false start_unread
from (` + rows + `) b
` + rulesOfFamilies("b.source_ref") + `
where not coalesce(k.excluded, false))`
}

// worksListed are the columns of a listed city roadwork (the row s: its
// family c2, its publisher's key c24) that its own row alone holds, read by
// its primary key: its parties (partiesOf), what it states of the works
// (statedOf) and, when it stands for several sections of one work
// (workGroups), each of them with its own.
var worksListed = `,
       ` + partiesOf + `,
       ` + statedOf + `,
       (select jsonb_agg(jsonb_build_object('id', s.c1, 'key', s.c24, 'kind', s.c3, 'severity', s.c4, 'lat', s.c9, 'lon', s.c10, 'from', s.c11, 'until', s.c12,
                                            'updated', s.c20, 'place', s.place, 'distance', s.dist, 'parties', ` + partiesOf + `, 'work', ` + statedOf + `) order by s.dist, s.c1)
          from (select f.event_id c1, f.source_ref c2, f.event_kind c3, f.severity c4, st_y(f.location) c9, st_x(f.location) c10, f.shown_from c11, f.valid_to c12,
                       f.changed_at c20, f.origin_key c24, f.place_text place, f.dist
                  from several f where f.stands = s.c1) s)`

// partiesOf are the names a city roadwork (s, as worksListed) gives for its
// parties, by role (roads.WorksRoles), null for a store that publishes none.
// $18 to $20 are where the sources state them (answers.Parties): the source,
// the role and the property. The organisation column names the client only in
// the table of Hamburg's works; in the other stores it may be the publishing
// authority.
const partiesOf = `coalesce((select jsonb_build_object('client', h.organisation) from hh_roadworks h where h.source_feed = s.c2 and h.site_id = s.c24),
                (select jsonb_object_agg(k.r, p.props ->> k.p) from unnest($18::text[], $19::text[], $20::text[]) k(f, r, p)
                   join opendata_roadworks p on p.source_feed = k.f and p.site_id = s.c24 where k.f = s.c2),
                (select jsonb_object_agg(k.r, case k.p when 'organisation' then w.organisation else w.extras ->> k.p end)
                   from unnest($18::text[], $19::text[], $20::text[]) k(f, r, p)
                   join lateral (select w.organisation, w.extras from domains.road_works w
                                  where w.source_id = k.f and split_part(w.external_id, ':', 1) = s.c24 and w.closed_at is null
                                  order by w.external_id limit 1) w on true
                  where k.f = s.c2))`

// statedOf is what a city roadwork (s, as worksListed) states of the works
// (workFactsOf); null for any other situation.
var statedOf = `case when starts_with(s.c1, 'roadworks:') then coalesce(
                (select ` + workFactsOf("p.source_feed", "p.props", "p.detail_text") + `
                   from opendata_roadworks p where p.source_feed = s.c2 and p.site_id = s.c24),
                (select ` + workFactsOf("w.source_id", "w.extras", "w.description") + `
                   from domains.road_works w
                  where w.anchor && st_setsrid(st_makepoint(s.c10, s.c9), 4326) and w.source_id = s.c2
                    and split_part(w.external_id, ':', 1) = s.c24 and w.closed_at is null
                  order by w.external_id limit 1)) end`

// oneWork is what the sections of one work share, as one key: a publisher
// that draws a work in several sections, or each direction of the road apart,
// repeats its words on every one of them. They are its source, road, title
// and words; where the publisher gives no road, its place too. A row in force
// at $2 and one still to come are never one work: a list with a window ahead
// would tell the one as the other.
const oneWork = `md5(row(e.source_ref, e.road_ref, e.headline, e.description, case when e.road_ref is null then e.place_text end,
                            coalesce(e.shown_from > $2::timestamptz, false))::text)`

// workGroups are the city roadworks told that others say the same of
// (oneWork), each with the one that stands for its work (stands: the gravest
// of its sections, then the nearest) and how many sections that has. Two are
// sections of one work when they lie, by a chain of such sections, at most
// $24 metres apart: the same words farther off are another work. A row that
// names neither words nor a road or place is in no group, as every other
// situation is, and none is when $24 is 0. The distance is measured in UTM
// zone 32N, whose scale is off by about a thousandth in Germany.
const workGroups = `
  select e.event_id, first_value(e.event_id) over (partition by e.work, e.cluster order by e.grave desc, e.dist, e.event_id) stands,
         count(*) over (partition by e.work, e.cluster) sections
  from (select e.event_id, e.dist, e.grave, e.work, st_clusterdbscan(st_transform(e.reach, 25832), $24::float8, 1) over (partition by e.work) cluster
        from (select e.event_id, e.dist, e.grave, e.reach, e.work, count(*) over (partition by e.work) alike
              from (select e.event_id, e.dist, e.reach, coalesce(array_position($6::text[], e.severity), 0) grave, ` + oneWork + ` work
                    from told e
                    where $24::float8 > 0 and starts_with(e.event_id, 'roadworks:') and e.reach is not null and e.description is not null
                      and coalesce(e.road_ref, e.place_text) is not null) e) e
        where e.alike > 1) e`

// workFactsOf is what a stored city roadwork states (roads.PublishedWork): the
// text of its period, its page, and of its properties props the facts its
// source names there ($21 to $23: the source, the fact, the property; the
// property description is the row's own column). A work of
// domains.road_works is found by the point it is shown at, whose index the
// read uses: a look through all of its source's took 20 ms for 114 works.
func workFactsOf(source, props, description string) string {
	return `jsonb_build_object('hours', period_text, 'page', link,
                        'facts', (select jsonb_object_agg(k.r, case k.p when 'description' then to_jsonb(` + description + `) else ` + props + ` -> k.p end) from unnest($21::text[], $22::text[], $23::text[]) k(f, r, p) where k.f = ` + source + `))`
}
