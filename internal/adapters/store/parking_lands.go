package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// The platform's one point-to-Land rule, as its parking search places a
// regional register's sites: the Land extract of the nearest open
// OpenStreetMap address within landByAddressM decides; with none that
// near, the Land key of the nearest open BKG Gemeinde within
// landByCentroidM; else no Land. Two statements, one per licence: an ODbL
// table is never joined to a table of another licence.
const (
	landByAddressM  = "3000"
	landByCentroidM = "20000"
)

// landsByAddress reads, for each point ($1 longitudes, $2 latitudes), the
// Land extract of the nearest open address within landByAddressM.
var landsByAddress = named("api_parking_lands_address", `
select p.i::int, l.land
from unnest((select $1::float8[]), (select $2::float8[])) with ordinality as p(lon, lat, i)
cross join lateral (
  select a.land
  from osm_addresses a
  where a.closed_at is null and a.land is not null and a.geom is not null
    and st_dwithin(a.geom, st_setsrid(st_makepoint(p.lon, p.lat), 4326)::geography, `+landByAddressM+`)
  order by a.geom <-> st_setsrid(st_makepoint(p.lon, p.lat), 4326)::geography
  limit 1) l
order by 1`, "float8[]", "float8[]")

// landsByCentroid reads, for each point ($1 longitudes, $2 latitudes), the
// Land key of the nearest open Gemeinde within landByCentroidM, of any key
// of at least the Land's two digits.
var landsByCentroid = named("api_parking_lands_centroid", `
select p.i::int, l.land
from unnest((select $1::float8[]), (select $2::float8[])) with ordinality as p(lon, lat, i)
cross join lateral (
  select left(g.admin_code, 2) land
  from gazetteer_places g
  where g.closed_at is null and g.source_id = 'bkg_gvisys' and g.kind = 'city'
    and g.admin_code ~ '^[0-9]{2,}' and g.geom is not null
    and st_dwithin(g.geom, st_setsrid(st_makepoint(p.lon, p.lat), 4326)::geography, `+landByCentroidM+`)
  order by g.geom <-> st_setsrid(st_makepoint(p.lon, p.lat), 4326)::geography
  limit 1) l
order by 1`, "float8[]", "float8[]")

// LandsAt reads the Land each point lies in (features.Parking), "" where
// the rule names none.
func (s *Store) LandsAt(ctx context.Context, at []geo.Point) ([]string, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]string, error) {
		lon, lat := make([]float64, len(at)), make([]float64, len(at))
		for i, p := range at {
			lon[i], lat[i] = p.Lon, p.Lat
		}
		out := make([]string, len(at))
		for _, read := range []struct {
			stmt   stmt
			landOf func(string) (string, bool)
		}{
			{landsByCentroid, func(key string) (string, bool) { return key, true }},
			// The address decides where it names a Land: read second, it
			// overwrites the Gemeinde's.
			{landsByAddress, places.LandOfArea},
		} {
			rows, _ := run(ctx, tx, read.stmt, lon, lat)
			type placed struct {
				i    int
				land string
			}
			got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (placed, error) {
				var v placed
				err := r.Scan(&v.i, &v.land)
				return v, err
			})
			if err != nil {
				return nil, err
			}
			for _, v := range got {
				if land, ok := read.landOf(v.land); ok {
					out[v.i-1] = land
				}
			}
		}
		return out, nil
	})
}
