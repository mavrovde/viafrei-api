select 'osm:' || o.osm_type || o.osm_id, coalesce(o.name, ''), st_y(o.geom::geometry), st_x(o.geom::geometry),
       round(st_distance(o.geom, st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)::geography))::int, o.source_id
from osm_pois o
where o.closed_at is null and o.category = 'highway' and o.category_value = 'motorway_junction'
  and (select (select z.source_id from osm_pois z order by z.id limit 1) = any((select $4::text[])::text[])) and o.source_id = any((select $4::text[])::text[])
  and st_dwithin(o.geom, st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)::geography, (select $3::float8))
order by st_distance(o.geom, st_setsrid(st_makepoint((select $1::float8), (select $2::float8)), 4326)::geography), o.id
limit (select $5::int8)
