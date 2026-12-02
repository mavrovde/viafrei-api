//go:build integration

package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// speedAlongSeed is the A98 of exitsSeed (lone points, each a segment of
// itself) with a chain of two more points east of them, 0.1° apart, and
// cameras: official ones 445 m off the chain's segment (in) and 556 m off
// it (out), one 400 m from Weil am Rhein's lone point (in), a closed one
// (out) and an announced check that is over (out); OpenStreetMap's on the
// segment, one in a Gemeinde an official fixed camera covers (cut), and one
// far away (out).
var speedAlongSeed = []string{exitsSeed[0],
	`insert into public.autobahn_roads (road) values ('A98') on conflict do nothing`,
	`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, pos_off_lcd, geom) values
	 (58, 1, 980010, '22.0', 'P', 1, 3, 'A98', '10', 'Ostkreuz', 980011, vf_test.point(st_setsrid(st_makepoint(9.00, 47.5), 4326))),
	 (58, 1, 980011, '22.0', 'P', 1, 3, 'A98', '11', 'Ostende', null, vf_test.point(st_setsrid(st_makepoint(9.10, 47.5), 4326)))`,
	`insert into public.gazetteer_places (source_id, external_id, kind, name, name_norm, admin_code, geom, population)
	 values ('bkg_gvisys', 'g-ost', 'city', 'Ostgemeinde', 'ostgemeinde', '08999001', st_setsrid(st_makepoint(9.02, 47.5), 4326), 1000),
	        ('bkg_gvisys', 'g-west', 'city', 'Westgemeinde', 'westgemeinde', '08999002', st_setsrid(st_makepoint(9.09, 47.5), 4326), 1000),
	        ('bkg_gvisys', 'g-mitte', 'city', 'Mittegemeinde', 'mittegemeinde', '08999003', st_setsrid(st_makepoint(9.05, 47.51), 4326), 1000)`,
	`insert into public.speed_enforcement (source_feed, source_publisher, external_id, attribution_id, kind, geom, municipality, street, valid_from, valid_to, data_as_of, closed_at)
	 values ('speed_alpha', 'p', 'in', 'speed_alpha', 'fixed', st_setsrid(st_makepoint(9.05, 47.504), 4326), 'Ost', 'Ring', null, null, '2026-03-01', null),
	        ('speed_alpha', 'p', 'out', 'speed_alpha', 'fixed', st_setsrid(st_makepoint(9.05, 47.505), 4326), 'Ost', 'Weg', null, null, '2026-03-01', null),
	        ('speed_alpha', 'p', 'lone', 'speed_alpha', 'measuring_site', st_setsrid(st_makepoint(7.60, 47.5036), 4326), 'Weil', 'Gasse', null, null, '2024-03-01', null),
	        ('speed_alpha', 'p', 'closed', 'speed_alpha', 'fixed', st_setsrid(st_makepoint(9.05, 47.5), 4326), 'Ost', 'Alt', null, null, '2026-03-01', now()),
	        ('speed_alpha', 'p', 'over', 'speed_alpha', 'mobile_announced', st_setsrid(st_makepoint(9.06, 47.5), 4326), 'Ost', 'Vorbei', '2026-03-01', '2026-03-02', '2026-03-01', null),
	        ('speed_alpha', 'p', 'cover', 'speed_alpha', 'fixed', st_setsrid(st_makepoint(9.091, 47.51), 4326), 'West', 'Ecke', null, null, '2026-03-01', null)`,
	`insert into public.osm_speed_cameras (osm_id, geom, name, extract_date, last_seen_at)
	 values (11, st_setsrid(st_makepoint(9.03, 47.5), 4326), 'Blitzer Ost', '2026-03-01', now()),
	        (12, st_setsrid(st_makepoint(9.085, 47.5), 4326), 'Blitzer West', '2026-03-01', now()),
	        (13, st_setsrid(st_makepoint(9.03, 47.6), 4326), 'Blitzer fern', '2026-03-01', now())`,
}

