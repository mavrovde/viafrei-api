package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// municipalityNearEach is the Gemeinde whose centre is nearest to each of the
// points ($1 longitudes, $2 latitudes) within $3 metres, with its district's
// name, its page's slug and how far the centre lies. A point with none in reach
// has no row. The districts are read once for all points.
//
//nolint:misspell // materialized is the SQL keyword
var municipalityNearEach = named("api_municipality_near_each", `
with district as materialized (
  select d.admin_code, d.name
  from gazetteer_places d
  where d.closed_at is null and d.source_id = 'bkg_gvisys' and d.kind = 'district')
select q.n, n.id, n.admin_code, n.name, (select s.slug from place_slugs s where s.ags = n.admin_code),
       (select d.name from district d where d.admin_code = left(n.admin_code, 5) limit 1), round(n.m)::int
from unnest((select $1::float8[]), (select $2::float8[])) with ordinality q(lon, lat, n)
cross join lateral (
  select g.id::text id, g.admin_code, g.name, st_distance(g.geom, st_point(q.lon, q.lat)::geography) m
  from gazetteer_places g
  where `+keyedGemeinde+` and g.geom is not null
    and st_dwithin(g.geom, st_point(q.lon, q.lat)::geography, (select $3::float8))
  order by g.geom <-> st_point(q.lon, q.lat)::geography
  limit 1) n`, "float8[]", "float8[]", "float8")

// MunicipalitiesNear reads the municipality near each point, by the point
// (features.Roads).
func (s *Store) MunicipalitiesNear(ctx context.Context, at []geo.Point, maxM float64) (map[geo.Point]roads.NearMunicipality, error) {
	lons, lats := make([]float64, len(at)), make([]float64, len(at))
	for i, p := range at {
		lons[i], lats[i] = p.Lon, p.Lat
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[geo.Point]roads.NearMunicipality, error) {
		rows, _ := run(ctx, tx, municipalityNearEach, lons, lats, maxM)
		out := map[geo.Point]roads.NearMunicipality{}
		var (
			n int
			m roads.NearMunicipality
		)
		_, err := pgx.ForEachRow(rows, []any{&n, &m.ID, &m.AGS, &m.Name, &m.Slug, &m.District, &m.DistanceM}, func() error {
			out[at[n-1]] = m
			return nil
		})
		return out, err
	})
}
