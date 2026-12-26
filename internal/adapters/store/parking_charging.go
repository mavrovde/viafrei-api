package store

// parkingNearestCharging reads, for each site ($1 longitudes, $2
// latitudes), the charging site nearest it within $3 metres, of the
// families $4 whose source rule gives their rows (ruledFamilies), that has
// at least one charge point a read may list: its name, operator, family,
// point, distance and the highest power of those points. One row a site at most;
// a site with none in reach has no row. Each site is one nearest walk of
// the charging sites' position index, which ends at the first site with a
// point and the others at that very distance (with ties: a further sort key
// in the walk itself would read every site in reach, and its points); of
// those the least family and key is taken, and its points are read whole.
var parkingNearestCharging = named("api_parking_nearest_charging", `
select s.ord::int as site, c.name, c.operator_name, c.source_feed, c.lat, c.lon, c.metres, c.power_max_kw
  from unnest((select $1::float8[]), (select $2::float8[])) with ordinality as s(lon, lat, ord)
  cross join lateral (
    select w.name, w.operator_name, w.source_feed, st_y(w.geom::geometry) as lat, st_x(w.geom::geometry) as lon,
           round(st_distance(w.geom, st_setsrid(st_makepoint(s.lon, s.lat), 4326)::geography))::int as metres,
           (select max(p.power_max_kw)::float8 from `+chargePointRows+` p
             where p.source_feed = w.source_feed and p.raw_site = w.origin_key) as power_max_kw
      from (
        select n.name, n.operator_name, n.source_feed, n.origin_key, n.geom
          from `+chargingSiteRows+` n
         where (n.source_feed = any((`+ruledFamilies("(select $4::text[])")+`)::text[])) is true
           and st_dwithin(n.geom, st_setsrid(st_makepoint(s.lon, s.lat), 4326)::geography, (select $3::float8))
           and exists (select 1 from `+chargePointRows+` p
                        where p.source_feed = n.source_feed and p.raw_site = n.origin_key)
         order by n.geom <-> st_setsrid(st_makepoint(s.lon, s.lat), 4326)::geography
         fetch first 1 rows with ties) w
     order by w.source_feed, w.origin_key
     limit 1
  ) c
 order by s.ord`, "float8[]", "float8[]", "float8", "text[]")
