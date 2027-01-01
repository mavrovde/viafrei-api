package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// parkingSitePoints is where the open parking sites of the families $1 lie,
// among the rows parkingCircles reads and by its own point of a site.
var parkingSitePoints = named("api_parking_site_points", `
select st_y(p.at), st_x(p.at)
from (select `+parkingLocation+` at from `+parkingFacilities+` f
      where f.closed_at is null and f.geom is not null and f.source_feed = any((select $1::text[])::text[])) p`, "text[]")

// ParkingSitePoints reads where every parking site of the families lies, and
// whether that is known: it is read for the questions of every place at once
// (askHeld), and not for one alone, which reads its own surroundings cheaper.
func (s *Store) ParkingSitePoints(ctx context.Context, families []string) (at []geo.Point, known bool, err error) {
	if s.placesKept == nil {
		return nil, false, nil
	}
	h := askHeld[geo.Point](ctx, s, placeAsk{name: parkingSitePoints.Name, asked: families, families: families, now: s.nowFn()}, nil)
	at, err = heldOf(ctx, s, h, func() ([]geo.Point, error) {
		return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]geo.Point, error) {
			rows, _ := runLast(ctx, tx, parkingSitePoints, families)
			return pgx.CollectRows(rows, func(r pgx.CollectableRow) (v geo.Point, err error) {
				return v, r.Scan(&v.Lat, &v.Lon)
			})
		})
	})
	return at, err == nil, err
}
