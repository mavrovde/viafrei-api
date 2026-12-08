package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
)

// nowReportsRelation is the current site renderer's national read of the
// road reports in force, as it stands: it derives an event's fields from
// the provider payload as the platform does (its in-force rule, the
// Autobahn sibling keys and start), so it reads the payload, and it never
// answers it: the statement around it answers the listed columns.
//
//nolint:misspell // materialized is the SQL keyword
var nowReportsRelation = `with road as (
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
         null::text as place_text,
         null::text as detail_text,
         case when e.event_type = 'abnormalTraffic' then (
    jsonb_path_exists(dp.p, '$.situationRecord[*] ? (@.abnormalTrafficType[*]."#text" like_regex "^(stationaryTraffic|queuingTraffic|slowTraffic|heavyTraffic)$" && @.validity[*].validityStatus[*]."#text" == "active")')
    and not (coalesce(jsonb_path_query_first(dp.p, '$.situationRecord.generalPublicComment ? (!exists(@.commentType) || @.commentType."#text" == "description").comment.values.value."#text"') #>> '{}', '') ~* '(besteht nicht mehr|beseitigt|geräumt|wieder (frei|offen|in Betrieb|in Kraft|befahrbar|verfügbar|planmäßig)|normalisiert|aufgehoben|beendet|nicht mehr zu rechnen|kein Zeitverlust mehr|keine Verkehrsbehinderung mehr|störungsfreier Verkehr|gebessert|verbessert|repariert)' and coalesce(jsonb_path_query_first(dp.p, '$.situationRecord.generalPublicComment ? (!exists(@.commentType) || @.commentType."#text" == "description").comment.values.value."#text"') #>> '{}', '') !~* '(stau|stockend|zähfließend|dichter verkehr)')
    and coalesce(
      (select case when x.vt is not null and pg_input_is_valid(x.vt, 'timestamptz') then x.vt::timestamptz end
         from (select jsonb_path_query_first(dp.p, '$.situationVersionTime."#text"') #>> '{}' as vt) x),
      e.first_seen_at) >= $1::timestamptz - make_interval(secs => 21600)) end as jam_record,
         case when e.event_type = 'abnormalTraffic' then coalesce(jsonb_path_query_first(dp.p, '$.situationRecord.generalPublicComment ? (!exists(@.commentType) || @.commentType."#text" == "description").comment.values.value."#text"') #>> '{}', '') ~* '(baustelle|bauarbeiten|arbeitsstelle|sanierung|instandsetzung|baumaßnahme|baumassnahme)' end as works_text,
         null::text as detour_via,
         null::boolean as detour_vehicles,
         (case when e.feed_key in ('sperrinfosys_sn') then dp.p ->> 'twinOf' when e.feed_key in ('viz_berlin', 'roadworks_mv_planned', 'ald_14d', 'roadworks_akd', 'roadworks_he_gesammelt', 'traffic_nrw', 'traffic_nrw_einzel', 'traffic_hamburg') then (select o.publication_id from road_event_twins l join (select * from road_events where deleted_at is null) o on o.id = l.origin_id and o.closed_at is null and coalesce(o.confidentiality, 'noRestriction') = 'noRestriction' where l.twin_id = e.id) end) as twin_of,
         null::jsonb as entry_facts
    from (select * from road_events where deleted_at is null) e
   cross join lateral (
     select e.payload as p
     offset 0) dp
   where e.closed_at is null
     and e.feed_key = any((` + ruledFamilies("$2::text[]") + `)::text[])
     and coalesce(e.confidentiality, 'noRestriction') = 'noRestriction'
     and road_event_in_force_known(e.overall_start, e.overall_end, e.suspended, e.payload, e.valid_windows, $1::timestamptz)
     and e.feed_key = any(array(
       select f.feed_key from feed_checks f
        where f.feed_key = any((` + ruledFamilies("$2::text[]") + `)::text[])
          and (f.checked_at >= $1::timestamptz - make_interval(secs => $5::float8 * f.cadence_s) or (f.paused and f.checked_at is not null))))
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
         a.road                      as listing_road,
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
     and a.observed_at >  $1::timestamptz - make_interval(secs => $3::int)
     and a.source = any((` + ruledFamilies("$2::text[]") + `)::text[])
   order by a.road, a.ext_id, a.observed_at desc
),
autobahn_owned as (
  select t.*, (select case when p is null or p ~ ('(^|[^0-9])' || substr(t.listing_road, 2) || '([^0-9]|$)') then t.listing_road else 'A' || substring(p from 'A\s?([0-9]{1,3})') end from substring(coalesce(t.title, '') from '^\s*(A\s?[0-9]{1,3}[a-z]?(?:(?:\s*[-,/_&+]\s*|\s+(?:und\s+)?)A\s?[0-9]{1,3}[a-z]?)*)') as p) as road
    from autobahn_tick t
),
autobahn_sited as (
  select t.*, count(*) over (partition by t.road, t.event_type, regexp_replace(t.source_key, '[.]de[0-9]+$', ''), t.title, t.subtitle) as siblings
    from autobahn_owned t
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
         null::jsonb as detail,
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
 limit $4::int`

