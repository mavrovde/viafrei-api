//go:build integration

package store

// The platform's lorry place statements, verbatim but for their comments, frozen (LORRY_PLACE over
// each network, LORRY_LONG_NEAR), the read-dates view written as its
// definition, less its degraded-run branch: api_reader holds no grant on
// the view nor on feed_runs.items_changed, which that branch reads.
//
//nolint:misspell // materialized is the SQL keyword
func init() {
	legacyReads["api_lorry_place_sevas"] = `
  select exists (
           select 1 from lorry_sevas_live r
            where ST_DWithin(r.geom, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography, $5::float8)
              and r.source_feed = any($6::text[])
         ) as covered,
         l.listing->'kinds' as kinds,
         l.listing->'groups' as groups,
         l.listing->'restrictions' as restrictions,
         coalesce((
           select jsonb_agg(jsonb_build_object('source_feed', p.source_feed, 'category', p.category, 'segments', p.segments, 'route_count', p.route_count, 'nearest_m', p.nearest_m, 'streets', coalesce(to_jsonb(p.streets), '[]'::jsonb)) order by p.nearest_m)
             from (
               select r.source_feed, r.layer as category, count(*)::int as segments, count(distinct r.group_id)::int as route_count,
                      min(r.m)::float8 as nearest_m, (array_agg(r.street order by r.m, r.street) filter (where r.street is not null))[1:12] as streets
                 from (select r.*, ST_Distance(r.geom, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography) as m from lorry_sevas_live r
                  where r.layer = 'priority_route' and r.source_feed = any($6::text[]) and r.geom && _ST_Expand(ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography, $3::float8)
                 offset 0) r
                where (r.m <= 0.99 * $3::float8 or (r.m <= 1.01 * $3::float8 and ST_DWithin(r.geom, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography, $3::float8)))
                group by r.source_feed, r.layer
             ) p
         ), '[]'::jsonb) as priority,
         '[]'::jsonb as zones,
         null::text[] as covered_feeds,
         coalesce((select jsonb_agg(jsonb_build_object('source_feed', h.source_feed, 'read_at', h.read_at) order by h.source_feed) from (select feed_key as source_feed, max(finished_at) as read_at from feed_runs f where feed_key = any(array['lorry_bast_langlkw', 'lorry_hh_langlkw', 'lorry_sevas_nrw', 'lorry_ivm_vorrangnetz', 'lorry_ivm_beschilderung', 'lorry_hb_durchfahrtshoehen', 'lorry_hb_fuehrungshoehen', 'lorry_koeln_verbindungen', 'lorry_koeln_beschraenkungen', 'lorry_dresden_verbotszonen', 'lorry_dresden_vorrangrouten', 'lorry_hh_gst_netz']) and status = any(array['ok', 'unchanged']) and finished_at is not null group by feed_key) h where h.source_feed = any($6::text[])), '[]'::jsonb) as reads
    from (select (
           with y as materialized (
             select coalesce('g:' || r.group_id, r.id::text) as feature, r.id, r.source_feed,
                    r.kind, r.sign, r.value::float8 as value, r.unit, null::text as published_text, r.exceptions, r.times, r.days, r.street, r.municipality, null::text as direction,
                    nullif(btrim(r.street), '') is not null as named, case r.kind when 'hgv_ban' then 2 when 'max_weight' then 1 when 'max_axle_load' then 1 when 'max_width' then 3 when 'max_height' then 0 when 'max_length' then 3 when 'hazmat_ban' then 3 when 'water_hazard_ban' then 3 when 'other' then 3 end as ord,
                    r.geom, r.m::float8 as distance_m
               from (select r.*, ST_Distance(r.geom, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography) as m from lorry_sevas_live r
                  where r.layer = 'restriction' and r.kind = any(array['hgv_ban', 'max_weight', 'max_axle_load', 'max_width', 'max_height', 'max_length', 'hazmat_ban', 'water_hazard_ban', 'other']::text[]) and r.source_feed = any($6::text[]) and r.geom && _ST_Expand(ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography, $3::float8)
                 offset 0) r
              where (r.m <= 0.99 * $3::float8 or (r.m <= 1.01 * $3::float8 and ST_DWithin(r.geom, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography, $3::float8)))
           ),
           f as (select y.feature, array_agg(distinct y.source_feed order by y.source_feed) as source_feeds, bool_or(y.named) as named from y group by y.feature),
           d as materialized (
             select distinct on (y.feature) y.* from y
              order by y.feature, y.named desc, y.distance_m, y.source_feed, y.id
           ),
           z as materialized (
             select n.* from unnest(array[0, 1, 2, 3]) o(ord)
             cross join lateral (
               select d.* from d where d.ord = o.ord and d.named
                order by (d.value is null) desc, d.value, d.distance_m, d.id
                limit $4::int
             ) n
           ),
           gs as (
             select d.ord, array_agg(distinct s.feed order by s.feed) as carried
               from d join f on f.feature = d.feature cross join lateral unnest(f.source_feeds) s(feed)
              group by d.ord
           )
           select jsonb_build_object(
             'kinds', coalesce((
               select jsonb_agg(jsonb_build_object('kind', k.kind, 'n', k.n, 'nearest_m', k.nearest_m) order by k.n desc, k.kind)
                 from (select y.kind, count(distinct y.feature)::int as n, min(y.distance_m) as nearest_m from y group by y.kind) k
             ), '[]'::jsonb),
             'groups', coalesce((
               select jsonb_agg(jsonb_build_object('group', g.grp, 'n', g.n, 'unnamed', g.unnamed, 'source_feeds', to_jsonb(gs.carried)) order by g.ord)
                 from (
                   select d.ord, (array['height', 'weight', 'ban', 'other']::text[])[1 + d.ord] as grp, count(*)::int as n, (count(*) filter (where not d.named))::int as unnamed
                     from d group by d.ord
                 ) g join gs on gs.ord = g.ord
             ), '[]'::jsonb),
             'restrictions', coalesce((
               select jsonb_agg(to_jsonb(x) - 'ord' order by x.ord, (x.value is null) desc, x.value, x.distance_m, x.id)
                 from (
                   select z.id, z.source_feed, f.source_feeds, z.kind, (array['height', 'weight', 'ban', 'other']::text[])[1 + z.ord] as "group", z.sign, z.value, z.unit, z.published_text, z.exceptions, z.times, z.days,
                          z.street, z.municipality, z.direction,
                          st_y(ST_ClosestPoint(z.geom::geometry, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography::geometry)) as lat,
                          st_x(ST_ClosestPoint(z.geom::geometry, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography::geometry)) as lon,
                          z.distance_m, z.ord
                     from z join f on f.feature = z.feature
                 ) x
             ), '[]'::jsonb)
           )
         ) as listing offset 0) l`
	legacyReads["api_lorry_place_ivm"] = `
  select exists (
           select 1 from lorry_ivm_live r
            where ST_DWithin(r.geom, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography, $5::float8)
              and r.source_feed = any($6::text[])
         ) as covered,
         l.listing->'kinds' as kinds,
         l.listing->'groups' as groups,
         l.listing->'restrictions' as restrictions,
         coalesce((
           select jsonb_agg(jsonb_build_object('source_feed', p.source_feed, 'category', p.category, 'segments', p.segments, 'route_count', p.route_count, 'nearest_m', p.nearest_m) order by p.nearest_m)
             from (
               select r.source_feed, r.category as category, count(*)::int as segments, count(distinct r.id::text)::int as route_count,
                      min(r.m)::float8 as nearest_m
                 from (select r.*, ST_Distance(r.geom, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography) as m from lorry_ivm_live r
                  where r.layer = 'priority_route' and r.source_feed = any($6::text[]) and ST_DWithin(r.geom, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography, $3::float8)) r
                where true
                group by r.source_feed, r.category
             ) p
         ), '[]'::jsonb) as priority,
         '[]'::jsonb as zones,
         null::text[] as covered_feeds,
         coalesce((select jsonb_agg(jsonb_build_object('source_feed', h.source_feed, 'read_at', h.read_at) order by h.source_feed) from (select feed_key as source_feed, max(finished_at) as read_at from feed_runs f where feed_key = any(array['lorry_bast_langlkw', 'lorry_hh_langlkw', 'lorry_sevas_nrw', 'lorry_ivm_vorrangnetz', 'lorry_ivm_beschilderung', 'lorry_hb_durchfahrtshoehen', 'lorry_hb_fuehrungshoehen', 'lorry_koeln_verbindungen', 'lorry_koeln_beschraenkungen', 'lorry_dresden_verbotszonen', 'lorry_dresden_vorrangrouten', 'lorry_hh_gst_netz']) and status = any(array['ok', 'unchanged']) and finished_at is not null group by feed_key) h where h.source_feed = any($6::text[])), '[]'::jsonb) as reads
    from (select (
           with y as materialized (
             select r.id::text as feature, r.id, r.source_feed,
                    r.kind, r.sign, r.value::float8 as value, r.unit, null::text as published_text, r.exceptions, r.times, r.days, null::text as street, null::text as municipality, null::text as direction,
                    false as named, case r.kind when 'hgv_ban' then 2 when 'max_weight' then 1 when 'max_axle_load' then 1 when 'max_width' then 3 when 'max_height' then 0 when 'max_length' then 3 when 'hazmat_ban' then 3 when 'water_hazard_ban' then 3 when 'other' then 3 end as ord,
                    r.geom, r.m::float8 as distance_m
               from (select r.*, ST_Distance(r.geom, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography) as m from lorry_ivm_live r
                  where r.layer = 'restriction' and r.kind = any(array['hgv_ban', 'max_weight', 'max_axle_load', 'max_width', 'max_height', 'max_length', 'hazmat_ban', 'water_hazard_ban', 'other']::text[]) and r.source_feed = any($6::text[]) and ST_DWithin(r.geom, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography, $3::float8)) r
              where true
           ),
           f as (select y.feature, array_agg(distinct y.source_feed order by y.source_feed) as source_feeds, bool_or(y.named) as named from y group by y.feature),
           d as materialized (
             select distinct on (y.feature) y.* from y
              order by y.feature, y.named desc, y.distance_m, y.source_feed, y.id
           ),
           z as materialized (
             select n.* from unnest(array[0, 1, 2, 3]) o(ord)
             cross join lateral (
               select d.* from d where d.ord = o.ord and d.named
                order by (d.value is null) desc, d.value, d.distance_m, d.id
                limit $4::int
             ) n
           ),
           gs as (
             select d.ord, array_agg(distinct s.feed order by s.feed) as carried
               from d join f on f.feature = d.feature cross join lateral unnest(f.source_feeds) s(feed)
              group by d.ord
           )
           select jsonb_build_object(
             'kinds', coalesce((
               select jsonb_agg(jsonb_build_object('kind', k.kind, 'n', k.n, 'nearest_m', k.nearest_m) order by k.n desc, k.kind)
                 from (select y.kind, count(distinct y.feature)::int as n, min(y.distance_m) as nearest_m from y group by y.kind) k
             ), '[]'::jsonb),
             'groups', coalesce((
               select jsonb_agg(jsonb_build_object('group', g.grp, 'n', g.n, 'unnamed', g.unnamed, 'source_feeds', to_jsonb(gs.carried)) order by g.ord)
                 from (
                   select d.ord, (array['height', 'weight', 'ban', 'other']::text[])[1 + d.ord] as grp, count(*)::int as n, (count(*) filter (where not d.named))::int as unnamed
                     from d group by d.ord
                 ) g join gs on gs.ord = g.ord
             ), '[]'::jsonb),
             'restrictions', coalesce((
               select jsonb_agg(to_jsonb(x) - 'ord' order by x.ord, (x.value is null) desc, x.value, x.distance_m, x.id)
                 from (
                   select z.id, z.source_feed, f.source_feeds, z.kind, (array['height', 'weight', 'ban', 'other']::text[])[1 + z.ord] as "group", z.sign, z.value, z.unit, z.published_text, z.exceptions, z.times, z.days,
                          z.street, z.municipality, z.direction,
                          st_y(ST_ClosestPoint(z.geom::geometry, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography::geometry)) as lat,
                          st_x(ST_ClosestPoint(z.geom::geometry, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography::geometry)) as lon,
                          z.distance_m, z.ord
                     from z join f on f.feature = z.feature
                 ) x
             ), '[]'::jsonb)
           )
         ) as listing offset 0) l`
	legacyReads["api_lorry_place_hb"] = `
  select exists (
           select 1 from lorry_hb_live r
            where ST_DWithin(r.geom, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography, $5::float8)
              and r.source_feed = any($6::text[])
         ) as covered,
         l.listing->'kinds' as kinds,
         l.listing->'groups' as groups,
         l.listing->'restrictions' as restrictions,
         coalesce((
           select jsonb_agg(jsonb_build_object('source_feed', p.source_feed, 'category', p.category, 'segments', p.segments, 'route_count', p.route_count, 'nearest_m', p.nearest_m) order by p.nearest_m)
             from (
               select r.source_feed, r.layer as category, count(*)::int as segments, count(distinct r.id::text)::int as route_count,
                      min(r.m)::float8 as nearest_m
                 from (select r.*, ST_Distance(r.geom, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography) as m from lorry_hb_live r
                  where r.layer = 'priority_route' and r.source_feed = any($6::text[]) and ST_DWithin(r.geom, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography, $3::float8)) r
                where true
                group by r.source_feed, r.layer
             ) p
         ), '[]'::jsonb) as priority,
         '[]'::jsonb as zones,
         null::text[] as covered_feeds,
         coalesce((select jsonb_agg(jsonb_build_object('source_feed', h.source_feed, 'read_at', h.read_at) order by h.source_feed) from (select feed_key as source_feed, max(finished_at) as read_at from feed_runs f where feed_key = any(array['lorry_bast_langlkw', 'lorry_hh_langlkw', 'lorry_sevas_nrw', 'lorry_ivm_vorrangnetz', 'lorry_ivm_beschilderung', 'lorry_hb_durchfahrtshoehen', 'lorry_hb_fuehrungshoehen', 'lorry_koeln_verbindungen', 'lorry_koeln_beschraenkungen', 'lorry_dresden_verbotszonen', 'lorry_dresden_vorrangrouten', 'lorry_hh_gst_netz']) and status = any(array['ok', 'unchanged']) and finished_at is not null group by feed_key) h where h.source_feed = any($6::text[])), '[]'::jsonb) as reads
    from (select (
           with y as materialized (
             select coalesce(r.publisher_id, r.id::text) as feature, r.id, r.source_feed,
                    r.kind, r.sign, r.value::float8 as value, r.unit, r.published_text, r.exceptions, r.times, r.days, null::text as street, null::text as municipality, null::text as direction,
                    nullif(btrim(r.published_text), '') is not null as named, case r.kind when 'hgv_ban' then 2 when 'max_weight' then 1 when 'max_axle_load' then 1 when 'max_width' then 3 when 'max_height' then 0 when 'max_length' then 3 when 'hazmat_ban' then 3 when 'water_hazard_ban' then 3 when 'other' then 3 end as ord,
                    r.geom, r.m::float8 as distance_m
               from (select r.*, ST_Distance(r.geom, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography) as m from lorry_hb_live r
                  where r.layer = 'restriction' and r.kind = any(array['hgv_ban', 'max_weight', 'max_axle_load', 'max_width', 'max_height', 'max_length', 'hazmat_ban', 'water_hazard_ban', 'other']::text[]) and r.source_feed = any($6::text[]) and ST_DWithin(r.geom, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography, $3::float8)) r
              where true
           ),
           f as (select y.feature, array_agg(distinct y.source_feed order by y.source_feed) as source_feeds, bool_or(y.named) as named from y group by y.feature),
           d as materialized (
             select distinct on (y.feature) y.* from y
              order by y.feature, y.named desc, y.distance_m, y.source_feed, y.id
           ),
           z as materialized (
             select n.* from unnest(array[0, 1, 2, 3]) o(ord)
             cross join lateral (
               select d.* from d where d.ord = o.ord and d.named
                order by (d.value is null) desc, d.value, d.distance_m, d.id
                limit $4::int
             ) n
           ),
           gs as (
             select d.ord, array_agg(distinct s.feed order by s.feed) as carried
               from d join f on f.feature = d.feature cross join lateral unnest(f.source_feeds) s(feed)
              group by d.ord
           )
           select jsonb_build_object(
             'kinds', coalesce((
               select jsonb_agg(jsonb_build_object('kind', k.kind, 'n', k.n, 'nearest_m', k.nearest_m) order by k.n desc, k.kind)
                 from (select y.kind, count(distinct y.feature)::int as n, min(y.distance_m) as nearest_m from y group by y.kind) k
             ), '[]'::jsonb),
             'groups', coalesce((
               select jsonb_agg(jsonb_build_object('group', g.grp, 'n', g.n, 'unnamed', g.unnamed, 'source_feeds', to_jsonb(gs.carried)) order by g.ord)
                 from (
                   select d.ord, (array['height', 'weight', 'ban', 'other']::text[])[1 + d.ord] as grp, count(*)::int as n, (count(*) filter (where not d.named))::int as unnamed
                     from d group by d.ord
                 ) g join gs on gs.ord = g.ord
             ), '[]'::jsonb),
             'restrictions', coalesce((
               select jsonb_agg(to_jsonb(x) - 'ord' order by x.ord, (x.value is null) desc, x.value, x.distance_m, x.id)
                 from (
                   select z.id, z.source_feed, f.source_feeds, z.kind, (array['height', 'weight', 'ban', 'other']::text[])[1 + z.ord] as "group", z.sign, z.value, z.unit, z.published_text, z.exceptions, z.times, z.days,
                          z.street, z.municipality, z.direction,
                          st_y(ST_ClosestPoint(z.geom::geometry, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography::geometry)) as lat,
                          st_x(ST_ClosestPoint(z.geom::geometry, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography::geometry)) as lon,
                          z.distance_m, z.ord
                     from z join f on f.feature = z.feature
                 ) x
             ), '[]'::jsonb)
           )
         ) as listing offset 0) l`
	legacyReads["api_lorry_place_city"] = `
  select exists (
           select 1 from lorry_city_live r
            where ST_DWithin(r.geom, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography, $5::float8)
              and r.source_feed = any($6::text[])
         ) as covered,
         l.listing->'kinds' as kinds,
         l.listing->'groups' as groups,
         l.listing->'restrictions' as restrictions,
         coalesce((
           select jsonb_agg(jsonb_build_object('source_feed', p.source_feed, 'category', p.category, 'segments', p.segments, 'route_count', p.route_count, 'nearest_m', p.nearest_m, 'streets', coalesce(to_jsonb(p.streets), '[]'::jsonb), 'version_date', p.version_date) order by p.nearest_m)
             from (
               select r.source_feed, r.category as category, count(*)::int as segments, count(distinct r.id::text)::int as route_count,
                      min(r.m)::float8 as nearest_m, (array_agg(r.street order by r.m, r.street) filter (where r.street is not null))[1:12] as streets, max(r.version_date)::text as version_date
                 from (select r.*, ST_Distance(r.geom, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography) as m from lorry_city_live r
                  where r.layer = 'priority_route' and r.source_feed = any($6::text[]) and r.geom && _ST_Expand(ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography, $3::float8)
                 offset 0) r
                where (r.m <= 0.99 * $3::float8 or (r.m <= 1.01 * $3::float8 and ST_DWithin(r.geom, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography, $3::float8)))
                group by r.source_feed, r.category
             ) p
         ), '[]'::jsonb) as priority,
         '[]'::jsonb as zones,
         array(select f from unnest(array['lorry_koeln_verbindungen', 'lorry_koeln_beschraenkungen', 'lorry_dresden_verbotszonen', 'lorry_dresden_vorrangrouten', 'lorry_hh_gst_netz']::text[]) f
              where f = any($6::text[]) and exists (select 1 from lorry_city_live r where r.source_feed = f and r.layer <> 'zone' and ST_DWithin(r.geom, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography, $5::float8))) as covered_feeds,
         coalesce((select jsonb_agg(jsonb_build_object('source_feed', h.source_feed, 'read_at', h.read_at) order by h.source_feed) from (select feed_key as source_feed, max(finished_at) as read_at from feed_runs f where feed_key = any(array['lorry_bast_langlkw', 'lorry_hh_langlkw', 'lorry_sevas_nrw', 'lorry_ivm_vorrangnetz', 'lorry_ivm_beschilderung', 'lorry_hb_durchfahrtshoehen', 'lorry_hb_fuehrungshoehen', 'lorry_koeln_verbindungen', 'lorry_koeln_beschraenkungen', 'lorry_dresden_verbotszonen', 'lorry_dresden_vorrangrouten', 'lorry_hh_gst_netz']) and status = any(array['ok', 'unchanged']) and finished_at is not null group by feed_key) h where h.source_feed = any($6::text[])), '[]'::jsonb) as reads
    from (select (
           with y as materialized (
             select coalesce('g:' || r.source_feed || ':' || r.group_id, r.id::text) as feature, r.id, r.source_feed,
                    r.kind, r.sign, r.value::float8 as value, r.unit, r.published_text, r.exceptions, r.times, r.days, r.street, null::text as municipality, r.direction,
                    nullif(btrim(r.street), '') is not null as named, case r.kind when 'hgv_ban' then 2 when 'max_weight' then 1 when 'max_axle_load' then 1 when 'max_width' then 3 when 'max_height' then 0 when 'max_length' then 3 when 'hazmat_ban' then 3 when 'water_hazard_ban' then 3 when 'other' then 3 end as ord,
                    r.geom, r.m::float8 as distance_m
               from (select r.*, ST_Distance(r.geom, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography) as m from lorry_city_live r
                  where r.layer = 'restriction' and r.kind = any(array['hgv_ban', 'max_weight', 'max_axle_load', 'max_width', 'max_height', 'max_length', 'hazmat_ban', 'water_hazard_ban', 'other']::text[]) and r.source_feed = any($6::text[]) and r.geom && _ST_Expand(ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography, $3::float8)
                 offset 0) r
              where (r.m <= 0.99 * $3::float8 or (r.m <= 1.01 * $3::float8 and ST_DWithin(r.geom, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography, $3::float8)))
           ),
           f as (select y.feature, array_agg(distinct y.source_feed order by y.source_feed) as source_feeds, bool_or(y.named) as named from y group by y.feature),
           d as materialized (
             select distinct on (y.feature) y.* from y
              order by y.feature, y.named desc, y.distance_m, y.source_feed, y.id
           ),
           z as materialized (
             select n.* from unnest(array[0, 1, 2, 3]) o(ord)
             cross join lateral (
               select d.* from d where d.ord = o.ord and d.named
                order by (d.value is null) desc, d.value, d.distance_m, d.id
                limit $4::int
             ) n
           ),
           gs as (
             select d.ord, array_agg(distinct s.feed order by s.feed) as carried
               from d join f on f.feature = d.feature cross join lateral unnest(f.source_feeds) s(feed)
              group by d.ord
           )
           select jsonb_build_object(
             'kinds', coalesce((
               select jsonb_agg(jsonb_build_object('kind', k.kind, 'n', k.n, 'nearest_m', k.nearest_m) order by k.n desc, k.kind)
                 from (select y.kind, count(distinct y.feature)::int as n, min(y.distance_m) as nearest_m from y group by y.kind) k
             ), '[]'::jsonb),
             'groups', coalesce((
               select jsonb_agg(jsonb_build_object('group', g.grp, 'n', g.n, 'unnamed', g.unnamed, 'source_feeds', to_jsonb(gs.carried)) order by g.ord)
                 from (
                   select d.ord, (array['height', 'weight', 'ban', 'other']::text[])[1 + d.ord] as grp, count(*)::int as n, (count(*) filter (where not d.named))::int as unnamed
                     from d group by d.ord
                 ) g join gs on gs.ord = g.ord
             ), '[]'::jsonb),
             'restrictions', coalesce((
               select jsonb_agg(to_jsonb(x) - 'ord' order by x.ord, (x.value is null) desc, x.value, x.distance_m, x.id)
                 from (
                   select z.id, z.source_feed, f.source_feeds, z.kind, (array['height', 'weight', 'ban', 'other']::text[])[1 + z.ord] as "group", z.sign, z.value, z.unit, z.published_text, z.exceptions, z.times, z.days,
                          z.street, z.municipality, z.direction,
                          st_y(ST_ClosestPoint(z.geom::geometry, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography::geometry)) as lat,
                          st_x(ST_ClosestPoint(z.geom::geometry, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography::geometry)) as lon,
                          z.distance_m, z.ord
                     from z join f on f.feature = z.feature
                 ) x
             ), '[]'::jsonb)
           )
         ) as listing offset 0) l`
	legacyReads["api_lorry_long_near"] = `
  with d as materialized (
    select n.road, n.source_feed, n.geom, ST_Distance(n.geom, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography) as m
      from lorry_long_network_live n
     where n.road is not null
       and n.source_feed = any($5::text[])
       and n.geom && _ST_Expand(ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography, $3::float8)
  )
  select d.road, d.source_feed, count(*)::int as segments, min(d.m)::float8 as nearest_m
    from d
   where d.m <= 0.99 * $3::float8 or (d.m <= 1.01 * $3::float8 and ST_DWithin(d.geom, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography, $3::float8))
   group by d.road, d.source_feed
   order by nearest_m, d.road
   limit $4::int`
}
