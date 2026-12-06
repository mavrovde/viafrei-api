package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// The facts a position is judged by (places.PositionFacts), the platform's
// positionFacts: two statements, never one, as the platform reads them, the
// boundary being OpenStreetMap's (ODbL) and the gazetteer the BKG's.
var (
	// pointInGermany says whether the national boundary is loaded and
	// whether it holds ($1 lon, $2 lat), a point on it included
	// (POINT_IN_GERMANY_SQL).
	pointInGermany = named("api_point_in_germany", `select exists (select 1 from osm_boundary_de) as loaded,
       exists (select 1 from osm_boundary_de b where st_covers(b.geom, st_setsrid(st_point((select $1::float8), (select $2::float8)), 4326))) as inside`,
		"float8", "float8")
	// pointNearestGemeinde is the distance of the open, keyed Gemeinde of
	// the gazetteer nearest ($1 lon, $2 lat) within $3 metres
	// (GEMEINDE_NEAREST_SQL, limit one); no row when none is.
	pointNearestGemeinde = named("api_point_nearest_gemeinde", `select st_distance(g.geom, st_point((select $1::float8), (select $2::float8))::geography)
from gazetteer_places g
where `+keyedGemeinde+` and g.geom is not null
  and st_dwithin(g.geom, st_point((select $1::float8), (select $2::float8))::geography, (select $3::float8))
order by g.geom <-> st_point((select $1::float8), (select $2::float8))::geography
limit 1`, "float8", "float8", "float8")
	// gemeindeByKey is the centroid of the open, keyed Gemeinde under the
	// AGS $1, the highest ranked first (GEMEINDE_BY_AGS_SQL); no row when
	// none is.
	gemeindeByKey = named("api_gemeinde_centroid", `select st_y(g.geom::geometry), st_x(g.geom::geometry)
from gazetteer_places g
where `+keyedGemeinde+` and g.geom is not null and g.admin_code = (select $1::text)
order by g.rank desc, g.external_id
limit 1`, "text")
)

// PositionFacts reads what at is judged by, in one snapshot.
func (s *Store) PositionFacts(ctx context.Context, at geo.Point) (places.PositionFacts, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (places.PositionFacts, error) {
		var out places.PositionFacts
		res, _ := run(ctx, tx, pointInGermany, at.Lon, at.Lat)
		row, err := pgx.CollectExactlyOneRow(res, func(r pgx.CollectableRow) (places.PositionFacts, error) {
			var v places.PositionFacts
			return v, r.Scan(&v.Loaded, &v.Inside)
		})
		if err != nil {
			return out, err
		}
		out = row
		res, _ = run(ctx, tx, pointNearestGemeinde, at.Lon, at.Lat, float64(places.InsideNameM))
		ms, err := pgx.CollectRows(res, pgx.RowTo[float64])
		if len(ms) > 0 {
			out.NearestM = &ms[0]
		}
		return out, err
	})
}

// GemeindeCentroid is the point of the open, keyed Gemeinde under ags;
// nil when none is.
func (s *Store) GemeindeCentroid(ctx context.Context, ags string) (*geo.Point, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (*geo.Point, error) {
		res, _ := run(ctx, tx, gemeindeByKey, ags)
		ps, err := pgx.CollectRows(res, func(r pgx.CollectableRow) (geo.Point, error) {
			var p geo.Point
			return p, r.Scan(&p.Lat, &p.Lon)
		})
		if err != nil || len(ps) == 0 {
			return nil, err
		}
		return &ps[0], nil
	})
}
