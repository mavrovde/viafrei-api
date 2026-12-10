package store

import (
	"context"
	"maps"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// roadRelated is one road's related motorways (roads.RelatedOf), each with
// the Land of the other motorway's junction there.
type roadRelated struct {
	road    string
	related []roads.Related
}

// junctionLandsByCode reads the Land of each of the LCL's German motorway
// junctions $1 (by location code), the platform's (contract_junction_land:
// the Land of the nearest municipality), as a crossing's point has it;
// empty for a junction with none.
var junctionLandsByCode = named("api_junction_lands", `
select t.lcd, coalesce(contract_junction_land(t.geom), '')
from tmc_locations t
where `+motorwayJunctions+` and t.lcd = any((select $1::int[])::int[])
order by 1`, "int[]")

// relatedIn reads every road's related motorways in tx from the points of
// every motorway (roadPointsIn) under the rule's distances reach, as the platform's motorway page lists them
// after its crossings: the national candidates (roads.RelatedCandidates)
// without the motorways each meets at an interchange (motorwayMeets, the
// platform's national interchange read, either way), except an entry
// beyond the crossing; each with the Land of the other's junction there.
// By road.
func relatedIn(ctx context.Context, tx pgx.Tx, points map[string][]roads.LCLPoint, reach roads.RelatedReach) ([]roadRelated, error) {
	cands := roads.RelatedCandidates(points, reach)
	refs := slices.Sorted(maps.Keys(points))
	res, _ := run(ctx, tx, motorwayMeets, refs, float64(roads.InterchangeNameM), float64(roads.InterchangeSameM))
	crossed := map[string][]string{}
	var a, b string
	if _, err := pgx.ForEachRow(res, []any{&a, &b}, func() error {
		crossed[a] = append(crossed[a], b)
		crossed[b] = append(crossed[b], a)
		return nil
	}); err != nil {
		return nil, err
	}
	var (
		out   []roadRelated
		codes []int
	)
	for _, road := range slices.Sorted(maps.Keys(cands)) {
		r := roads.RelatedOf(cands[road], crossed[road])
		codes = append(codes, roads.RelatedThere(r)...)
		out = append(out, roadRelated{road: road, related: r})
	}
	lands := map[int]string{}
	var (
		code int
		land string
	)
	res, _ = run(ctx, tx, junctionLandsByCode, codes)
	if _, err := pgx.ForEachRow(res, []any{&code, &land}, func() error {
		lands[code] = land
		return nil
	}); err != nil {
		return nil, err
	}
	for _, r := range out {
		roads.RelatedLands(r.related, lands)
	}
	return out, nil
}

// readRelated reads every road's related motorways, whatever a key may read.
func (s *Store) readRelated(ctx context.Context) ([]roadRelated, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]roadRelated, error) {
		points, err := roadPointsIn(ctx, tx)
		if err != nil {
			return nil, err
		}
		return relatedIn(ctx, tx, points, s.reach.Related)
	})
}

// motorwayRelated is road's related motorways, from the snapshot kept with
// the road shapes when it is on (KeepRoads), a copy the caller may change.
func (s *Store) motorwayRelated(ctx context.Context, road string) ([]roads.Related, error) {
	var (
		all []roadRelated
		err error
	)
	if s.roads.ttl <= 0 {
		all, err = s.readRelated(ctx)
	} else {
		all, err = s.related.get(ctx, s.nowFn, s.readRelated)
	}
	if err != nil {
		return nil, err
	}
	for _, r := range all {
		if r.road == road {
			return slices.Clone(r.related), nil
		}
	}
	return nil, nil
}
