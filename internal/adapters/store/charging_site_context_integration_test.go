//go:build integration

package store_test

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// siteContextAt is a charging site's point far from every fixture place.
var siteContextAt = geo.Point{Lat: 46.0, Lon: 3.0}

// siteContextSeed are the places a page at siteContextAt names or does not:
// six open keyed Gemeinden at growing distances (one without a slug, the
// sixth weighed like the others), one past 20 km, a closed one and a GeoNames
// city nearer than all; and the junctions of a motorway: the nearest named
// one 1.1 km off, a farther one, and nearer still a point that is no
// junction, an unnamed junction and a junction of a federal road.
var siteContextSeed = []string{
	`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, population, geom, closed_at)
	 values ('city', 'Ctx Stadt', 'ctx stadt', 'bkg_gvisys', 'ctx-1', '99200001', 9000, 'SRID=4326;POINT(3.01 46.0)', null),
	        ('city', 'Ctx Dorf', 'ctx dorf', 'bkg_gvisys', 'ctx-2', '99200002', 900, 'SRID=4326;POINT(3.02 46.0)', null),
	        ('city', 'Ctx Drei', 'ctx drei', 'bkg_gvisys', 'ctx-3', '99200003', 900, 'SRID=4326;POINT(3.03 46.0)', null),
	        ('city', 'Ctx Vier', 'ctx vier', 'bkg_gvisys', 'ctx-4', '99200004', 900, 'SRID=4326;POINT(3.04 46.0)', null),
	        ('city', 'Ctx Fuenf', 'ctx fuenf', 'bkg_gvisys', 'ctx-5', '99200005', 900, 'SRID=4326;POINT(3.05 46.0)', null),
	        ('city', 'Ctx Sechs', 'ctx sechs', 'bkg_gvisys', 'ctx-6', '99200006', 900, 'SRID=4326;POINT(3.06 46.0)', null),
	        ('city', 'Ctx Fern', 'ctx fern', 'bkg_gvisys', 'ctx-7', '99200007', 900, 'SRID=4326;POINT(3.3 46.0)', null),
	        ('city', 'Ctx Zu', 'ctx zu', 'bkg_gvisys', 'ctx-8', '99200008', 900, 'SRID=4326;POINT(3.001 46.0)', now()),
	        ('city', 'Ctx Geonames', 'ctx geonames', 'geonames', 'ctx-9', '99200009', 900, 'SRID=4326;POINT(3.001 46.0)', null)`,
	`insert into public.place_slugs (ags, slug, name, assigned_at) values ('99200001', 'ctx-stadt', 'x', now())`,
	`insert into public.autobahn_roads (road) values ('A990') on conflict do nothing`,
	`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, geom) values
	 (58, 1, 990010, '22.0', 'P', 1, 3, 'A990', '7', 'Ctx Nord', vf_test.point(st_setsrid(st_makepoint(3.0, 46.01), 4326))),
	 (58, 1, 990011, '22.0', 'P', 1, 3, 'A990', '8', 'Ctx Weiter', vf_test.point(st_setsrid(st_makepoint(3.0, 46.02), 4326))),
	 (58, 1, 990012, '22.0', 'P', 3, 3, 'A990', null, 'Ctx Rastplatz', vf_test.point(st_setsrid(st_makepoint(3.0, 46.001), 4326))),
	 (58, 1, 990013, '22.0', 'P', 1, 3, 'A990', '6', null, vf_test.point(st_setsrid(st_makepoint(3.0, 46.002), 4326))),
	 (58, 1, 990014, '22.0', 'P', 1, 3, 'B990', '1', 'Ctx Bundes', vf_test.point(st_setsrid(st_makepoint(3.0, 46.003), 4326)))`,
}

func TestAChargingSitesPageReadsItsTownCandidatesAndNearestJunction(t *testing.T) {
	st, cp := private(t)
	ownerExec(t, cp, siteContextSeed...)
	gaz, lcl := []string{"bkg_gvisys"}, []string{"bast_lcl"}
	towns, exit, err := st.ChargingSiteContext(bounded(t), siteContextAt, gaz, lcl)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range towns {
		slug := "-"
		if c.Slug != nil {
			slug = *c.Slug
		}
		got = append(got, fmt.Sprintf("%s/%s/%s/%.0f", c.AGS, c.Name, slug, c.DistanceM/100))
	}
	// Nearest first, every one within 20 km; distances in hundreds of metres.
	if want := []string{"99200001/Ctx Stadt/ctx-stadt/8", "99200002/Ctx Dorf/-/15", "99200003/Ctx Drei/-/23", "99200004/Ctx Vier/-/31", "99200005/Ctx Fuenf/-/39", "99200006/Ctx Sechs/-/46"}; !slices.Equal(got, want) {
		t.Errorf("towns %v", got)
	}
	// The town the page names among them (energy.TownOf).
	city := "Ctx-Stadt"
	if town := energy.TownOf(&city, towns); town == nil || town.AGS != "99200001" || *town.Slug != "ctx-stadt" {
		t.Errorf("town %+v", town)
	}
	if exit == nil || exit.Road != "A990" || exit.JunctionNo == nil || *exit.JunctionNo != "7" || exit.Name != "Ctx Nord" || exit.DistanceM != 1112 {
		t.Errorf("exit %+v", exit)
	}
	// Each family gates its half; none read where neither is held.
	if towns, exit, err := st.ChargingSiteContext(bounded(t), siteContextAt, nil, lcl); err != nil || len(towns) != 0 || exit == nil {
		t.Errorf("no gazetteer: %v %+v %v", towns, exit, err)
	}
	if towns, exit, err := st.ChargingSiteContext(bounded(t), siteContextAt, gaz, []string{"osm"}); err != nil || len(towns) != 6 || exit != nil {
		t.Errorf("no list: %v %+v %v", towns, exit, err)
	}
	// Past 3 km no junction, past 20 km no town.
	far := geo.Point{Lat: 46.0, Lon: 3.6}
	if towns, exit, err := st.ChargingSiteContext(bounded(t), far, gaz, lcl); err != nil || len(towns) != 0 || exit != nil {
		t.Errorf("far: %v %+v %v", towns, exit, err)
	}
}

func TestAChargingSitesPageFailsOnEachStatement(t *testing.T) {
	_, pdb := private(t, siteContextSeed...)
	fst, f := faultyOn(t, pdb.ReaderURL)
	failEach(t, fst, f, "ChargingSiteContext", func(ctx context.Context, s *store.Store) error {
		_, _, err := s.ChargingSiteContext(ctx, siteContextAt, []string{"bkg_gvisys"}, []string{"bast_lcl"})
		return err
	})
}
