package store

import (
	"context"
	"math"

	"github.com/jackc/pgx/v5"
)

// codePoint is a point to a millionth of a degree (11 cm): the location code
// list states its points to a hundred-thousandth.
type codePoint struct{ lon, lat int32 }

func codePointOf(lon, lat float64) codePoint {
	return codePoint{int32(math.Round(lon * 1e6)), int32(math.Round(lat * 1e6))}
}

// codePointSet is the points of the location code list.
type codePointSet map[codePoint]struct{}

// codePoints reads the points of the German location code list. A road
// message whose publisher gives a code and no coordinates is stored at its
// code's point, and nothing in its row says so: the point itself does, being
// one of these.
var codePoints = named("api_code_points", `
select st_x(t.geom::geometry), st_y(t.geom::geometry)
from tmc_locations t
where t.cid = 58 and t.tabcd = 1 and t.geom is not null`)

func readCodePoints(ctx context.Context, tx pgx.Tx) (codePointSet, error) {
	rows, _ := run(ctx, tx, codePoints)
	out := codePointSet{}
	var lon, lat float64
	_, err := pgx.ForEachRow(rows, []any{&lon, &lat}, func() error {
		out[codePointOf(lon, lat)] = struct{}{}
		return nil
	})
	return out, err
}

// keepCodePoints keeps a read of the list's points for as long as the road
// shapes answer (WithRoadSnapshot); it keeps none without them. A read in
// flight is not stacked beside, and handing over what was read cannot fail.
func (s *Store) keepCodePoints(ctx context.Context, set codePointSet) {
	if s.roads.ttl > 0 {
		_ = s.codes.refresh(ctx, s.nowFn, func(context.Context) ([]codePointSet, error) { return []codePointSet{set}, nil })
	}
}

// placed is a road message's point and where to say that it is a location
// code's.
type placed struct {
	lon, lat float64
	byCode   *bool
}

// markCodePlaces says of each of items whether its point is a location
// code's: from the list's points kept with the road shapes, else read in tx.
// No item reads nothing.
func (s *Store) markCodePlaces(ctx context.Context, tx pgx.Tx, items []placed) error {
	if len(items) == 0 {
		return nil
	}
	var set codePointSet
	if kept, ok := s.codes.trusted(s.nowFn); ok {
		set = kept[0]
	} else {
		var err error
		if set, err = readCodePoints(ctx, tx); err != nil {
			return err
		}
		s.keepCodePoints(ctx, set)
	}
	for _, p := range items {
		_, *p.byCode = set[codePointOf(p.lon, p.lat)]
	}
	return nil
}
