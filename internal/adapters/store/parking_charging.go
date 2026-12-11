package store

// parkingNearestCharging reads, for each site ($1 longitudes, $2
// latitudes), the charging site nearest it within $3 metres, of the
// families $4 whose source rule gives their rows (ruledFamilies), that has
// at least one charge point a read may list: its name, operator, family,
// point, distance and the highest power of those points. One row a site at most;
// a site with none in reach has no row. Each site is one nearest walk of
// the charging sites' position index.
var parkingNearestCharging = named("api_parking_nearest_charging", `
select s.ord::int as site, c.name, c.operator_name, c.source_feed, c.lat, c.lon, c.metres, c.power_max_kw
  from unnest((select $1::float8[]), (select $2::float8[])) with ordinality as s(lon, lat, ord)
  cross join lateral (
    select n.name, n.operator_name, n.source_feed, st_y(n.geom::geometry) as lat, st_x(n.geom::geometry) as lon,
           round(st_distance(n.geom, st_setsrid(st_makepoint(s.lon, s.lat), 4326)::geography))::int as metres,
           p.power_max_kw
      from `+chargingSiteRows+` n
      cross join lateral (
        select max(p.power_max_kw)::float8 as power_max_kw, count(*) as points
          from `+chargePointRows+` p
         where p.source_feed = n.source_feed and p.raw_site = n.origin_key) p
     where (n.source_feed = any((`+ruledFamilies("(select $4::text[])")+`)::text[])) is true
       and st_dwithin(n.geom, st_setsrid(st_makepoint(s.lon, s.lat), 4326)::geography, (select $3::float8))
       and p.points > 0
     order by n.geom <-> st_setsrid(st_makepoint(s.lon, s.lat), 4326)::geography, n.source_feed, n.origin_key
     limit 1
  ) c
 order by s.ord`, "float8[]", "float8[]", "float8", "text[]")
