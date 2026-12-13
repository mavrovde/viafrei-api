//go:build integration

package store

// The platform's statements of what its place page tells a position abroad
// (legacyReads): GEMEINDE_NEAREST_SQL (limit one, no population floor),
// BORDER_CANDIDATES_SQL over the motorway points view inlined (the reader
// reads no view) and NEAR_NATIONAL_BORDER_SQL, each under the key's
// families, the gate being the store's own, and with what the named
// statement adds beside the platform's columns: the Gemeinde's family and
// place slug, the boundary parts' families.
func init() {
	legacyReads["api_location_border_gemeinde"] = `select n.admin_code, n.name, n.lat, n.lon, n.metres, n.source_id,
       (select s.slug from place_slugs s where s.ags = n.admin_code) from (
  select g.name, g.admin_code, g.population, g.source_id,
         st_y(g.geom::geometry) as lat, st_x(g.geom::geometry) as lon,
         st_distance(g.geom, st_point($1, $2)::geography) as metres
    from gazetteer_places g
   where g.closed_at is null and g.source_id = 'bkg_gvisys' and g.kind = 'city' and g.admin_code ~ '^[0-9]{8}$' and g.geom is not null
     and coalesce(g.population, 0) >= 0
     and g.source_id = any($4::text[])
     and st_dwithin(g.geom, st_point($1, $2)::geography, $3::double precision)
   order by g.geom <-> st_point($1, $2)::geography
   limit 1) n`
	legacyReads["api_border_candidates"] = `select p.road, p.name, st_y(p.geom::geometry) as lat, st_x(p.geom::geometry) as lon,
       st_distance(p.geom, st_point($1::float8, $2::float8)::geography) as metres
  from (select t.road_number road, t.lcd, t.name, t.geom from tmc_locations t
        where t.cid = 58 and t.tabcd = 1 and t.road_number ~ '^A[1-9][0-9]{0,2}$') p
 where st_dwithin(p.geom, st_point($1::float8, $2::float8)::geography, $3::float8)
   and 'bast_lcl' = any($5::text[])
 order by metres, p.road, p.lcd
 limit $4::int`
	legacyReads["api_near_national_border"] = `select c.i::int,
       (select array_agg(distinct b.source_id order by b.source_id) from osm_boundary_de b where b.source_id = any($4::text[]))
  from unnest($1::float8[], $2::float8[]) with ordinality as c(lon, lat, i)
 where exists (select 1 from osm_boundary_de b where b.source_id = any($4::text[]))
   and exists (
         select 1
           from (select 0::float8 as m, 0::float8 as az
                 union all select $3::float8 / 2, k * 45.0 from generate_series(0, 7) k
                 union all select $3::float8, k * 22.5 from generate_series(0, 15) k) s
          where not exists (
                  select 1 from osm_boundary_de b
                   where b.source_id = any($4::text[])
                     and st_covers(b.geom, st_project(st_point(c.lon, c.lat, 4326)::geography, s.m, radians(s.az))::geometry)))
 order by c.i`
}
