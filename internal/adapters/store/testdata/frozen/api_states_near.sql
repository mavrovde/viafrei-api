select coalesce(array_agg(distinct state_code order by state_code) filter (where state_code is not null), '{}')
from (with here as (select st_setsrid(st_makepoint((select $2::float8), (select $1::float8)), 4326) g),
near as (select contract_junction_land(t.geom) state_code from tmc_locations t, here
         where st_dwithin(t.geom::geometry(Point,4326)::geography, here.g::geography, (select $3::float8)) and t.cid = 58 and t.tabcd = 1 and t.tcd = 1 and t.road_number ~ '^A[1-9][0-9]{0,2}$'
  and t.geom is not null and t.name is not null)
select state_code from near
union all
select (select contract_junction_land(t.geom) from tmc_locations t, here where t.cid = 58 and t.tabcd = 1 and t.tcd = 1 and t.road_number ~ '^A[1-9][0-9]{0,2}$'
  and t.geom is not null and t.name is not null
        order by t.geom::geometry(Point,4326) <-> here.g, t.cid || ':' || t.tabcd || ':' || t.lcd limit 1)
where not exists (select 1 from near)) j
