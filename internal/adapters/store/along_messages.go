package store

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// motorwayMessagesRelation is the platform's statement of the events along
// a motorway's line (its along read with the road operator's own source
// left out, as the motorway page sends it), as it stands: it derives an
// event's fields from the provider payload as the platform does (its
// in-force rule, a jam message's state, the publisher's words for where
// and what, a signed detour, a twin's origin), so it reads the payload,
// and it never answers it: the statement around it answers the listed
// columns. The live road events view is spelled as its definition over
// the base table, and the register's rule on the sources applied to the
// families the key may read.
//
//nolint:misspell // materialized is the SQL keyword
var motorwayMessagesRelation = `with along as materialized (
  select p.g, st_expand(p.g, $9::float8 / 111320.0 * 2) as box
    from unnest($7::float8[], $8::float8[]) as c(lon, lat)
    cross join lateral (select st_setsrid(st_makepoint(c.lon, c.lat), 4326) as g) p
),
-- the line as one collection, so a message's corridor test is one test
-- however many points the line has: the planner sizes a bound array's
-- unnest by its length but a parameter's by a default, and a test per
-- point would make a custom plan of a short line always undercut the
-- generic one, so auto would plan every call anew
along_all as materialized (
  select st_collect(l.g) as g, st_expand(st_collect(l.g), $9::float8 / 111320.0 * 2) as box
    from along l
),
along_events as materialized (
  select distinct e.id
    from along l
    join (select * from road_events where deleted_at is null) e on e.geom && l.box
    cross join lateral (select st_centroid(e.geom) as c) k
   where e.geom is not null
     and e.closed_at is null
     and e.feed_key = any((` + ruledFamilies("$2::text[]") + `)::text[])
     and k.c && l.box
     and st_dwithin(k.c::geography, l.g::geography, $9::float8)
),
road as (
  select 'road_event'::text          as origin,
         e.feed_key                  as source,
         e.publication_id            as source_key,
         e.source_id                 as source_id,
         e.event_type                as event_type,
         null::text                  as abnormal_traffic_type,
         null::text                  as title,
         null::text                  as subtitle,
         e.road_number               as road,
         e.referent_from, e.referent_to, e.distance_from_m, e.distance_to_m,
         null::text                  as extent,
         st_x(st_centroid(e.geom))   as lon,
         st_y(st_centroid(e.geom))   as lat,
         e.overall_start             as since,
         e.overall_end               as until,
         null::int                   as delay_s,
         e.last_seen_at              as last_seen_at,
         null::jsonb                 as detail,
         case when $10::boolean then coalesce(
           jsonb_path_query_first(dp.p, '$.headerInformation.headerInformationExtension.EventName."#text"') #>> '{}',
           jsonb_path_query_first(dp.p, '$.situationRecord.generalPublicComment ? (@.commentType."#text" == "locationDescriptor").comment.values.value."#text"') #>> '{}',
           jsonb_path_query_first(dp.p, '$.situationRecord.groupOfLocations.**.roadName.values.value."#text"') #>> '{}'
         ) end as place_text,
         case when $10::boolean then jsonb_path_query_first(dp.p, '$.situationRecord.generalPublicComment ? (!exists(@.commentType) || @.commentType."#text" == "description").comment.values.value."#text"') #>> '{}' end as detail_text,
         case when e.event_type = 'abnormalTraffic' then (
    jsonb_path_exists(dp.p, '$.situationRecord[*] ? (@.abnormalTrafficType[*]."#text" like_regex "^(stationaryTraffic|queuingTraffic|slowTraffic|heavyTraffic)$" && @.validity[*].validityStatus[*]."#text" == "active")')
    and not (coalesce(jsonb_path_query_first(dp.p, '$.situationRecord.generalPublicComment ? (!exists(@.commentType) || @.commentType."#text" == "description").comment.values.value."#text"') #>> '{}', '') ~* '(besteht nicht mehr|beseitigt|geräumt|wieder (frei|offen|in Betrieb|in Kraft|befahrbar|verfügbar|planmäßig)|normalisiert|aufgehoben|beendet|nicht mehr zu rechnen|kein Zeitverlust mehr|keine Verkehrsbehinderung mehr|störungsfreier Verkehr|gebessert|verbessert|repariert)' and coalesce(jsonb_path_query_first(dp.p, '$.situationRecord.generalPublicComment ? (!exists(@.commentType) || @.commentType."#text" == "description").comment.values.value."#text"') #>> '{}', '') !~* '(stau|stockend|zähfließend|dichter verkehr)')
    and coalesce(
      (select case when x.vt is not null and pg_input_is_valid(x.vt, 'timestamptz') then x.vt::timestamptz end
         from (select jsonb_path_query_first(dp.p, '$.situationVersionTime."#text"') #>> '{}' as vt) x),
      e.first_seen_at) >= $1::timestamptz - make_interval(secs => 21600)) end as jam_record,
         case when e.event_type = 'abnormalTraffic' then coalesce(jsonb_path_query_first(dp.p, '$.situationRecord.generalPublicComment ? (!exists(@.commentType) || @.commentType."#text" == "description").comment.values.value."#text"') #>> '{}', '') ~* '(baustelle|bauarbeiten|arbeitsstelle|sanierung|instandsetzung|baumaßnahme|baumassnahme)' end as works_text,
         case when $10::boolean and e.event_type = 'reroutingManagement' then (select string_agg(v.n, ', ' order by v.o) from (
             select r.j #>> '{}' as n, min(r.o) as o
               from jsonb_path_query(dp.p, '$.situationRecord[*] ? (@."@xsi:type" == "ReroutingManagement").alternativeRoute.**.roadNumber."#text"') with ordinality as r(j, o)
              group by 1
           ) v) end as detour_via,
         case when $10::boolean and e.event_type = 'reroutingManagement' then jsonb_path_exists(dp.p, '$.situationRecord[*] ? (@."@xsi:type" == "ReroutingManagement" && exists(@.forVehiclesWithCharacteristicsOf))') end as detour_vehicles,
         (case when e.feed_key in ('sperrinfosys_sn') then dp.p ->> 'twinOf' when e.feed_key in ('viz_berlin', 'roadworks_mv_planned', 'ald_14d', 'roadworks_akd', 'roadworks_he_gesammelt', 'traffic_nrw', 'traffic_nrw_einzel', 'traffic_hamburg') then (select o.publication_id from road_event_twins l join (select * from road_events where deleted_at is null) o on o.id = l.origin_id and o.closed_at is null and coalesce(o.confidentiality, 'noRestriction') = 'noRestriction' where l.twin_id = e.id) end) as twin_of,
         case when $10::boolean then (coalesce(e.entry_static, jsonb_build_object(
    'pri', coalesce(jsonb_path_query_first(dp.p, '$.situationRecord[0].groupOfLocations.**.alertCMethod4PrimaryPointLocation.alertCLocation.specificLocation."#text"'),
                    jsonb_path_query_first(dp.p, '$.situationRecord[0].groupOfLocations.**.alertCMethod2PrimaryPointLocation.alertCLocation.specificLocation."#text"')),
    'sec', coalesce(jsonb_path_query_first(dp.p, '$.situationRecord[0].groupOfLocations.**.alertCMethod4SecondaryPointLocation.alertCLocation.specificLocation."#text"'),
                    jsonb_path_query_first(dp.p, '$.situationRecord[0].groupOfLocations.**.alertCMethod2SecondaryPointLocation.alertCLocation.specificLocation."#text"')),
    'senses', jsonb_path_query_array(dp.p, '$.situationRecord[*].groupOfLocations.**.alertCDirectionCoded."#text"'),
    'works', jsonb_path_query_first(dp.p, '$.situationRecord[0].generalPublicComment ? (@.commentExtension.commentExtended.commentType2."#text" == "roadworksType").comment.values.value."#text"'),
    'line', jsonb_path_query_first(dp.p, '$.situationRecord[0].groupOfLocations.**.gmlLineString.posList."#text"')
  )) || coalesce((
    select jsonb_build_object('restricted', x.lanes_restricted, 'total', x.lanes_total, 'inuse', x.lanes_in_use, 'width', x.residual_width,
                              'closed', x.closed_lanes, 'shoulder', x.hard_shoulder, 'speed', x.speed_limit, 'mgmt', x.mgmt_now, 'sensesNow', x.senses_now)
      from (select f.*, (count(*) over ())::int as phases_now,
           jsonb_agg(f.mgmt) over () as mgmt_now, jsonb_agg(f.senses) over () as senses_now
      from (
        select s.n, case when s.ps ~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}T' then (s.ps)::timestamptz end as phase_start, case when s.pe ~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}T' then (s.pe)::timestamptz end as phase_end,
               s.lr as lanes_restricted, s.lt as lanes_total, s.lu as lanes_in_use, s.rw as residual_width,
               s.hs as hard_shoulder, s.sl as speed_limit, s.cl as closed_lanes, s.mg as mgmt, s.se as senses
          from jsonb_to_recordset(e.entry_records) as s(n bigint, ps text, pe text, lr text, lt text, lu int, rw text, hs text, sl text, cl jsonb, mg jsonb, se jsonb)
        union all
        select r.n,
               case when r.rec -> 'validity' -> 0 -> 'validityTimeSpecification' -> 0 -> 'overallStartTime' -> 0 ->> '#text' ~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}T' then (r.rec -> 'validity' -> 0 -> 'validityTimeSpecification' -> 0 -> 'overallStartTime' -> 0 ->> '#text')::timestamptz end as phase_start,
               case when r.rec -> 'validity' -> 0 -> 'validityTimeSpecification' -> 0 -> 'overallEndTime' -> 0 ->> '#text' ~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}T' then (r.rec -> 'validity' -> 0 -> 'validityTimeSpecification' -> 0 -> 'overallEndTime' -> 0 ->> '#text')::timestamptz end as phase_end,
               r.rec -> 'impact' -> 0 -> 'numberOfLanesRestricted' -> 0 ->> '#text' as lanes_restricted,
               r.rec -> 'impact' -> 0 -> 'originalNumberOfLanes' -> 0 ->> '#text' as lanes_total,
               nullif((select count(*) from jsonb_path_query(r.rec, '$.impact[0].impactExtension[0].impactExtended[0].laneRestriction[*].lane."#text"') l(v)
                        where l.v #>> '{}' ~ '^lane[0-9]+$'), 0)::int as lanes_in_use,
               r.rec -> 'impact' -> 0 -> 'residualRoadWidth' -> 0 ->> '#text' as residual_width,
               r.rec -> 'impact' -> 0 -> 'impactExtension' -> 0 -> 'impactExtended' -> 0 -> 'hardShoulderStatus' -> 0 ->> '#text' as hard_shoulder,
               r.rec -> 'operatorActionExtension' -> 0 -> 'operatorActionExtended' -> 0 -> 'mainSpeedLimit' -> 0 ->> '#text' as speed_limit,
               jsonb_path_query_array(r.rec, '$.impact.**.closedLanes."#text"') as closed_lanes,
               jsonb_path_query_array(r.rec, '$.roadOrCarriagewayOrLaneManagementType."#text"') as mgmt,
               jsonb_path_query_array(r.rec, '$.groupOfLocations.**.alertCDirectionCoded."#text"') as senses
          from jsonb_array_elements(case when e.entry_records is not null then '[]'::jsonb when jsonb_typeof(dp.p -> 'situationRecord') = 'array' then dp.p -> 'situationRecord' else '[]'::jsonb end) with ordinality as r(rec, n)
      ) f
     where (f.phase_start is null or f.phase_start <= $1::timestamptz)
       and (f.phase_end   is null or f.phase_end   >= $1::timestamptz)
     order by case when f.lanes_in_use is null and case when f.residual_width ~ '^[0-9]+([.][0-9]+)?$' then (f.residual_width)::numeric end = 0 then case when f.lanes_total ~ '^[0-9]+([.][0-9]+)?$' then (f.lanes_total)::numeric end
                   when f.lanes_in_use is not null then case when f.lanes_total ~ '^[0-9]+([.][0-9]+)?$' then (f.lanes_total)::numeric end - f.lanes_in_use end desc nulls last,
              case when f.lanes_restricted ~ '^[0-9]+([.][0-9]+)?$' then (f.lanes_restricted)::numeric end desc nulls last,
              f.n
     limit 1) x
  ), '{}'::jsonb)) end as entry_facts
    from (select * from road_events where deleted_at is null) e
   cross join lateral (
     select case when $10::boolean and jsonb_typeof(e.payload) = 'object' then e.payload || '{}'::jsonb else e.payload end as p
     offset 0) dp
   where e.closed_at is null
     and e.feed_key = any((` + ruledFamilies("$2::text[]") + `)::text[])
     and coalesce(e.confidentiality, 'noRestriction') = 'noRestriction'
     and road_event_in_force_known(e.overall_start, e.overall_end, e.suspended, e.payload, e.valid_windows, $1::timestamptz)
     and ($3::text is null or e.road_number = $3::text)
     and (e.id = any(array(select a.id from along_events a)))
     and e.feed_key = any(array(
       select f.feed_key from feed_checks f
        where f.feed_key = any((` + ruledFamilies("$2::text[]") + `)::text[])
          and (f.checked_at >= $1::timestamptz - make_interval(secs => $6::float8 * f.cadence_s) or (f.paused and f.checked_at is not null))))
),
autobahn_tick as (
  select distinct on (a.road, a.ext_id)
         'autobahn'::text            as origin,
         a.source                    as source,
         a.ext_id                    as source_key,
         a.source                    as source_id,
         a.kind                      as event_type,
         a.abnormal_traffic_type     as abnormal_traffic_type,
         a.title                     as title,
         nullif(btrim(a.subtitle), '')  as subtitle,
         (select case when p is null or p ~ ('(^|[^0-9])' || substr(a.road, 2) || '([^0-9]|$)') then a.road else 'A' || substring(p from 'A\s?([0-9]{1,3})') end from substring(coalesce(a.title, '') from '^\s*(A\s?[0-9]{1,3}[a-z]?(?:(?:\s*[-,/_&+]\s*|\s+(?:und\s+)?)A\s?[0-9]{1,3}[a-z]?)*)') as p) as road,
         null::text as referent_from, null::text as referent_to,
         null::int  as distance_from_m, null::int as distance_to_m,
         a.extent                    as extent,
         st_x(a.geom::geometry)      as lon,
         st_y(a.geom::geometry)      as lat,
         a.raw                       as raw,
         a.raw_hash                  as raw_hash,
         null::timestamptz           as until,
         a.delay_s                   as delay_s,
         a.observed_at               as last_seen_at
    from autobahn_events a
   where a.observed_at <= $1::timestamptz
     and a.observed_at >  $1::timestamptz - make_interval(secs => $4::int)
     and a.source <> 'autobahn' and a.source = any((` + ruledFamilies("$2::text[]") + `)::text[])
     and ($3::text is null or (select case when p is null or p ~ ('(^|[^0-9])' || substr(a.road, 2) || '([^0-9]|$)') then a.road else 'A' || substring(p from 'A\s?([0-9]{1,3})') end from substring(coalesce(a.title, '') from '^\s*(A\s?[0-9]{1,3}[a-z]?(?:(?:\s*[-,/_&+]\s*|\s+(?:und\s+)?)A\s?[0-9]{1,3}[a-z]?)*)') as p) = $3::text)
   order by a.road, a.ext_id, a.observed_at desc
),
autobahn_sited as (
  select t.*, count(*) over (partition by t.road, t.event_type, regexp_replace(t.source_key, '[.]de[0-9]+$', ''), t.title, t.subtitle) as siblings
    from autobahn_tick t
   cross join along_all w
   where st_point(t.lon, t.lat) && w.box and st_dwithin(st_point(t.lon, t.lat)::geography, w.g::geography, $9::float8)
),
autobahn_resolved as (
  select t.*, ar.raw as payload
    from autobahn_sited t
   cross join lateral (select autobahn_raw_resolve(t.raw, t.raw_hash, t.source_key, t.last_seen_at) as raw offset 0) ar
),
autobahn_keyed as (
  select r.*, jsonb_build_array(r.road, r.source_key) as site
    from autobahn_resolved r
   where r.siblings = 1
  union all
  select r.*, jsonb_build_array(
      r.road, r.event_type, regexp_replace(r.source_key, '[.]de[0-9]+$', ''),
      r.title, r.subtitle,
      case when coalesce(btrim(r.title), '') = '' and coalesce(btrim(r.subtitle), '') = '' then r.extent end,
      r.abnormal_traffic_type, r.delay_s,
      r.payload->>'isBlocked', r.payload->>'averageSpeed', s.starts_at, s.future,
      case when r.payload->>'startTimestamp' is null then null
           when pg_input_is_valid(r.payload->>'startTimestamp', 'timestamptz') then ((r.payload->>'startTimestamp')::timestamptz)::text
           else 'unreadable:' || (r.payload->>'startTimestamp') end,
      (with d as (
              select a.o, a.x, case when jsonb_typeof(a.x) = 'string' then regexp_replace((a.x #>> '{}'), '^[\t\n\v\f\r\u0020\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000\ufeff]+|[\t\n\v\f\r\u0020\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000\ufeff]+$', '', 'g') else '' end as t
              from jsonb_array_elements(case when jsonb_typeof(r.payload->'description') = 'array' then r.payload->'description' else '[]'::jsonb end)
                   with ordinality as a(x, o)),
            maybe_dropped as (select o from d where t <> '' and t ~* '^Beginn:|seit[\t\n\v\f\r\u0020\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000\ufeff]+[0-9]'),
            printed as (
              select d.o from d
              where d.t <> '' and d.o not in (select o from maybe_dropped)
                and (d.t !~ ':$'
                     or coalesce((select n.t <> '' from d as n
                                   where n.o > d.o and n.o not in (select o from maybe_dropped)
                                   order by n.o limit 1), false)))
       select coalesce(jsonb_agg(d.x order by d.o), '[]'::jsonb)
       from d
       where d.o < coalesce((select min(b.o) from d as b
                              where b.t = '' and b.o > (select o from printed order by o offset 1 limit 1)), 2147483647))) as site
    from autobahn_resolved r
   cross join lateral (
    select coalesce(
             case when r.payload->>'startTimestamp' is not null and pg_input_is_valid(r.payload->>'startTimestamp', 'timestamptz')
                  then (r.payload->>'startTimestamp')::timestamptz end,
             (select case when ph is not null
                               and pg_input_is_valid(format('20%s-%s-%s %s:%s', ph[3], ph[2], ph[1], ph[4], ph[5]), 'timestamp')
                          then format('20%s-%s-%s %s:%s', ph[3], ph[2], ph[1], ph[4], ph[5])::timestamp at time zone 'Europe/Berlin' end
                from regexp_match(
                       case when jsonb_typeof(r.payload->'description') = 'array'
                            then concat_ws(' ', r.payload->'description'->>0, r.payload->'description'->>1, r.payload->'description'->>2, r.payload->'description'->>3) end,
                       '(?:gültig:|Beginn:)[[:space:]]*([0-9]{1,2})[.]([0-9]{1,2})[.](?:20)?([0-9]{2})[[:space:]]+(?:(?:um|von)[[:space:]]+)?([0-9]{1,2}):([0-9]{2})') as ph)
           ) as starts_at,
           coalesce(r.payload->>'future', '') = 'true' as future
    offset 0) s
   where r.siblings > 1
),
autobahn as (
  select distinct on (k.site) origin, source, source_key, source_id, event_type, abnormal_traffic_type, title, subtitle,
         road, referent_from, referent_to, distance_from_m, distance_to_m, extent, lon, lat,
         case when k.payload ->> 'startTimestamp' ~ '^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}'
              then (k.payload ->> 'startTimestamp')::timestamptz end as since,
         until, delay_s, last_seen_at,
         case when $10::boolean and jsonb_typeof(k.payload->'description') = 'array' then k.payload->'description' end as detail,
         null::text as place_text,
         null::text as detail_text,
         null::boolean as jam_record,
         null::boolean as works_text,
         null::text as detour_via,
         null::boolean as detour_vehicles,
         null::text as twin_of,
         null::jsonb as entry_facts
    from autobahn_keyed k
   where not coalesce(not autobahn_validity_overlaps(k.payload->'description', $1::timestamptz, $1::timestamptz), false)
   order by k.site, (k.lat is null), k.source_key
)
select origin, source, source_id, source_key, event_type, abnormal_traffic_type, title, subtitle, road,
       referent_from, referent_to, distance_from_m, distance_to_m, extent, lon, lat, since, until,
       delay_s, last_seen_at, detail, place_text, detail_text, jam_record, works_text, detour_via, detour_vehicles, twin_of, entry_facts,
       count(*) over () as in_force
  from (
select u.*,
       row_number() over (partition by u.origin order by u.source, u.source_key) as rn_in_origin
  from (select * from road union all select * from autobahn) u
 where u.since is null or u.since <= $1::timestamptz
) z
 order by z.rn_in_origin, z.origin, z.source, z.source_key
 limit $5::int`