// Along a motorway the speed read takes every location within 500 m of a
// segment of its line, official and OpenStreetMap's alike, by the circle's
// rules and order, under the same regional cut; the road's junctions come
// with them. A road with no line reads none.
func TestSpeedAlongReadsTheCorridorOfTheLine(t *testing.T) {
	st, pdb := private(t, speedAlongSeed...)
	fams := []string{"speed_alpha", "osm_speed_cameras"}
	q := roads.SpeedAlongQuery{Road: "A98", Today: time.Date(2026, 3, 30, 0, 0, 0, 0, time.UTC), Limit: 10}
	got, err := st.SpeedAlong(bounded(t), q, fams)
	if err != nil {
		t.Fatal(err)
	}
	streets := func(cs []roads.SpeedCamera) (out []string) {
		for _, c := range cs {
			out = append(out, *c.Street+"|"+c.Kind)
		}
		return out
	}
	// the covering camera 9.091/47.51 lies 1.1 km off the line: not listed,
	// though its Gemeinde is cut; the official cameras at 9.05 lie in
	// Mittegemeinde, so Ostgemeinde's OSM camera stays and Westgemeinde's goes
	if want := []string{"Ring|fixed", "Gasse|measuring_site"}; !slices.Equal(streets(got.Official), want) || got.OfficialTotal != 2 {
		t.Errorf("official %v (%d), want %v", streets(got.Official), got.OfficialTotal, want)
	}
	if len(got.Official) == 2 && (got.Official[1].StaleYear == nil || *got.Official[1].StaleYear != 2024 || got.Official[0].Location == nil) {
		t.Errorf("columns %+v", got.Official)
	}
	if len(got.OSM) != 1 || got.OSM[0].ID != "osm:node11" || got.OSMTotal != 1 || *got.OSM[0].LocationText != "Blitzer Ost" {
		t.Errorf("osm %+v (%d)", got.OSM, got.OSMTotal)
	}
	if len(got.Exits) == 0 {
		t.Errorf("no exits")
	}
	// the limit cuts each block, the totals stay
	q.Limit = 1
	if got, err = st.SpeedAlong(bounded(t), q, fams); err != nil || len(got.Official) != 1 || got.OfficialTotal != 2 {
		t.Errorf("limit %+v %v", got, err)
	}
	// a family not read is not listed, and cuts nothing
	q.Limit = 10
	if got, err = st.SpeedAlong(bounded(t), q, fams[1:]); err != nil || len(got.Official) != 0 || got.OSMTotal != 2 {
		t.Errorf("osm only %+v %v", got, err)
	}
	// nothing read: no junctions
	if got, err = st.SpeedAlong(bounded(t), q, []string{"x"}); err != nil || got.OSMTotal+got.OfficialTotal != 0 || got.Exits != nil {
		t.Errorf("none %+v %v", got, err)
	}
	if got, err = st.SpeedAlong(bounded(t), roads.SpeedAlongQuery{Road: "A1000", Today: q.Today, Limit: 10}, fams); err != nil || got.Official != nil {
		t.Errorf("no line %+v %v", got, err)
	}
	// Every statement of the read failing fails it: the road's line, each
	// block, the Gemeinden the official lists cover, and the junctions.
	fst, f := faultyOn(t, pdb.ReaderURL)
	call := func(ctx context.Context, s *store.Store) error {
		_, err := s.SpeedAlong(ctx, q, fams)
		return err
	}
	failEnds(t, fst, f, "SpeedAlong", call)
	for _, name := range []string{"api_road_points", "api_speed_official_along", "api_speed_official_cells", "api_speed_osm_along", "api_motorway_exits_warm"} {
		t.Run(name, func(t *testing.T) {
			f.armNamed(name)
			ctx, cancel := context.WithTimeout(context.Background(), testBound)
			defer cancel()
			err := call(ctx, fst)
			fired := f.hasFired()
			f.arm(0)
			if !fired || err == nil {
				t.Errorf("%s failed (%v) and the read answered %v", name, fired, err)
			}
		})
	}
}
