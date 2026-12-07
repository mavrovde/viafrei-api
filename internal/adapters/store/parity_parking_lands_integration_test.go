//go:build integration

package store_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
)

// plantLandAddresses plants an address of a known Land beside each of two
// of the fixture's Gemeinden, and one of no known Land, which the fixture's
// addresses may not hold, and removes them when the test ends.
func plantLandAddresses(t *testing.T, ctx context.Context) {
	t.Helper()
	o, err := pgx.Connect(ctx, db.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = o.Close(context.WithoutCancel(ctx)) }()
	if _, err := o.Exec(ctx, `insert into public.osm_addresses (osm_type, osm_id, street, house_number, postcode, place, street_norm, house_number_norm,
    place_norm, geom, source_id, extract_date, first_seen_at, last_seen_at, land)
  select 'node', 9999990000 + g.n, 'Grenzweg', g.n::text, '99999', 'Randtal', 'grenzweg', g.n::text, 'randtal',
         st_project(g.geom, 500, radians(90)), 'osm', current_date, now(), now(), k.land
  from (select x.geom, row_number() over (order by x.id) n from public.gazetteer_places x
        where x.source_id = 'bkg_gvisys' and x.kind = 'city' and x.geom is not null order by x.id limit 3) g
  join (values (1, 'nordrhein-westfalen'), (2, 'baden-wuerttemberg'), (3, 'atlantis')) k(n, land) on k.n = g.n
  where not exists (select 1 from public.osm_addresses a where a.osm_type = 'node' and a.osm_id = 9999990000 + g.n)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := context.WithoutCancel(ctx)
		o, err := pgx.Connect(ctx, db.OwnerURL)
		if err == nil {
			_, err = o.Exec(ctx, `delete from public.osm_addresses where osm_type = 'node' and osm_id between 9999990001 and 9999990003`)
			_ = o.Close(ctx)
		}
		if err != nil {
			t.Error(err)
		}
	})
}

// parkingLandsCases are the point-to-Land statements' cases over the
// planted addresses: the points of the addresses and Gemeinden, each also
// moved off, at once and alone, and no point.
func parkingLandsCases(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
	t.Helper()
	plantLandAddresses(t, ctx)
	pts := positions(t, ctx, c, `select st_y(p), st_x(p) from (
	  (select geom::geometry p from public.osm_addresses where geom is not null and land is not null order by osm_type, osm_id desc limit 10)
	  union all (select geom::geometry from public.gazetteer_places where source_id = 'bkg_gvisys' and kind = 'city' and geom is not null order by id limit 10)) x order by 1, 2`)
	var lon, lat []float64
	out := [][]any{{[]float64{}, []float64{}}, {[]float64{0}, []float64{0}}}
	for _, p := range pts {
		lon, lat = append(lon, p[1], p[1]+0.05), append(lat, p[0], p[0]+0.05)
		out = append(out, []any{[]float64{p[1]}, []float64{p[0]}})
	}
	return append(out, []any{lon, lat})
}

func init() {
	namedCases["api_parking_lands_address"] = parkingLandsCases
	namedCases["api_parking_lands_centroid"] = parkingLandsCases
}