// motorwayMessages are the events in force at $1 of the families $2 (on
// the road $3, none: any) within $9 metres of the line points ($7
// longitudes, $8 latitudes), as the motorway page reads them: each
// publisher only while its newest check is within $6 of its cadences, the
// road operator's items of sweeps at most $4 seconds old, the publisher's
// own words read ($10), at most $5 rows.
var motorwayMessages = named("api_motorway_messages", `
select origin, source, source_id, source_key, event_type, abnormal_traffic_type, title, subtitle, road,
       lon::float8, lat::float8, since, until, delay_s::int, last_seen_at, jam_record, works_text,
       place_text, detail_text, detour_via, detour_vehicles, twin_of
from (`+motorwayMessagesRelation+`
) r`, "timestamptz", "text[]", "text", "int", "int", "float8", "float8[]", "float8[]", "float8", "boolean")

// relayMunis are the open, keyed municipalities within $3 metres
// (relayMuniReachM) of each point ($1 longitudes, $2 latitudes), with their points:
// the platform's relay rule's read, each once, asked only when a Land
// answers (roads.RelayMuniAsk). The points are walked by their subscripts,
// not unnested: the planner sizes a bound array's unnest by its length but
// a parameter's by a default, so a custom plan for one point would always
// undercut the generic one and auto would plan every call anew; by
// subscript, both plans size the walk alike.
var relayMunis = named("api_motorway_relay_munis", `
select distinct x.admin_code, x.x, x.y
  from generate_subscripts($1::float8[], 1) as i
  cross join lateral (select ($1::float8[])[i] as lon, ($2::float8[])[i] as lat) m
  cross join lateral (select g.admin_code, ST_X(g.geom::geometry) as x, ST_Y(g.geom::geometry) as y
    from gazetteer_places g
   where g.closed_at is null and g.source_id = 'bkg_gvisys' and g.kind = 'city'
     and g.admin_code ~ '^[0-9]{2,}' and g.geom is not null
     and ST_DWithin(g.geom, ST_SetSRID(ST_MakePoint(m.lon::float8, m.lat::float8), 4326)::geography, $3::float8)) x`,
	"float8[]", "float8[]", "float8")

