with answering as (
  select e.event_id, case when ((select $18::bool)::bool)::bool and e.source_ref = any(((select $19::text[])::text[])::text[]) then 'roadworks' else e.event_kind end event_kind, e.severity, e.road_ref, e.road_class, e.direction, e.direction_label, e.location, e.valid_from, e.valid_to, e.lanes_closed, e.lanes_total, e.delay_min, e.affected_length_m, e.headline, e.description, e.text_lang, e.source_ref, e.origin_key, e.published_at, e.recorded_at, e.changed_at, e.withdrawn_at, e.record_class, e.subtitle, e.place_text, e.is_blocked, e.traffic_type, e.delay_s, e.source_refs, e.display_class, e.audience, e.confidentiality, e.origin_restriction, e.shown_from, e.closure_scope, e.state_code, e.note_type, e.referent_from, e.referent_to, e.note_lon, e.note_lat, e.note_ref
  from (with newest as (
  select x.road, x.kind, x.at from (
    select s.road, s.kind, s.observed_at as at, max(s.observed_at) over (partition by s.road) road_at from autobahn_sweeps s
    where s.kind = any(array['warning', 'roadworks', 'closure', 'closure_entry_exit'])) x
  where x.at = x.road_at and x.at > ((select $2::timestamptz)::timestamptz)::timestamptz - interval '30 minutes'),
autobahn as (
  select e.observed_at, e.road, e.kind, e.ext_id, e.title, e.subtitle, e.abnormal_traffic_type, e.delay_s, e.geom, e.source, coalesce(e.land_code, contract_junction_land(st_pointonsurface(e.geom::geometry)::geography)) land_code,
         coalesce(e.raw->>'isBlocked', c.blocked) blocked, coalesce(e.raw->>'startTimestamp', c.starts) starts,
         coalesce(e.raw->'description', c.lines) lines, coalesce(e.raw->>'future', c.future) future
  from autobahn_events e
  join newest n on n.road = e.road and n.kind = e.kind and n.at = e.observed_at
  left join lateral (
    select r.raw->>'isBlocked' blocked, r.raw->>'startTimestamp' starts, r.raw->'description' lines, r.raw->>'future' future
    from autobahn_events r
    where e.raw is null and r.ext_id = e.ext_id and r.raw is not null and r.raw_hash = e.raw_hash
      and r.observed_at <= e.observed_at and r.observed_at >= date_trunc('day', e.observed_at, 'UTC')
    order by r.observed_at desc
    limit 1) c on true
  where ((select $8::text)::text) = 'de' or coalesce(e.land_code, contract_junction_land(st_pointonsurface(e.geom::geometry)::geography)) = ((select $8::text)::text)),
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
         a.geom::geometry(Point,4326) location,
         coalesce(case when a.starts ~ '^\d{4}-\d\d-\d\dT\d\d:\d\d' then a.starts::timestamptz end, a.observed_at) valid_from, null::timestamptz valid_to,
         null::int lanes_closed, null::int lanes_total, case when a.delay_s >= 0 then a.delay_s / 60 end delay_min,
         null::int affected_length_m, coalesce(a.title, a.kind) headline,
         (select string_agg(l.line, e'\n' order by l.n)
          from jsonb_array_elements_text(case when jsonb_typeof(a.lines) = 'array' then a.lines end) with ordinality l(line, n)) description,
         'de' text_lang, a.source source_ref, a.ext_id origin_key, null::timestamptz published_at,
         a.observed_at recorded_at, a.observed_at changed_at, null::timestamptz withdrawn_at, 'operator_event' record_class,
         a.subtitle, null::text place_text,
         case a.blocked when 'true' then true when 'false' then false end is_blocked,
         a.abnormal_traffic_type traffic_type, case when a.delay_s >= 0 then a.delay_s end delay_s, null::text confidentiality,
         a.land_code, not (coalesce(a.future, '') = 'true' or coalesce(not autobahn_validity_overlaps(a.lines, ((select $2::timestamptz)::timestamptz)::timestamptz, ((select $2::timestamptz)::timestamptz)::timestamptz), false)) in_force, null::tstzmultirange valid_windows,
         case when not (not (coalesce(a.future, '') = 'true' or coalesce(not autobahn_validity_overlaps(a.lines, ((select $2::timestamptz)::timestamptz)::timestamptz, ((select $2::timestamptz)::timestamptz)::timestamptz), false))) and (select case when ph is not null
                    and pg_input_is_valid(format('20%s-%s-%s %s:%s', ph[3], ph[2], ph[1], ph[4], ph[5]), 'timestamp')
               then format('20%s-%s-%s %s:%s', ph[3], ph[2], ph[1], ph[4], ph[5])::timestamp at time zone 'Europe/Berlin' end
          from regexp_match(
                 case when jsonb_typeof(a.lines) = 'array'
                      then concat_ws(' ', a.lines->>0, a.lines->>1, a.lines->>2, a.lines->>3) end,
                 '(?:gültig:|Beginn:)[[:space:]]*([0-9]{1,2})[.]([0-9]{1,2})[.](?:20)?([0-9]{2})[[:space:]]+(?:(?:um|von)[[:space:]]+)?([0-9]{1,2}):([0-9]{2})') as ph) > ((select $2::timestamptz)::timestamptz)::timestamptz
            then (select case when ph is not null
                    and pg_input_is_valid(format('20%s-%s-%s %s:%s', ph[3], ph[2], ph[1], ph[4], ph[5]), 'timestamp')
               then format('20%s-%s-%s %s:%s', ph[3], ph[2], ph[1], ph[4], ph[5])::timestamp at time zone 'Europe/Berlin' end
          from regexp_match(
                 case when jsonb_typeof(a.lines) = 'array'
                      then concat_ws(' ', a.lines->>0, a.lines->>1, a.lines->>2, a.lines->>3) end,
                 '(?:gültig:|Beginn:)[[:space:]]*([0-9]{1,2})[.]([0-9]{1,2})[.](?:20)?([0-9]{2})[[:space:]]+(?:(?:um|von)[[:space:]]+)?([0-9]{1,2}):([0-9]{2})') as ph) else coalesce(case when a.starts ~ '^\d{4}-\d\d-\d\dT\d\d:\d\d' then a.starts::timestamptz end, a.observed_at) end shown_from,
         case a.kind when 'closure_entry_exit' then 'ramp' when 'closure' then 'carriageway' end closure_scope,
         a.kind note_type, null::text referent_from, null::text referent_to,
         st_x(st_pointonsurface(a.geom::geometry)) note_lon, st_y(st_pointonsurface(a.geom::geometry)) note_lat,
         null::bigint note_ref
  from autobahn a
  union all
  select 'datex:' || e.source_id || ':' || e.publication_id,
         case when (e.source_feed = any((select string_to_array(current_setting('viafrei_api.strategies', true), ','))::text[])
                    and e.event_type = any(array['generalNetworkManagement', 'reroutingManagement', 'reroutingManagementEnhanced'])) then 'recommendation'
              when e.event_type ~* '(maintenance|roadworks|construction)' then 'roadworks'
              when e.event_type ~* '(accident|unfall)' then 'accident'
              when e.event_type ~* 'abnormaltraffic' then case when jsonb_path_exists(e.payload, '$.situationRecord[*] ? (@.abnormalTrafficType[*]."#text" like_regex "^(stationaryTraffic|queuingTraffic|slowTraffic|heavyTraffic)$")') then 'jam' else 'restriction' end
              when e.event_type ~* '(weather|environment)' then 'weather'
              when e.event_type ~* '(closure|sperrung)' then 'closure'
              when e.event_type ~* '(speedmanagement|restriction|reroutingmanagement|carriagewayorlanemanagement|networkmanagement)' then 'restriction'
              when e.event_type ~* '(obstruction|hazard|animal|vehicle|equipment)' then 'hazard'
              else 'other' end,
         case when (e.source_feed = any((select string_to_array(current_setting('viafrei_api.strategies', true), ','))::text[])
                    and e.event_type = any(array['generalNetworkManagement', 'reroutingManagement', 'reroutingManagementEnhanced'])) then 'info'
              when e.event_type ~* '(closure|sperrung)' then 'road_closed'
              when e.event_type ~* '(accident|unfall)' then 'major'
              when e.event_type ~* '(maintenance|roadworks|construction)' then 'lane_closed'
              when e.event_type ~* '(abnormaltraffic|speedmanagement|restriction|reroutingmanagement|carriagewayorlanemanagement|networkmanagement)' then 'minor'
              when e.event_type ~* '(weather|environment|obstruction|hazard|animal|vehicle|equipment)' then 'info'
              else 'other' end,
         e.road_number,
         case when e.road_number ~ '^A ?[0-9]' then 'motorway' when e.road_number ~ '^B ?[0-9]' then 'federal'
              when e.road_number ~ '^(L|S|St) ?[0-9]' then 'state' else 'other' end,
         'unknown', null::text, st_pointonsurface(e.geom)::geometry(Point,4326),
         coalesce(e.overall_start, e.first_seen_at), e.overall_end,
         null::int, null::int, null::int, null::int, coalesce(e.event_type, 'situation'), null::text, 'de',
         e.source_feed, e.publication_id, e.feed_ts, e.first_seen_at, e.updated_at, e.closed_at, 'traffic_message',
         null::text, null::text, null::boolean, null::text, null::int, e.confidentiality, e.land_code, true, e.valid_windows,
         coalesce(case when e.valid_windows is not null and not e.valid_windows @> ((select $2::timestamptz)::timestamptz)::timestamptz
                     then (select min(lower(w.r)) from unnest(e.valid_windows) w(r) where lower(w.r) > ((select $2::timestamptz)::timestamptz)::timestamptz) end,
                coalesce(e.overall_start, e.first_seen_at)), null::text,
         e.event_type, e.referent_from, e.referent_to,
         st_x(st_centroid(e.geom)), st_y(st_centroid(e.geom)), e.id
  from road_events e
  where e.deleted_at is null
    and (((select $8::text)::text) = 'de' or e.land_code = ((select $8::text)::text)))
select b.event_id, b.event_kind, b.severity, b.road_ref, b.road_class, b.direction, b.direction_label, b.location,
       b.valid_from, b.valid_to, b.lanes_closed, b.lanes_total, b.delay_min, b.affected_length_m, b.headline,
       b.description, b.text_lang, b.source_ref, b.origin_key, b.published_at, b.recorded_at, b.changed_at,
       b.withdrawn_at, b.record_class, b.subtitle, b.place_text, b.is_blocked, b.traffic_type, b.delay_s,
       array[b.source_ref] source_refs,
       case when coalesce(b.confidentiality, 'noRestriction') <> 'noRestriction' then 'withhold'
            else coalesce(k.display_class, 'open') end display_class,
       coalesce(k.audience, 'public') audience, b.confidentiality, k.origin_restriction, b.in_force, b.valid_windows, b.shown_from, b.closure_scope,
       b.note_type, b.referent_from, b.referent_to, b.note_lon, b.note_lat, b.note_ref, b.land_code state_code, case when b.land_code is not null then 'bkg_gvisys' end placement_source_ref
from b
LEFT JOIN ( SELECT u.f, k_1.excluded, k_1.audience, k_1.display_class, k_1.origin_restriction
           FROM ( SELECT DISTINCT f FROM unnest(((select $1::text[])::text[])::text[]) f WHERE coalesce(strpos((select coalesce(nullif(current_setting('viafrei_api.family_rulings', true), ''), '{}')::jsonb) ->> f, 'm') > 0, true)) u
           JOIN LATERAL ( SELECT k_2.excluded, k_2.audience, k_2.display_class, k_2.origin_restriction
                 FROM contract_source_rules k_2
                WHERE u.f ~ k_2.pattern
                ORDER BY k_2.priority
               LIMIT 1) k_1 ON true) k ON k.f = b.source_ref
where not coalesce(k.excluded, false)) e
  where e.withdrawn_at is null
  and e.source_ref = any(((select $1::text[])::text[]))
  and e.display_class <> 'withhold' and (e.audience = 'public' or coalesce(current_setting('viafrei_api.own_key', true), 'off') = 'on')
  and (e.valid_from < ((select $14::timestamptz)::timestamptz) or e.valid_from <= ((select $2::timestamptz)::timestamptz)::timestamptz) and (e.valid_to is null or e.valid_to > ((select $13::timestamptz)::timestamptz))
  and (case when ((select $18::bool)::bool)::bool and e.source_ref = any(((select $19::text[])::text[])::text[]) then 'roadworks' else e.event_kind end = any(((select $3::text[])::text[])) or (((select $4::bool)::bool) and not case when ((select $18::bool)::bool)::bool and e.source_ref = any(((select $19::text[])::text[])::text[]) then 'roadworks' else e.event_kind end = any(((select $5::text[])::text[]))))
  and coalesce(array_position(((select $6::text[])::text[])::text[], e.severity), 0) >= ((select $7::int8)::int8) and (((select $16::int4)::int4)::int4 = 0 or (e.valid_to > ((select $2::timestamptz)::timestamptz)::timestamptz
    and e.valid_to < make_timestamptz(2099, 1, 1, 0, 0, 0, 'UTC')
    and e.valid_to >= least(coalesce(e.valid_from, ((select $2::timestamptz)::timestamptz)::timestamptz), ((select $2::timestamptz)::timestamptz)::timestamptz) + make_interval(hours => ((select $16::int4)::int4)::int4))) and (((select $17::int4)::int4)::int4 = 0 or e.valid_from <= ((select $2::timestamptz)::timestamptz)::timestamptz - make_interval(hours => ((select $17::int4)::int4)::int4)) and (not ((select $18::bool)::bool)::bool or (e.shown_from > ((select $2::timestamptz)::timestamptz)::timestamptz and e.shown_from >= ((select $13::timestamptz)::timestamptz)::timestamptz and e.shown_from <= ((select $14::timestamptz)::timestamptz)::timestamptz))
    and (((select $8::text)::text) = 'de' or e.state_code = ((select $8::text)::text))
    and (e.road_class = any(((select $9::text[])::text[])) or (((select $10::bool)::bool) and not e.road_class = any(((select $11::text[])::text[])))))
