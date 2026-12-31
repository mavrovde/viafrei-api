package store

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// lorryPlace are the platform's lorry place statements, one a network
// (roads.LorryPlaceNetworks), over the network's live relation: $1 lon,
// $2 lat, $3 the radius, $4 how many named restrictions a group lists, $5
// the coverage distance, $6 the lorry families that may answer, in the
// order the answer names them, and for the city network $7, those of them
// with rows in it. One row: whether
// the network covers the point, its kinds, groups, named restrictions and
// priority sections (jsonb, as the platform aggregates them), the city
// network's covering families and every lorry file's read instant. Their
// text is the platform's (road_lorry_sql.go) with each row projection
// written out.
var lorryPlace = func() map[string]stmt {
	out := map[string]stmt{}
	for _, n := range roads.LorryPlaceNetworks {
		types := []string{"float8", "float8", "float8", "int", "float8", "text[]"}
		if n == roads.LorryCityNetwork {
			types = append(types, "text[]")
		}
		out[n] = named("api_lorry_place_"+n, lorryPlaceSQL[n], types...)
	}
	return out
}()

// lorryLongNear is the long-lorry network's roads within $3 metres of ($1
// lon, $2 lat), of the families $5, each with its sections there and the
// nearest one's distance, nearest first, at most $4 (LORRY_LONG_NEAR).
var lorryLongNear = named("api_lorry_long_near", lorryLongNearSQL, "float8", "float8", "float8", "int", "text[]")

// PlaceLorry reads the lorry facts around at over families: each network's
// statement and the long-lorry roads', in one read, which is held (askHeld):
// the networks change by the week, and a place is asked in every language.
func (s *Store) PlaceLorry(ctx context.Context, at geo.Point, families []string) (roads.PlaceLorryFacts, error) {
	out, err := heldOne(ctx, s, placeAsk{name: "api_lorry_place", asked: []any{at, families}, families: families, now: s.nowFn(), checked: true},
		func(ctx context.Context) (roads.PlaceLorryFacts, error) { return s.placeLorry(ctx, at, families) })
	// The answer writes a restriction's translation beside it.
	out.Networks = slices.Clone(out.Networks)
	for i := range out.Networks {
		out.Networks[i].Restrictions = slices.Clone(out.Networks[i].Restrictions)
	}
	return out, err
}

func (s *Store) placeLorry(ctx context.Context, at geo.Point, families []string) (roads.PlaceLorryFacts, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (roads.PlaceLorryFacts, error) {
		out := roads.PlaceLorryFacts{Networks: make([]roads.PlaceLorry, 0, len(roads.LorryPlaceNetworks))}
		var calls []call
		for _, n := range roads.LorryPlaceNetworks {
			args := []any{at.Lon, at.Lat, float64(roads.LorryPlaceRadiusM), roads.LorryPlaceNamed, float64(roads.LorryPlaceCoverageM), families}
			if n == roads.LorryCityNetwork {
				args = append(args, roads.LorryFamiliesOf(n, families))
			}
			calls = append(calls, call{lorryPlace[n], args})
		}
		calls = append(calls, call{lorryLongNear, []any{at.Lon, at.Lat, float64(roads.LorryLongNearM), roads.LorryLongNearMax, families}})
		err := runAll(ctx, tx, calls, true, func(i int, rows pgx.Rows) (err error) {
			if i < len(roads.LorryPlaceNetworks) {
				p := roads.PlaceLorry{Network: roads.LorryPlaceNetworks[i]}
				// zones: stored, never shown (the platform's ruling); read and
				// left.
				var zones any
				err = oneRow{rows}.Scan(&p.Covered, &p.Kinds, &p.Groups, &p.Restrictions, &p.Priority, &zones, &p.CoveredFamilies, &p.Reads)
				out.Networks = append(out.Networks, p)
				return err
			}
			out.Long, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.LorryLongRoad, error) {
				var l roads.LorryLongRoad
				err := r.Scan(&l.Road, &l.Family, &l.Segments, &l.NearestM)
				return l, err
			})
			return err
		})
		return out, err
	})
}