// feedChecks are each listed source's ($1) last check, its cadence and
// whether its refresh is paused, as the platform reads them.
var feedChecks = named("api_feed_checks", `
select f.feed_key, f.checked_at, f.cadence_s, coalesce(d.paused, false)
from feed_checks f
left join control.data_status d on d.ledger = 'feed' and d.key = f.feed_key
where f.feed_key = any($1::text[])`, "text[]")

// The platform's settings of the messages read: the road operator's sweep
// age and the cadences a publisher's check may lag.
const (
	// relayMuniReachM is the platform's reach of the relay rule's read: no
	// radius of its own plus 30 km, passed whole so no plan adds per point.
	relayMuniReachM        = 0.0 + 30000
	messagesAutobahnFreshS = 1800
	messagesCadences       = 3.0
)

// MotorwayMessages reads the messages along the road: the events of the
// families within the corridor of its register line, the municipalities
// the relay rule asks for, the police sources' newest checks, the Länder
// of the road's junctions in its order and its junctions. A road with no
// line reads no event.
func (s *Store) MotorwayMessages(ctx context.Context, road string, families []string, at time.Time) (roads.MessagesRead, error) {
	shapes, err := s.roadShapes(ctx)
	if err != nil {
		return roads.MessagesRead{}, err
	}
	lons, lats := lineArrays(shapes[road].register)
	lands := s.lands.current(s.nowFn(), s.roads.staleFor)
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (roads.MessagesRead, error) {
		out := roads.MessagesRead{Rows: []roads.MessageRow{}, Checks: map[string]ampel.Confirmation{}, Lands: []string{}}
		if len(lons) > 0 && len(families) > 0 {
			rows, _ := run(ctx, tx, motorwayMessages, at, families, nil, messagesAutobahnFreshS, roads.MessagesMax+1, messagesCadences,
				lons, lats, float64(roads.MessagesCorridorM), true)
			var err error
			if out.Rows, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.MessageRow, error) {
				var m roads.MessageRow
				err := r.Scan(&m.Origin, &m.Source, &m.SourceID, &m.SourceKey, &m.EventType, &m.AbnormalTrafficType, &m.Title, &m.Subtitle, &m.Road,
					&m.Lon, &m.Lat, &m.Since, &m.Until, &m.DelayS, &m.LastSeen, &m.JamRecord, &m.WorksText,
					&m.PlaceText, &m.DetailText, &m.DetourVia, &m.DetourVehicles, &m.TwinOf)
				return m, err
			}); err != nil {
				return out, err
			}
		}
		events, _ := roads.MessageEventsOf(out.Rows)
		if mlons, mlats, ok := roads.RelayMuniAsk(events); ok {
			rows, _ := run(ctx, tx, relayMunis, mlons, mlats, relayMuniReachM)
			var err error
			if out.Munis, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.RelayMuni, error) {
				var m roads.RelayMuni
				err := r.Scan(&m.AGS, &m.X, &m.Y)
				return m, err
			}); err != nil {
				return out, err
			}
		}
		rows, _ := run(ctx, tx, feedChecks, roads.PoliceSightFamilies)
		var (
			key string
			c   ampel.Confirmation
		)
		if _, err := pgx.ForEachRow(rows, []any{&key, &c.At, &c.IntervalS, &c.Paused}, func() error {
			out.Checks[key] = c
			c = ampel.Confirmation{}
			return nil
		}); err != nil {
			return out, err
		}
		reg, err := registerOf(ctx, tx, shapes, lands, road)
		if err != nil || reg == nil {
			return out, err
		}
		for _, j := range reg.Junctions {
			if j.Land != nil && !slices.Contains(out.Lands, *j.Land) {
				out.Lands = append(out.Lands, *j.Land)
			}
		}
		if len(out.Rows) == 0 {
			return out, nil
		}
		rows, _ = run(ctx, tx, motorwayExitsWarm, road)
		if out.Exits, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.Junction, error) {
			var j roads.Junction
			err := r.Scan(&j.ID, &j.Name, &j.Kind, &j.Number, &j.State, &j.Lat, &j.Lon)
			return j, err
		}); err != nil {
			return out, err
		}
		roads.PlaceExits(*reg, out.Exits)
		return out, nil
	})
}
