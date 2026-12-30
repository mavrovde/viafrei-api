//go:build integration

package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

// corridorSeed is placesSeed with an A93 of three points through it (at the
// operator's site a1, beside the register rows r1 to r3, and at a7), its
// junctions named, and an operator site a9 22 m from the middle point.
var corridorSeed = append(slices.Clone(placesSeed),
	`insert into public.autobahn_roads (road) values ('A93') on conflict do nothing`,
	`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, pos_off_lcd, geom) values
	 (58, 1, 930001, '22.0', 'P', 1, 3, 'A93', '1', 'Hafen', 930002, vf_test.point(st_setsrid(st_makepoint(-30, 70.000899), 4326))),
	 (58, 1, 930002, '22.0', 'P', 1, 3, 'A93', '2', 'Berg', 930003, vf_test.point(st_setsrid(st_makepoint(-30, 70.0090), 4326))),
	 (58, 1, 930003, '22.0', 'P', 1, 3, 'A93', '3', 'Kai', null, vf_test.point(st_setsrid(st_makepoint(-30, 70.035973), 4326)))`,
	placeSite("charge_alpha", "a9", "Neun", "", "", "", "", "", "", "70.0092"),
	placePoint("charge_alpha", "a9", "a9k1", "XX*NEU*E1", "iec62196T2", "11", "", "", ""),
	// The register's (rank 90) copies of operator points: b1, 78 m from a1
	// (beyond the twin radius), publishes a1's first EVSE; b2, 70 m from a7,
	// publishes a7's point under its provider UUID. The copies are hidden,
	// and the kept points stand in for the register's source.
	placeSite("charge_beta", "b1", "Kopie Nord", "", "", "", "", "", "", "70.0016"),
	placePoint("charge_beta", "b1", "b1k1", "XX*QPK*E1", "iec62196T2COMBO", "150", "", "", ""),
	placeSite("charge_beta", "b2", "Kopie Kai", "", "", "", "", "", "", "70.0366"),
	placePoint("charge_beta", "b2", "b2k1", "", "iec62196T2", "11", "", "", ""),
	`update public.charging_points set provider_point_id = '0f8fad5b-d9cb-469f-a165-70867728950e' where point_key in ('a7k1', 'b2k1')`,
	`insert into public.energy_page_slugs (kind, source_feed, item_id, slug, assigned_at) values ('charging', 'charge_alpha', 'a1', 'q-park-nordhafen', now())`,
)

// Along a motorway the charging read takes the four sites nearest each
// point of its line within the radius, each once at its nearest point, the
// nearest the line first, with the search's rules; and the road's
// junctions with them.
func TestChargingCorridorReadsTheNearestSitesOfEachPoint(t *testing.T) {
	st, pdb := private(t, corridorSeed...)
	ctx := bounded(t)
	reg, err := st.ChargingRegister(ctx, []string{"charge_alpha", "charge_beta", "charge_zeta"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	recs, exits, err := st.ChargingCorridor(ctx, "A93", 500, 10, reg, now)
	if err != nil {
		t.Fatal(err)
	}
	ids := func() (out []string) {
		for _, r := range recs {
			out = append(out, r.SiteID)
		}
		return out
	}
	// r10, 100 m from the middle point, is its fifth: not read
	if want := []string{"a1", "a7", "r1", "r2", "a9", "r3"}; !slices.Equal(ids(), want) || len(exits) != 3 || exits[1].Name != "Berg" {
		t.Fatalf("read %v (%d exits), want %v", ids(), len(exits), want)
	}
	// The kept points stand in for the register's copies: by EVSE (a1) and
	// by provider UUID (a7); a site with no copy stands in for none.
	also := map[string][]string{}
	for _, r := range recs {
		also[r.SiteID] = r.AlsoFeeds
	}
	for id, want := range map[string][]string{"a1": {"charge_beta"}, "a7": {"charge_beta"}, "a9": {}} {
		if got, ok := also[id]; !ok || got == nil || !slices.Equal(got, want) {
			t.Errorf("%s stands in for %v (read %v), want %v", id, got, ok, want)
		}
	}
	if a1 := recs[0]; a1.DistanceM > 1 || len(a1.Points) != 2 || a1.Slug == nil || *a1.Slug != "q-park-nordhafen" || recs[1].Slug != nil {
		t.Errorf("a1 %+v", a1)
	}
	if r2 := recs[3]; r2.DistanceM < 18 || r2.DistanceM > 21 {
		t.Errorf("r2 at %v m", r2.DistanceM)
	}
	// the limit keeps the nearest; a road with no line reads none
	if recs, _, err = st.ChargingCorridor(ctx, "A93", 500, 2, reg, now); err != nil || !slices.Equal(ids(), []string{"a1", "a7"}) {
		t.Errorf("limit %v %v", ids(), err)
	}
	if recs, exits, err = st.ChargingCorridor(ctx, "A1000", 500, 10, reg, now); err != nil || recs != nil || exits != nil {
		t.Errorf("no line %v %v %v", recs, exits, err)
	}
	// The answer over the store: each site at its junction.
	svc := features.New(features.Repositories{Register: st, Roads: st, Charging: st, ChargingPlaces: st}, features.Settings{Language: "de"}, time.Now)
	k := access.Record{Plan: access.Plan{Name: "t", UseClass: "commercial", Tier: "standard", Sources: []string{"charge_alpha", "charge_beta", "charge_zeta", features.CorridorFamily}}}
	a, err := svc.MotorwayCharging(ctx, k, "A93", energy.HeldFilter{})
	if err != nil || len(a.Sites) == 0 || a.Sites[0].Junction == nil || a.Sites[0].Junction.Name != "Hafen" {
		t.Fatalf("answer %+v %v", a, err)
	}
	// Every statement of the read failing fails it: the road's line, the
	// corridor and the junctions.
	fst, f := faultyOn(t, pdb.ReaderURL)
	failEnds(t, fst, f, "ChargingCorridor", func(ctx context.Context, s *store.Store) error {
		_, _, err := s.ChargingCorridor(ctx, "A93", 500, 10, reg, now)
		return err
	})
	for _, name := range []string{"api_road_points", "api_charging_corridor", "api_motorway_exits_warm"} {
		t.Run(name, func(t *testing.T) {
			f.armNamed(name)
			ctx, cancel := context.WithTimeout(context.Background(), testBound)
			defer cancel()
			_, _, err := fst.ChargingCorridor(ctx, "A93", 500, 10, reg, now)
			fired := f.hasFired()
			f.arm(0)
			if !fired || err == nil {
				t.Errorf("%s failed (%v) and the read answered %v", name, fired, err)
			}
		})
	}
}
