//go:build integration

package store_test

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
)

// chargeAt is a point no fixture row is near; the plants lie north of it.
var chargeAt = geo.Point{Lat: 74.7, Lon: -19.7}

// parkingChargingSeed: a site of two points (50 and 150 kW) about 111 m
// north of chargeAt; nearer, a site with no point, a closed site and a
// site of another family; and, 2 km off, a site of one point that states
// no power.
var parkingChargingSeed = []string{
	`insert into public.charging_sites (source_feed, site_id, name, operator, geom, closed_at) values
	   ('charge_alpha', 'n1', 'Ladepark', 'RheinEnergie', st_setsrid(st_makepoint(-19.7, 74.701), 4326)::geography, null),
	   ('charge_alpha', 'n2', 'Leer', null, st_setsrid(st_makepoint(-19.7, 74.7005), 4326)::geography, null),
	   ('charge_alpha', 'n3', 'Zu', null, st_setsrid(st_makepoint(-19.7, 74.7002), 4326)::geography, now()),
	   ('charge_beta', 'n4', 'Fremd', null, st_setsrid(st_makepoint(-19.7, 74.7001), 4326)::geography, null),
	   ('charge_alpha', 'n5', null, null, st_setsrid(st_makepoint(-19.7, 74.72), 4326)::geography, null)`,
	`insert into public.charging_points (source_feed, site_id, point_key, max_power_kw, geom)
	 select s.source_feed, s.site_id, s.site_id || k, kw, s.geom
	   from public.charging_sites s
	   join (values ('n1', '-a', 50::numeric), ('n1', '-b', 150), ('n3', '-a', 22), ('n4', '-a', 300), ('n5', '-a', null)) p(site, k, kw) on p.site = s.site_id
	  where s.source_feed in ('charge_alpha', 'charge_beta') and s.site_id like 'n_'`,
}

// The nearest charging site of each site, within the radius, of the
// families asked, with a point; one row a site at most.
func TestParkingAroundReadsTheNearestCharging(t *testing.T) {
	st, pdb := private(t, parkingChargingSeed...)
	far := geo.Point{Lat: 74.719, Lon: -19.7}
	q := parking.AroundQuery{At: chargeAt, Now: time.Now(), ChargingSites: []geo.Point{chargeAt, far, {Lat: 74.8, Lon: -19.7}},
		ChargingFamilies: []string{"charge_alpha"}, ChargingRadiusM: 500}
	r, err := st.ParkingAround(bounded(t), q)
	name, op, kw := "Ladepark", "RheinEnergie", 150.0
	if err != nil || len(r.Charging) != 2 || r.Nearby != nil || r.CarParks != nil || r.Context != nil {
		t.Fatalf("read %+v %v", r, err)
	}
	got := r.Charging[0]
	got.Metres = 0
	if !reflect.DeepEqual(got, parking.ChargingRow{Site: 1, Name: &name, Operator: &op, Family: "charge_alpha", At: geo.Point{Lat: 74.701, Lon: -19.7}, MaxPowerKw: &kw}) || r.Charging[0].Metres < 100 || r.Charging[0].Metres > 125 {
		t.Errorf("nearest %+v", r.Charging[0])
	}
	if c := r.Charging[1]; c.Site != 2 || c.Name != nil || c.MaxPowerKw != nil || c.Metres > 200 {
		t.Errorf("no power %+v", c)
	}
	// Under a radius nothing lies in, and without families, none.
	q.ChargingRadiusM = 50
	if r, err = st.ParkingAround(bounded(t), q); err != nil || len(r.Charging) != 0 {
		t.Errorf("small radius %+v %v", r.Charging, err)
	}
	q.ChargingRadiusM, q.ChargingFamilies = 500, nil
	if r, err = st.ParkingAround(bounded(t), q); err != nil || r.Charging != nil {
		t.Errorf("no family %+v %v", r.Charging, err)
	}
	q.ChargingFamilies = []string{"charge_alpha"}
	fst, f := faultyOn(t, pdb.ReaderURL)
	failEach(t, fst, f, "ParkingAround", func(ctx context.Context, s *store.Store) error { _, err := s.ParkingAround(ctx, q); return err })
}

// The nearest charging site is the same found by the walk that ends at it:
// two sites at one point (the least family and key is named), nearer ones
// without a point, closed or of a family not asked, and sites everywhere
// around.
func TestTheNearestChargingIsTheSameByTheWalkThatEndsAtIt(t *testing.T) {
	seed := append(slices.Clone(parkingChargingSeed),
		`insert into public.charging_sites (source_feed, site_id, name, operator, geom, closed_at)
		 select f, 'w' || f || g, 'Säule ' || g, null, st_setsrid(st_makepoint(-19.9 + 0.013 * (g % 17), 74.6 + 0.004 * g), 4326)::geography, case when g % 7 = 0 then now() end
		   from generate_series(1, 60) g, unnest(array['charge_alpha', 'charge_beta']) f`,
		// twelve sites at each of four points, the least key in the middle of them
		`insert into public.charging_sites (source_feed, site_id, name, operator, geom)
		 select case when g % 2 = 0 then 'charge_alpha' else 'charge_beta' end, 'wcharge_t' || lpad(((g * 5 + 7) % 48)::text, 2, '0'), 'Gleich ' || g, null,
		        st_setsrid(st_makepoint(-19.2 + 0.02 * (g % 4), 74.6), 4326)::geography from generate_series(0, 47) g`,
		`insert into public.charging_points (source_feed, site_id, point_key, max_power_kw, geom)
		 select s.source_feed, s.site_id, s.site_id || k, k * 11, s.geom from public.charging_sites s, generate_series(1, 3) k
		  where s.site_id like 'wcharge%' and length(s.name) % 2 = k % 2`)
	_, cp := private(t, seed...)
	var lons, lats []float64
	for i := range 40 {
		lons, lats = append(lons, -19.95+0.0071*float64(i%31)), append(lats, 74.58+0.007*float64(i))
	}
	// The points of two sites themselves, and one far from all.
	lons, lats = append(lons, -19.7, -19.9+0.013*2, 10, -19.2, -19.18, -19.16, -19.141), append(lats, 74.701, 74.6+0.004*2, 50, 74.6, 74.6001, 74.5995, 74.6)
	var cases [][]any
	for _, fams := range [][]string{{"charge_alpha"}, {"charge_beta", "charge_alpha"}, {}} {
		for _, reach := range []float64{0, 300, 1500, 30000} {
			cases = append(cases, []any{lons, lats, reach, fams}, []any{lons[:1], lats[:1], reach, fams}, []any{[]float64{}, []float64{}, reach, fams})
		}
	}
	sameAsFrozen(t, cp, "api_parking_nearest_charging", cases, 8)
}
