with near as (
  select array_position((select $3::text[]), w.kind) as ord, w.source_feed, w.feature_id, w.variant, w.name, w.props, w.geom
    from road_context_features w
   where w.closed_at is null and w.answerable
     and w.source_feed = any((select coalesce(array_agg(c.feed_key), '{}') from feed_checks c
                               where c.feed_key = any((select coalesce(array_agg(x.f), '{}') f from unnest((select $11::text[])) x(f) where coalesce((select not coalesce(k.excluded, false) and coalesce(k.display_class, 'open') <> 'withhold'
      and (coalesce(k.audience, 'public') = 'public' or coalesce(current_setting('viafrei_api.own_key', true), 'off') = 'on')
    from contract_source_rules k where x.f ~ k.pattern order by k.priority limit 1), true)
   and not exists (select from public.source_facts o where o.source_id = x.f and not coalesce(o.facts @>
       '{"display": {"shown": true, "audience": "public", "class": null, "terms_gate": null, "hold_reason": null, "origin_restriction": null},
         "licence": {"use_classes": ["consumer", "non_commercial", "commercial"], "consumer_answers_only": false, "no_redistribution": false}}', false)))::text[])
                                 and (c.checked_at > (select $6::timestamptz) - make_interval(secs => 3 * coalesce(c.cadence_s, 86400)) or (c.paused and c.checked_at is not null)))::text[])
     and w.geom && (select st_expand(st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326), (select max(r) from unnest((select $4::float8[])) r) / 111320.0 / greatest(cos(radians((select $2::float8))), 0.2)))
     and w.geom && ((select array_agg(st_expand(st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326), b.r / 111320.0 / greatest(cos(radians((select $2::float8))), 0.2)) order by b.ord) from unnest((select $4::float8[])) with ordinality b(r, ord)))[array_position((select $3::text[]), w.kind)]
     and (w.props->>'valid_from' is null or w.props->>'valid_from' <= to_char((select $6::timestamptz) at time zone 'Europe/Berlin', 'YYYY-MM-DD'))
     and (w.props->>'valid_to' is null or w.props->>'valid_to' >= to_char((select $6::timestamptz) at time zone 'Europe/Berlin', 'YYYY-MM-DD'))
         and ((select $12::text) = '' or exists (select from regexp_split_to_table(w.name, '[/,(]| - ') part where regexp_replace(regexp_replace(regexp_replace(normalize(replace(lower(part), 'ß', 'ss'), NFD), '[\u0300-\u036f]', '', 'g'), 'str(?![[:alnum:]])', 'strasse', 'g'), '[^[:alnum:]]', '', 'g') = (select $12::text)))
  offset 0
),
measured as (
  select r.ord, r.source_feed, r.feature_id, r.variant, r.name, r.props, r.geom, ((select $4::float8[]))[r.ord] as radius_m, st_distance(r.geom::geography, (select st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)::geography)) as distance_m
    from near r
  offset 0
),
m as materialized (
  select r.ord, r.source_feed, r.feature_id, r.variant, r.distance_m,
         case when ((select $8::boolean[]))[r.ord] then r.name end as name, case when ((select $8::boolean[]))[r.ord] then r.props->>'valid_to' end as valid_to,
         case when ((select $9::boolean[]))[r.ord]
              then (select count(*)::int from st_dump(r.geom) d where st_dwithin(d.geom::geography, st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)::geography, r.radius_m))
              else 1 end as parts_in,
         r.props->>((select $10::text[]))[r.ord] = 'true' as flagged
    from measured r
   where case when r.distance_m < 0.99 * r.radius_m then true when r.distance_m > 1.01 * r.radius_m then false
              else st_dwithin(r.geom::geography, st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)::geography, r.radius_m) end
),
t as materialized (
  select m.ord, m.variant, sum(m.parts_in)::int as n, (count(*) filter (where m.flagged))::int as flagged from m group by m.ord, m.variant
)
select k.kind, x.source_feed, x.feature_id, x.variant, w.name, w.ref, w.detail_text, w.props,
       st_y(w.at) as lat, st_x(w.at) as lon, x.distance_m, w.last_seen_at,
       (select sum(t.n)::int from t where t.ord = k.ord) as total,
       (select jsonb_object_agg(t.variant, t.n) filter (where t.variant is not null) from t where t.ord = k.ord) as variants, x.parts_in,
       case when k.flag is null then null else (select sum(t.flagged)::int from t where t.ord = k.ord) end as flagged,
       w.provider_updated_at, (select greatest(w.last_seen_at, c.checked_at) from feed_checks c where c.feed_key = x.source_feed) as read_at, x.named, x.named_variants
  from unnest((select $3::text[]), (select $5::int[]), (select $7::text[]), (select $8::boolean[]), (select $10::text[]))
       with ordinality as k(kind, lim, prefer, one_per_name, flag, ord)
  cross join lateral (
    with d as (
      select distinct on (m.name) m.source_feed, m.feature_id, m.variant, m.distance_m, m.parts_in
        from m
       where m.ord = k.ord and k.one_per_name
       order by m.name, (m.variant is not distinct from k.prefer) desc, m.distance_m, m.valid_to desc nulls first, m.source_feed, m.feature_id
    )
    select l.source_feed, l.feature_id, l.variant, l.distance_m, l.parts_in,
           case when k.one_per_name then (select count(*)::int from d) else 0 end as named,
           (select jsonb_object_agg(v.variant, v.n) from (select d.variant, count(*)::int as n from d where d.variant is not null group by d.variant) v) as named_variants
      from (select n.source_feed, n.feature_id, n.variant, n.distance_m, n.parts_in
              from (select d.source_feed, d.feature_id, d.variant, d.distance_m, d.parts_in from d
                    union all
                    select m.source_feed, m.feature_id, m.variant, m.distance_m, m.parts_in from m where m.ord = k.ord and not k.one_per_name) n
             order by (n.variant is not distinct from k.prefer) desc, n.distance_m, n.source_feed, n.feature_id
             limit k.lim) l
  ) x
  cross join lateral (
    select w.name, w.ref, w.detail_text, w.props, w.last_seen_at, w.provider_updated_at, st_closestpoint(w.geom, st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)) as at
      from road_context_features w
     where w.source_feed = x.source_feed and w.feature_id = x.feature_id
    offset 0
  ) w
 order by k.ord, (x.variant is not distinct from k.prefer) desc, x.distance_m, x.source_feed, x.feature_id
