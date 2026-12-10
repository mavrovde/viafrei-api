package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// gemeindeByAGS reads the open Gemeinde of places.KreisFamily whose official
// key is $1, of the families $2 (ruledFamilies): its name, point and the
// place slug stored for its key, the highest ranked first, as the
// platform's GEMEINDE_BY_AGS_SQL names a Gemeinde by its key (liveGemeinde:
// open, eight-digit key, a point).
var gemeindeByAGS = named("api_gemeinde_by_ags", `
with fam as (`+ruledFamilies("(select $2::text[])")+`)
select g.admin_code, g.name, st_y(g.geom::geometry), st_x(g.geom::geometry), g.source_id,
       (select s.slug from place_slugs s where s.ags = g.admin_code)
from gazetteer_places g, fam
where g.closed_at is null and g.source_id = '`+places.KreisFamily+`' and g.kind = 'city' and g.admin_code ~ '^[0-9]{8}$'
  and g.geom is not null and g.source_id = any(fam.f)
  and g.admin_code = (select $1::text)
order by g.rank desc, g.external_id
limit 1`, "text", "text[]")

// GemeindeByAGS reads the Gemeinde whose official key is ags, of the
// families (gemeindeByAGS), or places.ErrNotFound.
func (s *Store) GemeindeByAGS(ctx context.Context, ags string, families []string) (places.AgsGemeinde, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (places.AgsGemeinde, error) {
		rows, _ := run(ctx, tx, gemeindeByAGS, ags, families)
		g, err := pgx.CollectExactlyOneRow(rows, func(r pgx.CollectableRow) (places.AgsGemeinde, error) {
			var g places.AgsGemeinde
			err := r.Scan(&g.AGS, &g.Name, &g.Location.Lat, &g.Location.Lon, &g.Family, &g.StoredSlug)
			return g, err
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return places.AgsGemeinde{}, places.ErrNotFound
		}
		return g, err
	})
}
