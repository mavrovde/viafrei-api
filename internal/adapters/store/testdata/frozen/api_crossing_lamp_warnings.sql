with q as (select q.ref, q.lcd from unnest((select $3::text[])::text[], (select $4::int4[])::int4[]) q(ref, lcd)),
pts as (
  select q.ref, q.lcd, p.geom
  from q
  join tmc_locations j on j.cid = 58 and j.tabcd = 1 and j.lcd = q.lcd and j.geom is not null
  cross join lateral (
    select p.geom from tmc_locations p
    where p.cid = 58 and p.tabcd = 1 and p.road_number = q.ref and p.geom is not null
      and st_dwithin(p.geom, j.geom, (select $5::float8))
    offset 0) p
  where q.lcd = (select t.lcd from tmc_locations t
   where t.cid = 58 and t.tabcd = 1 and t.tcd = 1 and t.road_number ~ '^A[1-9][0-9]{0,2}$'
  and t.geom is not null and t.name is not null and t.road_number = q.ref
     and st_dwithin(t.geom, p.geom, (select $5::float8))
   order by t.geom <-> p.geom limit 1))
select distinct on (pts.ref, pts.lcd, w.id) pts.ref, pts.lcd, coalesce((select $6::jsonb) ->> w.source_id, w.source_id), w.level::int
from pts
join domains.weather_warnings w on st_intersects(w.geom, pts.geom::geometry(Point,4326))
  and w.valid_from is not null and w.closed_at is null
  and coalesce(w.closed_reason, '') <> 'withdrawn'
  and w.source_id = any(array(select m.key from jsonb_each_text((select $6::jsonb)) m where m.value = any((select $1::text[])::text[]) union all select f.f from unnest((select $1::text[])::text[]) f(f) where not (select $6::jsonb) ? f.f))
  and (w.valid_to is null or w.valid_to > (select $2::timestamptz)) and w.valid_from <= (select $2::timestamptz)
order by pts.ref, pts.lcd, w.id
