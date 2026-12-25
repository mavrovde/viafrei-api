//go:build integration

package store_test

import (
	"testing"
)

// The Land of a place with no junction near it is the same when the junction
// is looked for no farther than the nearest in metres lies on the plane: far
// north, where a degree of longitude is a third of one of latitude, so that
// the two nearest are seldom one, between points at one distance, and at two
// points of one place.
func TestTheLandOfAPlaceFarFromAJunctionIsTheSame(t *testing.T) {
	grid := `from generate_series(0, 63) g cross join lateral (select st_setsrid(st_makepoint(-20 + 0.75 * (g % 8), 72 + 0.5 * (g / 8)), 4326)::geography p) p`
	_, cp := private(t,
		`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, geom)
		 select 58, 1, 800000 + g, '22.0', 'P', 1, 3, 'A801', g::text, 'Punkt ' || g, p.p `+grid,
		`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, geom)
		 select 58, 1, 799000 + g, '22.0', 'P', 1, 3, 'A802', g::text, 'Punkt ' || g, p.p `+grid+` where g % 5 = 0`,
		`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, population, geom)
		 select 'city', 'Ort ' || g, 'ort ' || g, 'bkg_gvisys', 'edge-' || g, lpad((1 + (g * 5) % 16)::text, 2, '0') || '999' || lpad(g::text, 3, '0'), 5000, p.p `+grid)
	var cases [][]any
	for i := range 24 {
		for k := range 14 {
			lat, lon := 71.6+0.19*float64(i), -20.6+0.47*float64(k)
			cases = append(cases, []any{lat, lon, 0.0}, []any{lat, lon, 9000.0})
		}
	}
	for i := range 7 { // halfway between two points and among four
		cases = append(cases, []any{72.0, -19.625 + 0.75*float64(i), 1000.0}, []any{72.25 + 0.5*float64(i), -20.0, 1000.0}, []any{72.25, -19.625 + 0.75*float64(i), 1000.0})
	}
	cases = append(cases, []any{0.0, 0.0, 1000.0}, []any{-60.0, 170.0, 1000.0}, []any{52.5, 13.4, 100000.0})
	sameAsFrozen(t, cp, "api_states_near", cases, 600)
}
