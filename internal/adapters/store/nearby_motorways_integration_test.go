//go:build integration

package store_test

import (
	"fmt"
	"testing"
)

// The nearest motorways are the same from the first points of the walk:
// where the roads asked lie among them, where they do not (one road's many
// points nearer than any other's), and with fewer points than the first ones.
func TestTheNearestMotorwaysAreTheSameFromTheFirstPoints(t *testing.T) {
	points := func(road string, from, n int, lon, step string) string {
		return fmt.Sprintf(`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, geom)
		 select 58, 1, %d + g, '22.0', 'P', 1, 3, '%s', g::text, 'Punkt ' || g, st_setsrid(st_makepoint(%s + g * %s, 48.7), 4326)::geography from generate_series(1, %d) g`,
			from, road, lon, step, n)
	}
	projected := func(road string, lcd, metres, azimuth int) string {
		return fmt.Sprintf(`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, geom)
		 values (58, 1, %d, '22.0', 'P', 1, 3, '%s', '1', 'Fern', st_project(st_setsrid(st_makepoint(-30, 48.7), 4326)::geography, %d, radians(%d)))`, lcd, road, metres, azimuth)
	}
	_, cp := private(t, points("A701", 710000, 150, "9.0", "0.002"), points("A702", 720000, 40, "9.31", "0.01"), points("A703", 730000, 40, "9.0", "0.03"),
		points("A704", 740000, 1, "9.0", "0.002"), points("A705", 750000, 20, "8.2", "0.04"),
		// Around (-30, 48.7) the 64th point of the walk, on the sphere, lies
		// farther on the spheroid than the 65th: the A714 is third, not the A713.
		points("A711", 760000, 62, "-30.0", "0.0001"), points("A712", 761000, 1, "-30.0", "0.02"),
		projected("A713", 762000, 100150, 90), projected("A714", 763000, 100000, 0))
	var cases [][]any
	for i := range 40 {
		for _, most := range []int32{400, 100, 20, 1} {
			cases = append(cases, []any{8.1 + 0.05*float64(i), 48.7 + 0.003*float64(i%5), most, int32(3)}, []any{8.1 + 0.05*float64(i), 48.7, most, int32(1)})
		}
	}
	cases = append(cases, []any{-30.0, 48.7, int32(400), int32(3)}, []any{-30.0, 48.7, int32(64), int32(3)}, []any{-30.0, 48.7, int32(400), int32(4)}, []any{0.0, 0.0, int32(400), int32(8)}, []any{9.1, 48.7, int32(0), int32(3)}, []any{9.1, 48.7, int32(400), int32(0)})
	sameAsFrozen(t, cp, "api_nearby_motorways", cases, 300)
}
