select q.ref, q.lcd, jsonb_agg(distinct jsonb_build_object('r', e.record_class, 'k', e.event_kind, 'h', e.headline,
                                         's', e.subtitle, 't', e.description, 'p', e.place_text,
                                         'b', coalesce(e.is_blocked, false), 'y', e.traffic_type,
                                         'ds', e.delay_s, 'd', floor(e.delay_s / 60.0 + 0.5)::int)) filter (where e.valid_from <= ((select $2::timestamptz)::timestamptz) and e.in_force
                                         and (e.valid_windows is null or e.valid_windows @> ((select $2::timestamptz)::timestamptz)::timestamptz))
from (with newest as (
  select x.road, x.kind, x.at from (
    select s.road, s.kind, s.observed_at as at, max(s.observed_at) over (partition by s.road) road_at from autobahn_sweeps s
    where s.kind = any(array['warning', 'roadworks', 'closure', 'closure_entry_exit'])
      and upper(replace(s.road, ' ', '')) = any(((select $3::text[])::text[])::text[])) x
  where x.at = x.road_at and x.at > ((select $2::timestamptz)::timestamptz)::timestamptz - interval '30 minutes'),
autobahn as (
  select e.observed_at, e.road, e.kind, e.ext_id, e.title, e.subtitle, e.abnormal_traffic_type, e.delay_s, e.geom, e.source, e.land_code land_code,
         coalesce(e.raw->>'isBlocked', c.blocked) blocked, coalesce(e.raw->>'startTimestamp', c.starts) starts,
         coalesce(e.raw->'description', c.lines) lines, coalesce(e.raw->>'future', c.future) future
  from autobahn_events e
  join newest n on n.road = e.road and n.kind = e.kind and n.at = e.observed_at
   and st_dwithin((select st_collect(nj.geom::geometry)::geography from tmc_locations nj
                     where nj.cid = 58 and nj.tabcd = 1 and nj.lcd = any(((select $4::int4[])::int4[])::int4[])),
                    st_pointonsurface(e.geom::geometry)::geometry(Point,4326)::geography, 1.01 * ((select $5::float8)::float8)::float8)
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
  where e.deleted_at is null and upper(replace(e.road_number, ' ', '')) = any(((select $3::text[])::text[])::text[])
    and st_dwithin((select st_collect(nj.geom::geometry)::geography from tmc_locations nj
                     where nj.cid = 58 and nj.tabcd = 1 and nj.lcd = any(((select $4::int4[])::int4[])::int4[])),
                    st_pointonsurface(e.geom)::geometry(Point,4326)::geography, 1.01 * ((select $5::float8)::float8)::float8))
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
join (select q.ref, q.lcd, j.geom from unnest(((select $3::text[])::text[])::text[], ((select $4::int4[])::int4[])::int4[]) q(ref, lcd)
      join tmc_locations j on j.cid = 58 and j.tabcd = 1 and j.lcd = q.lcd offset 0) q on q.ref = upper(replace(e.road_ref, ' ', ''))
where e.withdrawn_at is null
  and e.source_ref = any(((select $1::text[])::text[])::text[])
  and e.display_class <> 'withhold' and (e.audience = 'public' or coalesce(current_setting('viafrei_api.own_key', true), 'off') = 'on')
  and (e.valid_to is null or e.valid_to > ((select $2::timestamptz)::timestamptz)::timestamptz)
  and e.location is not null
  and e.valid_from <= ((select $2::timestamptz)::timestamptz) and e.in_force and (e.valid_windows is null or e.valid_windows @> ((select $2::timestamptz)::timestamptz)::timestamptz)
  and st_dwithin(q.geom, e.location::geography, ((select $5::float8)::float8)::float8)
  and q.lcd = (select t.lcd from tmc_locations t
   where t.cid = 58 and t.tabcd = 1 and t.tcd = 1 and t.road_number ~ '^A[1-9][0-9]{0,2}$'
  and t.geom is not null and t.name is not null and t.road_number = q.ref
     and st_dwithin(t.geom, e.location::geography, ((select $5::float8)::float8)::float8)
   order by t.geom <-> e.location::geography limit 1)
group by 1, 2
