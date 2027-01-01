//go:build integration

package store_test

import (
	"maps"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// A point's municipality is read once for every place that asks for it and
// answers as a read does: with others beside it, where there is none, at one
// moment, until a source's data move.
func TestAHeldMunicipalityIsTheOneAReadFinds(t *testing.T) {
	req.Covers(t, "FR-ROAD-002", "NFR-PERF-001")
	st, cp := private(t, `insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom)
  select 'city', 'G' || g, 'g' || g, 'bkg_gvisys', 'plan-' || g, (10000000 + g)::text,
    st_setsrid(st_makepoint(6 + (g % 60) * 0.15, 47.4 + (g / 60) * 0.18), 4326)::geography
  from generate_series(1, 2400) g`,
		`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom) values ('district', 'Musterkreis', 'musterkreis', 'bkg_gvisys', 'plan-d', '10000', st_setsrid(st_makepoint(9, 50), 4326)::geography)`,
		`insert into public.osm_addresses (osm_type, osm_id, street, house_number, street_norm, house_number_norm, place, place_norm, geom, source_id, extract_date, first_seen_at, last_seen_at)
  values ('node', 99880001, 'Am Rand', '1', 'am rand', '1', 'G70', 'g70', st_setsrid(st_makepoint(7.63, 47.58), 4326)::geography, 'osm', current_date, now(), now())`,
		`analyse public.gazetteer_places`)
	held := storeWith(t, cp.ReaderURL).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2).
		WithPointReads(1000, time.Hour).WithKeptRoom(1000, 16<<20, 50)
	const address, centre = "api_town_near_each", "api_municipality_near_each"
	count, fams := newStatementCounter(t, lapped(t), cp, address, centre), []string{"bkg_gvisys", "osm"}
	vs, err := held.FreshnessVersions(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	first, second, edge, sea := geo.Point{Lat: 47.401, Lon: 6.15}, geo.Point{Lat: 47.58, Lon: 6.01}, geo.Point{Lat: 47.58, Lon: 7.63}, geo.Point{Lat: 30, Lon: -40}
	check := func(name string, runs int64, maxM float64, families []string, at ...geo.Point) {
		t.Helper()
		want, err := st.MunicipalitiesNear(bounded(t), at, maxM, families)
		if err != nil {
			t.Fatal(err)
		}
		before := count.read()
		got, err := held.MunicipalitiesNear(provenance.WithVersions(bounded(t), vs), at, maxM, families)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, %v, want %+v", name, got, err, want)
		}
		if ran := since(before, count.read()); ran[address].calls != runs || ran[centre].calls != runs {
			t.Errorf("%s: read %d and %d times, want %d", name, ran[address].calls, ran[centre].calls, runs)
		}
	}
	check("first", 1, 20000, fams, first, sea, edge)
	check("again, in another order", 0, 20000, fams, edge, first, sea)
	check("one beside those held", 1, 20000, fams, sea, second, first)
	check("all held", 0, 20000, fams, first, second, edge, sea)
	check("within another distance", 1, 50, fams, first)
	check("without the addresses", 1, 20000, fams[:1], edge)
	check("a point twice", 1, 20000, fams, geo.Point{Lat: 47.6, Lon: 6.2}, geo.Point{Lat: 47.6, Lon: 6.2})
	vs.Families = maps.Clone(vs.Families)
	vs.Families["bkg_gvisys"] = "moved@1"
	check("a source moved", 1, 20000, fams, first, edge)

	// The pages of many places ask at one moment, each for points of its own too.
	all := []geo.Point{{Lat: 47.9, Lon: 7}, {Lat: 47.9, Lon: 7.3}, {Lat: 47.9, Lon: 7.6}, {Lat: 47.9, Lon: 7.9}}
	want, err := st.MunicipalitiesNear(bounded(t), all, 20000, fams)
	if err != nil || len(want) != len(all) {
		t.Fatal(want, err)
	}
	var wg sync.WaitGroup
	for i := range 20 {
		ctx := provenance.WithVersions(bounded(t), vs)
		wg.Go(func() {
			at := []geo.Point{all[i%4], all[(i+1)%4], all[(i+2)%4]}
			got, err := held.MunicipalitiesNear(ctx, at, 20000, fams)
			if err != nil || len(got) != 3 {
				t.Errorf("%+v %v", got, err)
			}
			for p, m := range got {
				if !reflect.DeepEqual(m, want[p]) {
					t.Errorf("%v: %+v, want %+v", p, m, want[p])
				}
			}
		})
	}
	wg.Wait()
	check("after them", 0, 20000, fams, all...)
}