select s.c1, s.c2, s.c3, s.c4, s.c5, s.c6, s.c7, s.c8, s.c9, s.c10, s.c11, s.c12,
       s.c13, s.c14, s.c15, s.c16, s.c17, coalesce(s.c18, n.note_text),
       s.c19, s.c20, s.c21, s.c22, s.c23, s.c24, s.c25,
       s.c26, n.note_place, s.c27, s.c28, s.c29, s.c30, n.note_jam, n.note_works, n.note_kind, n.note_phase, s.x1, s.x2, s.x3, s.x4, s.x5
from (
  select e.event_id c1, e.source_ref c2, e.event_kind c3, e.severity c4, e.road_ref c5, e.road_class c6,
       e.direction c7, e.direction_label c8, st_y(e.location) c9, st_x(e.location) c10, e.shown_from c11, e.valid_to c12,
       e.lanes_closed c13, e.lanes_total c14, floor(e.delay_s / 60.0 + 0.5)::int c15, e.affected_length_m c16, e.headline c17, e.description c18,
       e.text_lang c19, e.changed_at c20, e.subtitle c21, coalesce(e.is_blocked, false) c22, e.closure_scope c23, e.origin_key c24, e.state_code c25,
       e.note_type c26, e.referent_from c27, e.referent_to c28, e.note_lon c29, e.note_lat c30, e.note_ref c31, null::float8 x1, null::int x2,
       (select jsonb_object_agg(c.source_ref, c.n) from (select source_ref, count(*)::int n from answering group by source_ref) c) x3,
       (select jsonb_object_agg(c.road, c.n) from (select upper(replace(road_ref, ' ', '')) road, count(*)::int n from answering
          where road_ref is not null group by 1) c) x4,
       (select coalesce(jsonb_object_agg(k.road, k.n), '{}') from (
          select upper(replace(e.road_ref, ' ', '')) road, count(*)::int n
          from (with newest as (
  select x.road, x.kind, x.at from (
    select s.road, s.kind, s.observed_at as at, max(s.observed_at) over (partition by s.road) road_at from autobahn_sweeps s
    where s.kind = any(array['warning', 'roadworks', 'closure', 'closure_entry_exit'])
      and upper(replace(s.road, ' ', '')) = any((select coalesce(array_agg(distinct upper(replace(a.road_ref, ' ', ''))), '{}') from answering a where a.road_ref is not null)::text[])) x
  where x.at = x.road_at and x.at > ((select $2::timestamptz)::timestamptz)::timestamptz - interval '30 minutes'),
autobahn as (
  select e.observed_at, e.road, e.kind, e.ext_id, e.title, e.subtitle, e.abnormal_traffic_type, e.delay_s, e.geom, e.source, e.land_code land_code,
         coalesce(e.raw->>'isBlocked', c.blocked) blocked, coalesce(e.raw->>'startTimestamp', c.starts) starts,
         coalesce(e.raw->'description', c.lines) lines, coalesce(e.raw->>'future', c.future) future
  from autobahn_events e
  join newest n on n.road = e.road and n.kind = e.kind and n.at = e.observed_at
  left join lateral (
    select r.raw->>'isBlocked' blocked, r.raw->>'startTimestamp' starts, r.raw->'description' lines, r.raw->>'future' future
    from autobahn_events r
    where e.raw is null and r.ext_id = e.ext_id and r.raw is not null and r.raw_hash = e.raw_hash
      and r.observed_at <= e.observed_at and r.observed_at >= date_trunc('day', e.observed_at, 'UTC')
    order by r.observed_at desc
    limit 1) c on true),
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
         a.geom::geometry(Point,4326) location,
         coalesce(case when a.starts ~ '^\d{4}-\d\d-\d\dT\d\d:\d\d' then a.starts::timestamptz end, a.observed_at) valid_from, null::timestamptz valid_to,
         null::int lanes_closed, null::int lanes_total, case when a.delay_s >= 0 then a.delay_s / 60 end delay_min,
         null::int affected_length_m, coalesce(a.title, a.kind) headline,
         (select string_agg(l.line, e'\n' order by l.n)
          from jsonb_array_elements_text(case when jsonb_typeof(a.lines) = 'array' then a.lines end) with ordinality l(line, n)) description,
         'de' text_lang, a.source source_ref, a.ext_id origin_key, null::timestamptz published_at,
         a.observed_at recorded_at, a.observed_at changed_at, null::timestamptz withdrawn_at, 'operator_event' record_class,
         a.subtitle, null::text place_text,
         case a.blocked when 'true' then true when 'false' then false end is_blocked,
         a.abnormal_traffic_type traffic_type, case when a.delay_s >= 0 then a.delay_s end delay_s, null::text confidentiality,
         a.land_code, not (coalesce(a.future, '') = 'true' or coalesce(not autobahn_validity_overlaps(a.lines, ((select $2::timestamptz)::timestamptz)::timestamptz, ((select $2::timestamptz)::timestamptz)::timestamptz), false)) in_force, null::tstzmultirange valid_windows,
         case when not (not (coalesce(a.future, '') = 'true' or coalesce(not autobahn_validity_overlaps(a.lines, ((select $2::timestamptz)::timestamptz)::timestamptz, ((select $2::timestamptz)::timestamptz)::timestamptz), false))) and (select case when ph is not null
                    and pg_input_is_valid(format('20%s-%s-%s %s:%s', ph[3], ph[2], ph[1], ph[4], ph[5]), 'timestamp')
               then format('20%s-%s-%s %s:%s', ph[3], ph[2], ph[1], ph[4], ph[5])::timestamp at time zone 'Europe/Berlin' end
          from regexp_match(
                 case when jsonb_typeof(a.lines) = 'array'
                      then concat_ws(' ', a.lines->>0, a.lines->>1, a.lines->>2, a.lines->>3) end,
                 '(?:gültig:|Beginn:)[[:space:]]*([0-9]{1,2})[.]([0-9]{1,2})[.](?:20)?([0-9]{2})[[:space:]]+(?:(?:um|von)[[:space:]]+)?([0-9]{1,2}):([0-9]{2})') as ph) > ((select $2::timestamptz)::timestamptz)::timestamptz
            then (select case when ph is not null
                    and pg_input_is_valid(format('20%s-%s-%s %s:%s', ph[3], ph[2], ph[1], ph[4], ph[5]), 'timestamp')
               then format('20%s-%s-%s %s:%s', ph[3], ph[2], ph[1], ph[4], ph[5])::timestamp at time zone 'Europe/Berlin' end
          from regexp_match(
                 case when jsonb_typeof(a.lines) = 'array'
                      then concat_ws(' ', a.lines->>0, a.lines->>1, a.lines->>2, a.lines->>3) end,
                 '(?:gültig:|Beginn:)[[:space:]]*([0-9]{1,2})[.]([0-9]{1,2})[.](?:20)?([0-9]{2})[[:space:]]+(?:(?:um|von)[[:space:]]+)?([0-9]{1,2}):([0-9]{2})') as ph) else coalesce(case when a.starts ~ '^\d{4}-\d\d-\d\dT\d\d:\d\d' then a.starts::timestamptz end, a.observed_at) end shown_from,
         case a.kind when 'closure_entry_exit' then 'ramp' when 'closure' then 'carriageway' end closure_scope,
         a.kind note_type, null::text referent_from, null::text referent_to,
         st_x(st_pointonsurface(a.geom::geometry)) note_lon, st_y(st_pointonsurface(a.geom::geometry)) note_lat,
         null::bigint note_ref
  from autobahn a
  union all
  select 'datex:' || e.source_id || ':' || e.publication_id,
         case when (e.source_feed = any((select string_to_array(current_setting('viafrei_api.strategies', true), ','))::text[])
                    and e.event_type = any(array['generalNetworkManagement', 'reroutingManagement', 'reroutingManagementEnhanced'])) then 'recommendation'
              when e.event_type ~* '(maintenance|roadworks|construction)' then 'roadworks'
              when e.event_type ~* '(accident|unfall)' then 'accident'
              when e.event_type ~* 'abnormaltraffic' then case when jsonb_path_exists(e.payload, '$.situationRecord[*] ? (@.abnormalTrafficType[*]."#text" like_regex "^(stationaryTraffic|queuingTraffic|slowTraffic|heavyTraffic)$")') then 'jam' else 'restriction' end
              when e.event_type ~* '(weather|environment)' then 'weather'
              when e.event_type ~* '(closure|sperrung)' then 'closure'
              when e.event_type ~* '(speedmanagement|restriction|reroutingmanagement|carriagewayorlanemanagement|networkmanagement)' then 'restriction'
              when e.event_type ~* '(obstruction|hazard|animal|vehicle|equipment)' then 'hazard'
              else 'other' end,
         case when (e.source_feed = any((select string_to_array(current_setting('viafrei_api.strategies', true), ','))::text[])
                    and e.event_type = any(array['generalNetworkManagement', 'reroutingManagement', 'reroutingManagementEnhanced'])) then 'info'
              when e.event_type ~* '(closure|sperrung)' then 'road_closed'
              when e.event_type ~* '(accident|unfall)' then 'major'
              when e.event_type ~* '(maintenance|roadworks|construction)' then 'lane_closed'
              when e.event_type ~* '(abnormaltraffic|speedmanagement|restriction|reroutingmanagement|carriagewayorlanemanagement|networkmanagement)' then 'minor'
              when e.event_type ~* '(weather|environment|obstruction|hazard|animal|vehicle|equipment)' then 'info'
              else 'other' end,
         e.road_number,
         case when e.road_number ~ '^A ?[0-9]' then 'motorway' when e.road_number ~ '^B ?[0-9]' then 'federal'
              when e.road_number ~ '^(L|S|St) ?[0-9]' then 'state' else 'other' end,
         'unknown', null::text, st_pointonsurface(e.geom)::geometry(Point,4326),
         coalesce(e.overall_start, e.first_seen_at), e.overall_end,
         null::int, null::int, null::int, null::int, coalesce(e.event_type, 'situation'), null::text, 'de',
         e.source_feed, e.publication_id, e.feed_ts, e.first_seen_at, e.updated_at, e.closed_at, 'traffic_message',
         null::text, null::text, null::boolean, null::text, null::int, e.confidentiality, e.land_code, true, e.valid_windows,
         coalesce(case when e.valid_windows is not null and not e.valid_windows @> ((select $2::timestamptz)::timestamptz)::timestamptz
                     then (select min(lower(w.r)) from unnest(e.valid_windows) w(r) where lower(w.r) > ((select $2::timestamptz)::timestamptz)::timestamptz) end,
                coalesce(e.overall_start, e.first_seen_at)), null::text,
         e.event_type, e.referent_from, e.referent_to,
         st_x(st_centroid(e.geom)), st_y(st_centroid(e.geom)), e.id
  from road_events e
  where e.deleted_at is null and upper(replace(e.road_number, ' ', '')) = any((select coalesce(array_agg(distinct upper(replace(a.road_ref, ' ', ''))), '{}') from answering a where a.road_ref is not null)::text[]))
select b.event_id, b.event_kind, b.severity, b.road_ref, b.road_class, b.direction, b.direction_label, b.location,
       b.valid_from, b.valid_to, b.lanes_closed, b.lanes_total, b.delay_min, b.affected_length_m, b.headline,
       b.description, b.text_lang, b.source_ref, b.origin_key, b.published_at, b.recorded_at, b.changed_at,
       b.withdrawn_at, b.record_class, b.subtitle, b.place_text, b.is_blocked, b.traffic_type, b.delay_s,
       array[b.source_ref] source_refs,
       case when coalesce(b.confidentiality, 'noRestriction') <> 'noRestriction' then 'withhold'
            else coalesce(k.display_class, 'open') end display_class,
       coalesce(k.audience, 'public') audience, b.confidentiality, k.origin_restriction, b.in_force, b.valid_windows, b.shown_from, b.closure_scope,
       b.note_type, b.referent_from, b.referent_to, b.note_lon, b.note_lat, b.note_ref, b.land_code state_code, null::text placement_source_ref
from b
LEFT JOIN ( SELECT u.f, k_1.excluded, k_1.audience, k_1.display_class, k_1.origin_restriction
           FROM ( SELECT DISTINCT f FROM unnest(((select $1::text[])::text[])::text[]) f WHERE coalesce(strpos((select coalesce(nullif(current_setting('viafrei_api.family_rulings', true), ''), '{}')::jsonb) ->> f, 'm') > 0, true)) u
           JOIN LATERAL ( SELECT k_2.excluded, k_2.audience, k_2.display_class, k_2.origin_restriction
                 FROM contract_source_rules k_2
                WHERE u.f ~ k_2.pattern
                ORDER BY k_2.priority
               LIMIT 1) k_1 ON true) k ON k.f = b.source_ref
where not coalesce(k.excluded, false)) e
          where ((select $8::text)::text) <> 'de' and e.withdrawn_at is null
  and e.source_ref = any(((select $1::text[])::text[]))
  and e.display_class <> 'withhold' and (e.audience = 'public' or coalesce(current_setting('viafrei_api.own_key', true), 'off') = 'on')
  and (e.valid_from < ((select $14::timestamptz)::timestamptz) or e.valid_from <= ((select $2::timestamptz)::timestamptz)::timestamptz) and (e.valid_to is null or e.valid_to > ((select $13::timestamptz)::timestamptz))
  and (case when ((select $18::bool)::bool)::bool and e.source_ref = any(((select $19::text[])::text[])::text[]) then 'roadworks' else e.event_kind end = any(((select $3::text[])::text[])) or (((select $4::bool)::bool) and not case when ((select $18::bool)::bool)::bool and e.source_ref = any(((select $19::text[])::text[])::text[]) then 'roadworks' else e.event_kind end = any(((select $5::text[])::text[]))))
  and coalesce(array_position(((select $6::text[])::text[])::text[], e.severity), 0) >= ((select $7::int8)::int8) and (((select $16::int4)::int4)::int4 = 0 or (e.valid_to > ((select $2::timestamptz)::timestamptz)::timestamptz
    and e.valid_to < make_timestamptz(2099, 1, 1, 0, 0, 0, 'UTC')
    and e.valid_to >= least(coalesce(e.valid_from, ((select $2::timestamptz)::timestamptz)::timestamptz), ((select $2::timestamptz)::timestamptz)::timestamptz) + make_interval(hours => ((select $16::int4)::int4)::int4))) and (((select $17::int4)::int4)::int4 = 0 or e.valid_from <= ((select $2::timestamptz)::timestamptz)::timestamptz - make_interval(hours => ((select $17::int4)::int4)::int4)) and (not ((select $18::bool)::bool)::bool or (e.shown_from > ((select $2::timestamptz)::timestamptz)::timestamptz and e.shown_from >= ((select $13::timestamptz)::timestamptz)::timestamptz and e.shown_from <= ((select $14::timestamptz)::timestamptz)::timestamptz))
            and e.road_ref is not null and upper(replace(e.road_ref, ' ', '')) = any((select coalesce(array_agg(distinct upper(replace(a.road_ref, ' ', ''))), '{}') from answering a where a.road_ref is not null)::text[])
            and (e.road_class = any(((select $9::text[])::text[])) or (((select $10::bool)::bool) and not e.road_class = any(((select $11::text[])::text[]))))
          group by 1) k) x5, row_number() over (order by coalesce(array_position(((select $6::text[])::text[])::text[], e.severity), 0) desc, e.road_ref, e.event_id) rn
  from answering e
  order by coalesce(array_position(((select $6::text[])::text[])::text[], e.severity), 0) desc, e.road_ref, e.event_id
  limit ((select $12::int8)::int8) offset ((select $15::int8)::int8)) s
