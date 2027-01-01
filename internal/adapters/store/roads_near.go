package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// municipalityNearEach is the Gemeinde of each of the points ($2 longitudes, $3
// latitudes) with the towns $1 of their nearest addresses, as a position's
// description chooses it (gemeindeRule), with its district's name, its page's
// slug and how far its centre lies. A point with none in reach has no row. The
// districts are read once for all points.
//
//nolint:misspell // materialized is the SQL keyword
var municipalityNearEach = named("api_municipality_near_each", `
with district as materialized (
  select d.admin_code, d.name
  from gazetteer_places d
  where d.closed_at is null and d.source_id = 'bkg_gvisys' and d.kind = 'district')
select q.n, n.pref = 1, n.id, n.admin_code, n.name, (select s.slug from place_slugs s where s.ags = n.admin_code),
       (select d.name from district d where d.admin_code = left(n.admin_code, 5) limit 1), round(st_distance(n.geom, q.g))::int
from (select v.n, v.town, st_setsrid(st_makepoint(v.lon, v.lat), 4326)::geography g
        from unnest((select $1::text[]), (select $2::float8[]), (select $3::float8[])) with ordinality v(town, lon, lat, n) offset 0) q
cross join lateral (
  `+gemeindeRule(", g.id::text id, g.geom", "q.town", "gazetteer_places g", "q.g", "q.g")+`) n
where n.source_id = any((select $6::text[])::text[])`, "text[]", "float8[]", "float8[]", "float8", "float8", "text[]")

// MunicipalitiesNear reads the municipality of each point, by the point, by the
// rule of a position's description: the town of its nearest address, else the
// nearest centre within maxM metres (features.Roads).
func (s *Store) MunicipalitiesNear(ctx context.Context, at []geo.Point, maxM float64, families []string) (map[geo.Point]roads.NearMunicipality, error) {
	lons, lats := make([]float64, len(at)), make([]float64, len(at))
	for i, p := range at {
		lons[i], lats[i] = p.Lon, p.Lat
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[geo.Point]roads.NearMunicipality, error) {
		towns, by := make([]*string, len(at)), make([]string, len(at))
		var (
			n      int
			town   *string
			family string
		)
		rows, _ := run(ctx, tx, townNearEach, lons, lats, places.AddressReachM, families)
		if _, err := pgx.ForEachRow(rows, []any{&n, &town, &family}, func() error {
			towns[n-1], by[n-1] = places.GemeindeFold(town), family
			return nil
		}); err != nil {
			return nil, err
		}
		rows, _ = run(ctx, tx, municipalityNearEach, towns, lons, lats, float64(places.GemeindeByNameM), maxM, families)
		out := map[geo.Point]roads.NearMunicipality{}
		var m roads.NearMunicipality
		_, err := pgx.ForEachRow(rows, []any{&n, &m.Inside, &m.ID, &m.AGS, &m.Name, &m.Slug, &m.District, &m.DistanceM}, func() error {
			if m.AddressFamily = ""; m.Inside {
				m.AddressFamily = by[n-1]
			}
			out[at[n-1]] = m
			return nil
		})
		return out, err
	})
}
