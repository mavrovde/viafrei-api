//go:build integration

package store_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// municipalitySeed are centres in a grid, a district, and a town whose addresses
// reach a neighbour's centre.
var municipalitySeed = []string{
	`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom)
  select 'city', 'G' || g, 'g' || g, 'bkg_gvisys', 'plan-' || g, (10000000 + g)::text,
    st_setsrid(st_makepoint(6 + (g % 60) * 0.15, 47.4 + (g / 60) * 0.18), 4326)::geography
  from generate_series(1, 2400) g`,
	`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom) values ('district', 'Musterkreis', 'musterkreis', 'bkg_gvisys', 'plan-d', '10000', st_setsrid(st_makepoint(9, 50), 4326)::geography)`,
	// A town whose outskirts lie nearer to a neighbour's centre, as an address there says.
	`insert into public.osm_addresses (osm_type, osm_id, street, house_number, street_norm, house_number_norm, place, place_norm, geom, source_id, extract_date, first_seen_at, last_seen_at)
  values ('node', 99880001, 'Am Rand', '1', 'am rand', '1', 'G70', 'g70', st_setsrid(st_makepoint(7.63, 47.58), 4326)::geography, 'osm', current_date, now(), now()),
         ('node', 99880002, 'Am Rand', '2', 'am rand', '2', 'G60', 'g60', st_setsrid(st_makepoint(7.64, 47.58), 4326)::geography, 'osm', current_date, now(), now())`,
	`analyse public.gazetteer_places`,
}

// Each point has the municipality whose centre is nearest, with its district
// and its page; a point with none in reach has none. The centres are read in
// the index's own order, so a page of points costs one place a point.
func TestTheMunicipalityNearEachPoint(t *testing.T) {
	req.Covers(t, "FR-ROAD-002", "NFR-PERF-001")
	st, pdb := private(t, municipalitySeed...)
	fams := []string{"bkg_gvisys", "osm"}
	ctx := bounded(t)
	first, second, sea := geo.Point{Lat: 47.401, Lon: 6.15}, geo.Point{Lat: 47.58, Lon: 6.01}, geo.Point{Lat: 30, Lon: -40}
	got, err := st.MunicipalitiesNear(ctx, []geo.Point{first, sea, second}, 20000, fams)
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if m := got[first]; m.Name != "G1" || m.AGS != "10000001" || m.ID == "" || m.Slug != nil || m.District == nil || *m.District != "Musterkreis" || m.DistanceM != 111 {
		t.Errorf("first %+v", m)
	}
	if m := got[second]; m.Name != "G60" {
		t.Errorf("second %+v", m)
	}
	// G71's centre (7.65) is nearer to the edge of G70 (7.5): the address decides,
	// and names none that lies too far; without the addresses the centre does.
	edge, far := geo.Point{Lat: 47.58, Lon: 7.63}, geo.Point{Lat: 47.58, Lon: 7.64}
	if got, err = st.MunicipalitiesNear(ctx, []geo.Point{edge, far}, 20000, fams); err != nil || got[edge].Name != "G70" || !got[edge].Inside || got[edge].AddressFamily != "osm" ||
		got[far].Name != "G71" || got[far].Inside || got[far].AddressFamily != "" {
		t.Errorf("at the edge %+v %v", got, err)
	}
	if got, err = st.MunicipalitiesNear(ctx, []geo.Point{edge}, 20000, fams[:1]); err != nil || got[edge].Name != "G71" || got[edge].Inside {
		t.Errorf("without the addresses %+v %v", got, err)
	}
	// The one rule: a position's description names the same.
	if l, err := st.Location(ctx, places.LocationQuery{At: edge}, fams); err != nil || l.Gemeinde == nil || l.Gemeinde.Name != "G70" || !l.Gemeinde.Inside {
		t.Errorf("the description %+v %v", l.Gemeinde, err)
	}
	var sql string
	for _, s := range store.NamedReads() {
		if s.Name == "api_municipality_near_each" {
			sql = s.SQL
		}
	}
	conn, err := pgx.Connect(ctx, pdb.ReaderURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var raw []byte
	err = pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "prepare near(text[], float8[], float8[], float8, float8, text[]) as "+sql); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "explain (format json) execute near('{null}', '{9.03}', '{47.73}', 25000, 20000, '{bkg_gvisys}')").Scan(&raw)
	})
	if err != nil {
		t.Fatal(err)
	}
	var plan any
	if err := json.Unmarshal(raw, &plan); err != nil {
		t.Fatal(err)
	}
	if !planOrderedBy(plan, "gazetteer_places_bkg_city_geom_gist") {
		t.Errorf("the nearest centre is not read in the index's distance order:\n%s", raw)
	}
	fst, f := faultyOn(t, pdb.ReaderURL)
	failEach(t, fst, f, "MunicipalitiesNear", func(ctx context.Context, s *store.Store) error {
		_, err := s.MunicipalitiesNear(ctx, []geo.Point{first}, 20000, fams)
		return err
	})
}