left join lateral (select coalesce(nullif(w.name, w.kind) || coalesce(e'\n' || w.kind, ''), w.words,
           jsonb_path_query_first(d.p, '$.situationRecord.generalPublicComment ? (!exists(@.commentType) || @.commentType."#text" == "description").comment.values.value."#text"') #>> '{}') note_text, coalesce(
           jsonb_path_query_first(d.p, '$.headerInformation.headerInformationExtension.EventName."#text"') #>> '{}',
           jsonb_path_query_first(d.p, '$.situationRecord.generalPublicComment ? (@.commentType."#text" == "locationDescriptor").comment.values.value."#text"') #>> '{}',
           jsonb_path_query_first(d.p, '$.situationRecord.groupOfLocations.**.roadName.values.value."#text"') #>> '{}') note_place,
         case when e.event_type = 'abnormalTraffic' then (
    jsonb_path_exists(d.p, '$.situationRecord[*] ? (@.abnormalTrafficType[*]."#text" like_regex "^(stationaryTraffic|queuingTraffic|slowTraffic|heavyTraffic)$" && @.validity[*].validityStatus[*]."#text" == "active")')
    and not (coalesce(jsonb_path_query_first(d.p, '$.situationRecord.generalPublicComment ? (!exists(@.commentType) || @.commentType."#text" == "description").comment.values.value."#text"') #>> '{}', '') ~* '(besteht nicht mehr|beseitigt|geräumt|wieder (frei|offen|in Betrieb|in Kraft|befahrbar|verfügbar|planmäßig)|normalisiert|aufgehoben|beendet|nicht mehr zu rechnen|kein Zeitverlust mehr|keine Verkehrsbehinderung mehr|störungsfreier Verkehr|gebessert|verbessert|repariert)' and coalesce(jsonb_path_query_first(d.p, '$.situationRecord.generalPublicComment ? (!exists(@.commentType) || @.commentType."#text" == "description").comment.values.value."#text"') #>> '{}', '') !~* '(stau|stockend|zähfließend|dichter verkehr)')
    and coalesce(
      (select case when x.vt is not null and pg_input_is_valid(x.vt, 'timestamptz') then x.vt::timestamptz end
         from (select jsonb_path_query_first(d.p, '$.situationVersionTime."#text"') #>> '{}' as vt) x),
      e.first_seen_at) >= ((select $2::timestamptz)::timestamptz)::timestamptz - make_interval(secs => 21600)) end note_jam,
         case when e.event_type = 'abnormalTraffic' then coalesce(jsonb_path_query_first(d.p, '$.situationRecord.generalPublicComment ? (!exists(@.commentType) || @.commentType."#text" == "description").comment.values.value."#text"') #>> '{}', '') ~* '(baustelle|bauarbeiten|arbeitsstelle|sanierung|instandsetzung|baumaßnahme|baumassnahme)' end note_works,
         case when w.name <> w.kind then w.kind end note_kind,
         case when coalesce(w.name, w.words) is not null then case when w.phased and coalesce(w.f, w.u) is not null and (w.f is distinct from e.overall_start or w.u is distinct from e.overall_end) then jsonb_build_object(
           'from', case when isfinite(w.f) then w.f end, 'until', case when isfinite(w.u) then w.u end,
           'state', case when w.f > ((select $2::timestamptz)::timestamptz)::timestamptz then 'not_begun' when w.u <= ((select $2::timestamptz)::timestamptz)::timestamptz then 'ended' else 'in_force' end) end end note_phase
  from road_events e
  cross join lateral (select e.payload #> '{}' as p offset 0) d
  left join lateral (select case when r.named then r.name end as name, case when r.named then r.kind end as kind, r.words, c.rec, c.f, c.u, c.phased
    from (
      select x.rec, x.n, t.f, t.u, coalesce(t.turn, 3) as turn, min(coalesce(t.turn, 3)) over () as first_turn,
             min(t.f) over () <> max(t.f) over () or min(t.u) over () <> max(t.u) over ()
               or count(t.f) over () not in (0, count(*) over ()) or count(t.u) over () not in (0, count(*) over ()) as phased
        from (select d.p #> '{situationRecord}' as l offset 0) d
       cross join lateral jsonb_array_elements(case when jsonb_typeof(d.l) = 'array' then d.l end) with ordinality as x(rec, n)
        left join (
          select s.n, s.f, s.u, case when s.f > ((select $2::timestamptz)::timestamptz)::timestamptz then 1 when s.u <= ((select $2::timestamptz)::timestamptz)::timestamptz then 2 else 0 end as turn
            from (select v.n, case when pg_input_is_valid(v.ps, 'timestamptz') then v.ps::timestamptz end as f, case when pg_input_is_valid(v.pe, 'timestamptz') then v.pe::timestamptz end as u
                    from jsonb_to_recordset(case when jsonb_typeof(e.entry_records) = 'array' then e.entry_records end) as v(n int, ps text, pe text)) s) t on t.n = x.n) c
    cross join lateral (
      select w.name, w.kind, w.words, coalesce(w.name ~ '[[:alpha:]]{4}', false) as named
        from (select jsonb_path_query_first(c.rec, '$.generalPublicComment[*] ? (@.commentExtension[0].commentExtended[0].commentType2[0]."#text" == "roadworksName").comment[0].values[0].value[0]."#text"') #>> '{}' as name,
                     jsonb_path_query_first(c.rec, '$.generalPublicComment ? (@.commentExtension.commentExtended.commentType2."#text" == "roadworksType").comment.values.value."#text"') #>> '{}' as kind,
                     jsonb_path_query_first(c.rec, '$.generalPublicComment ? (!exists(@.commentType) || @.commentType."#text" == "description").comment.values.value."#text"') #>> '{}' as words offset 0) w) r
   where c.turn = c.first_turn
   order by (r.named or r.words is not null) desc,
            case when c.turn = 1 then c.f end, case when c.turn = 2 then c.u end desc, case when c.turn = 3 then c.n end,
            c.f desc nulls last, c.u nulls last,
            r.named desc, r.name collate "C", r.kind collate "C", r.words collate "C"
   limit 1) w on true
  where e.id = s.c31) n on true
order by s.rn
