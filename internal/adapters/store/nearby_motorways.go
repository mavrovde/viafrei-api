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
//
// The few roads asked lie among the nearest points nearly always (within the
// first 42 at every place looked at), so those are read first (near, first)
// and answer when no point after them can change it: the last road is nearer
// than the farthest point read, by one in a hundred, which covers the
// sphere's distance the points are walked in against the spheroid's the
// roads are ordered by (at most 0.6 in a hundred), or the list ended before
// it was filled. Otherwise all $3 are read, as before.
//
// The point and the two limits are read through one-row subqueries: a limit
// that is a parameter is planned as a tenth of all points when it is not known
// and as itself when it is, and the plan for the values asked then looks the
// cheaper one at every call, so the server planned the statement anew at each
// (production 2026-12-26: 69 058 plans in 68 957 calls, 1.8 ms beside 1.6 ms
// run). So read, the values say nothing to the planner and one plan is kept.
//
//nolint:misspell // materialized is the SQL keyword
var nearestMotorways = named("api_nearby_motorways", `
with near as materialized (`+motorwayPointsNear(`(select least($3::int, `+firstMotorwayPoints+`))`)+`),
first as materialized (`+roadsOfPoints("near")+`),
answer as (
  select (select count(*) from near) < `+firstMotorwayPoints+`
      or (select count(*) = $4::int and max(f.metres) < 0.99 * (select max(k.walked) from near k) from first f) done)
select n.road, n.lcd, n.junction_no, n.name, n.lat, n.lon, round(n.metres)::int
  from (
    select f.road, f.lcd, f.junction_no, f.name, f.lat, f.lon, f.metres from first f where (select a.done from answer a)
    union all
    select f.road, f.lcd, f.junction_no, f.name, f.lat, f.lon, f.metres from (`+roadsOfPoints("("+motorwayPointsNear(`(select $3::int)`)+")")+`) f where not (select a.done from answer a)
  ) n
 order by n.metres, n.road`, "float8", "float8", "int", "int")

// firstMotorwayPoints is how many of the nearest points nearestMotorways
// reads before it reads them all.
const firstMotorwayPoints = "64"

// motorwayPointsNear are the most (an int expression) motorway points
// nearest ($1, $2), nearest first on the sphere (walked).
func motorwayPointsNear(most string) string {
	const at = `(select st_point($1::float8, $2::float8)::geography)`
	return `
        select t.road_number road, t.lcd, t.junction_no, t.name,
               st_y(t.geom::geometry) lat, st_x(t.geom::geometry) lon,
               st_distance(t.geom, ` + at + `) metres,
               t.geom <-> ` + at + ` walked
          from tmc_locations t
         where t.cid = 58 and t.tabcd = 1 and t.road_number ~ '^A[1-9][0-9]{0,2}$' and t.tcd = 1
         order by t.geom <-> ` + at + `
         limit ` + most
}

// roadsOfPoints are the $4 nearest roads of points, each at its nearest point.
func roadsOfPoints(points string) string {
	return `
      select r.road, r.lcd, r.junction_no, r.name, r.lat, r.lon, r.metres from (
        select distinct on (k.road) k.road, k.lcd, k.junction_no, k.name, k.lat, k.lon, k.metres
          from ` + points + ` k
         order by k.road, k.metres, k.lcd) r
       order by r.metres, r.road
       limit (select $4::int)`
}

// NearestMotorways reads the motorways nearest at (nearestMotorways), at
// most limit, when the location code list is among families; none when
// it is not.
func (s *Store) NearestMotorways(ctx context.Context, at geo.Point, limit int, families []string) ([]roads.NearestMotorway, error) {
	if !slices.Contains(families, roads.TMCRegisterFamily) {
		return []roads.NearestMotorway{}, nil
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]roads.NearestMotorway, error) {
		rows, _ := runLast(ctx, tx, nearestMotorways, at.Lon, at.Lat, roads.NearestJunctionsRead, limit)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.NearestMotorway, error) {
			var m roads.NearestMotorway
			err := r.Scan(&m.Road, &m.Code, &m.Number, &m.Name, &m.At.Lat, &m.At.Lon, &m.DistanceM)
			return m, err
		})
	})
}