// nowReports are the reports in force in Germany, as the current site
// renderer reads them for its home: the message publishers' open messages
// of the families $2 in force at $1 (a jam message only while it is one:
// a queuing type, not cleared in its own words, its version at most six
// hours old), each publisher only while its newest check is within $5 of
// its cadences; and the road operator's items of its sweeps at most $3
// seconds old, one per site, inside the validity their description states.
// A start after $1 is not in force. At most $4 rows, the two halves
// interleaved so neither can push the other out.
var nowReports = named("api_now_reports", `
select origin, source, source_id, source_key, event_type, abnormal_traffic_type, title, subtitle, road,
       referent_from, referent_to, extent, lon::float8, lat::float8, since, until, delay_s::int, last_seen_at, jam_record, works_text
from (`+nowReportsRelation+`
) r`, "timestamptz", "text[]", "int", "int", "float8")

// nowReportPlaces are the nearest named junction of each report's road to
// its point within $4 metres ($1 longitudes, $2 latitudes, $3 roads, in
// the reports' order), its name's source and how far; and whether the
// gazetteer holds any place.
var nowReportPlaces = named("api_now_report_places", `
select q.ord::int, j.name, j.source_id, round(j.dist_m)::int, g.loaded
  from unnest($1::float8[], $2::float8[], $3::text[]) with ordinality as q(lon, lat, road, ord)
  cross join (select exists (select 1 from gazetteer_places) as loaded) g
  left join lateral (
    select p.name, p.source_id, st_distance(p.geom, st_setsrid(st_makepoint(q.lon, q.lat), 4326)::geography) as dist_m
      from gazetteer_places p
     where p.kind = 'junction' and p.road = q.road and p.closed_at is null and p.geom is not null
       and st_dwithin(p.geom, st_setsrid(st_makepoint(q.lon, q.lat), 4326)::geography, $4::float8)
     order by p.geom <-> st_setsrid(st_makepoint(q.lon, q.lat), 4326)::geography
     limit 1) j on true
 order by q.ord`, "float8[]", "float8[]", "text[]", "float8")

// nowJunctions are the named junctions of the motorways $1, as the
// location-code list gives them when the families $2 hold it under the
// source rules, each road's in code order.
var nowJunctions = named("api_now_junctions", `
select t.road_number, coalesce(t.junction_no, ''), btrim(t.name), coalesce(t.stcd, 0)::int
  from tmc_locations t
 where t.cid = 58 and t.tabcd = 1 and t.tcd = 1 and t.road_number = any($1::text[]) and coalesce(btrim(t.name), '') <> ''
   and '`+catalogue.ExitRegisterFamily+`' = any((`+ruledFamilies("$2::text[]")+`)::text[])
 order by t.road_number, t.lcd`, "text[]", "text[]")

// NowReports reads the reports in force at at of the families, from the
// kept read when it holds one (nowKeptRead).
func (s *Store) NowReports(ctx context.Context, families []string, at time.Time) ([]now.ReportRow, error) {
	return nowKeptRead(ctx, s, "reports", [][]string{families}, at, func(ctx context.Context, at time.Time) ([]now.ReportRow, error) {
		return s.nowReportsAt(ctx, families, at)
	})
}

// nowReportsAt reads the reports in force at at of the families now.
func (s *Store) nowReportsAt(ctx context.Context, families []string, at time.Time) ([]now.ReportRow, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]now.ReportRow, error) {
		rows, _ := run(ctx, tx, nowReports, at, families, now.ReportsAutobahnFreshS, now.ReportRows, float64(now.ReportsCheckedIntervals))
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (now.ReportRow, error) {
			var x now.ReportRow
			err := r.Scan(&x.Origin, &x.Source, &x.SourceID, &x.SourceKey, &x.EventType, &x.AbnormalTrafficType, &x.Title, &x.Subtitle, &x.Road,
				&x.ReferentFrom, &x.ReferentTo, &x.Extent, &x.Lon, &x.Lat, &x.Since, &x.Until, &x.DelayS, &x.LastSeen, &x.JamRecord, &x.WorksText)
			return x, err
		})
	})
}

// NowReportPlaces looks up the nearest named junction of each located
// event's road.
func (s *Store) NowReportPlaces(ctx context.Context, events []now.Event) ([]now.NearRow, error) {
	lons, lats, roads := make([]float64, len(events)), make([]float64, len(events)), make([]string, len(events))
	for i, e := range events {
		lons[i], lats[i], roads[i] = *e.Lon, *e.Lat, *e.Road
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]now.NearRow, error) {
		rows, _ := run(ctx, tx, nowReportPlaces, lons, lats, roads, float64(now.JunctionNearM))
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (now.NearRow, error) {
			var x now.NearRow
			err := r.Scan(&x.Ord, &x.Name, &x.Source, &x.Metres, &x.Loaded)
			return x, err
		})
	})
}

// NowJunctions reads the named junctions of the motorways.
func (s *Store) NowJunctions(ctx context.Context, roads, families []string) ([]now.Junction, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]now.Junction, error) {
		rows, _ := run(ctx, tx, nowJunctions, roads, families)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (now.Junction, error) {
			var x now.Junction
			err := r.Scan(&x.Road, &x.No, &x.Name, &x.Subtype)
			return x, err
		})
	})
}
