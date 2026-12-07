package store

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// nearestMotorways is the platform's motorway card read (MOTORWAYS_NEAR):
// the $3 junctions of the location code list nearest ($1 lon, $2 lat), by
// the motorway points' index (the location code list's motorway points,
// junctions alone), one a motorway (its nearest, then by location code),
// nearest first, then by road, at most $4. The location column is read as
// stored (geography), which keeps the nearest-first order on the index.
var nearestMotorways = named("api_nearby_motorways", `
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
 limit $4::int`, "float8", "float8", "int", "int")

// NearestMotorways reads the motorways nearest at (nearestMotorways), at
// most limit, when the location code list is among families; none when
// it is not.
func (s *Store) NearestMotorways(ctx context.Context, at geo.Point, limit int, families []string) ([]roads.NearestMotorway, error) {
	if !slices.Contains(families, roads.TMCRegisterFamily) {
		return []roads.NearestMotorway{}, nil
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]roads.NearestMotorway, error) {
		rows, _ := run(ctx, tx, nearestMotorways, at.Lon, at.Lat, roads.NearestJunctionsRead, limit)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.NearestMotorway, error) {
			var m roads.NearestMotorway
			err := r.Scan(&m.Road, &m.Code, &m.Number, &m.Name, &m.At.Lat, &m.At.Lon, &m.DistanceM)
			return m, err
		})
	})
}
