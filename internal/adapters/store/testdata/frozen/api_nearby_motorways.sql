select n.road, n.lcd, n.junction_no, n.name, n.lat, n.lon, round(n.metres)::int
  from (
    select distinct on (k.road) k.road, k.lcd, k.junction_no, k.name, k.lat, k.lon, k.metres
      from (
        select t.road_number road, t.lcd, t.junction_no, t.name,
               st_y(t.geom::geometry) lat, st_x(t.geom::geometry) lon,
               st_distance(t.geom, st_point($1::float8, $2::float8)::geography) metres
          from tmc_locations t
         where t.cid = 58 and t.tabcd = 1 and t.road_number ~ '^A[1-9][0-9]{0,2}$' and t.tcd = 1
         order by t.geom <-> st_point($1::float8, $2::float8)::geography
         limit $3::int
      ) k
     order by k.road, k.metres, k.lcd
  ) n
 order by n.metres, n.road
 limit $4::int
