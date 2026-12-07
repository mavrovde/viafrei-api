//go:build integration

package store

// The platform's point-to-Land statements (its road-status Land reads, by
// the nearest open address and by the nearest Gemeinde centroid), frozen,
// each run over every point of the arrays as LandsAt asks: the platform
// runs them per point.
func init() {
	legacyReads["api_parking_lands_address"] = `
select p.i::int, l.land
from unnest($1::float8[], $2::float8[]) with ordinality as p(lon, lat, i)
cross join lateral (
  select a.land
    from osm_addresses a
   where a.closed_at is null and a.land is not null
     and ST_DWithin(a.geom, ST_SetSRID(ST_MakePoint(p.lon, p.lat), 4326)::geography, 3000)
   order by a.geom <-> ST_SetSRID(ST_MakePoint(p.lon, p.lat), 4326)::geography
   limit 1) l
order by 1`
	legacyReads["api_parking_lands_centroid"] = `
select p.i::int, l.land
from unnest($1::float8[], $2::float8[]) with ordinality as p(lon, lat, i)
cross join lateral (
  select left(g.admin_code, 2) as land
    from gazetteer_places g
   where g.closed_at is null and g.source_id = 'bkg_gvisys' and g.kind = 'city'
     and g.admin_code ~ '^[0-9]{2,}' and g.geom is not null
     and ST_DWithin(g.geom, ST_SetSRID(ST_MakePoint(p.lon, p.lat), 4326)::geography, 20000)
   order by g.geom <-> ST_SetSRID(ST_MakePoint(p.lon, p.lat), 4326)::geography
   limit 1) l
order by 1`
}
