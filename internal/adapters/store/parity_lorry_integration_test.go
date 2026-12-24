//go:build integration

package store_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// lorryFamilies are every lorry family a place answer reads, and one of
// each network alone.
func lorryFamilies() [][]string {
	every := roads.LorryFamilies()
	return [][]string{every, {"lorry_sevas_nrw", "lorry_bast_langlkw"}, {}}
}

// lorryPositions are a point of every lorry row of the fixture, each also
// moved off, and points far from any.
func lorryPositions(t *testing.T, ctx context.Context, c *pgx.Conn) [][2]float64 {
	return positions(t, ctx, c, `select st_y(p), st_x(p) from (
	  select st_pointonsurface(geom::geometry) p from public.lorry_sevas_live where geom is not null
	  union all select st_pointonsurface(geom::geometry) from public.lorry_ivm_live where geom is not null
	  union all select st_pointonsurface(geom::geometry) from public.lorry_hb_live where geom is not null
	  union all select st_pointonsurface(geom::geometry) from public.lorry_city_live where geom is not null
	  union all select st_pointonsurface(geom::geometry) from public.lorry_long_network_live where geom is not null) x order by 1, 2 limit 40`)
}

// lorryPlaceCases are the place statements' cases: every position, at the
// card's sizes and at a small radius and count, over each family set.
func lorryPlaceCases(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
	var out [][]any
	for _, p := range lorryPositions(t, ctx, c) {
		for _, fams := range lorryFamilies() {
			out = append(out, []any{p[1], p[0], float64(roads.LorryPlaceRadiusM), roads.LorryPlaceNamed, float64(roads.LorryPlaceCoverageM), fams},
				[]any{p[1], p[0], 500.0, 1, 1000.0, fams})
		}
	}
	return out
}

// lorryLongCases are the long-lorry roads' cases, alike.
func lorryLongCases(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
	var out [][]any
	for _, p := range lorryPositions(t, ctx, c) {
		for _, fams := range lorryFamilies() {
			out = append(out, []any{p[1], p[0], float64(roads.LorryLongNearM), roads.LorryLongNearMax, fams}, []any{p[1], p[0], 1000.0, 1, fams})
		}
	}
	return out
}

// lorryCityCases are lorryPlaceCases with the families of the city network.
func lorryCityCases(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
	out := lorryPlaceCases(t, ctx, c)
	for i, args := range out {
		out[i] = append(args, roads.LorryFamiliesOf(roads.LorryCityNetwork, args[5].([]string)))
	}
	return out
}

func init() {
	for _, n := range roads.LorryPlaceNetworks {
		namedCases["api_lorry_place_"+n] = lorryPlaceCases
	}
	namedCases["api_lorry_place_"+roads.LorryCityNetwork] = lorryCityCases
	namedCases["api_lorry_long_near"] = lorryLongCases
}
