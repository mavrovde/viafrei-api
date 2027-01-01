//go:build integration

package store_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// Each point has the municipality whose centre is nearest, with its district
// and its page; a point with none in reach has none. The centres are read in
// the index's own order, so a page of points costs one place a point.
func TestTheMunicipalityNearEachPoint(t *testing.T) {
	req.Covers(t, "FR-ROAD-002", "NFR-PERF-001")
	st, pdb := private(t, `insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom)
  select 'city', 'G' || g, 'g' || g, 'bkg_gvisys', 'plan-' || g, (10000000 + g)::text,
    st_setsrid(st_makepoint(6 + (g % 60) * 0.15, 47.4 + (g / 60) * 0.18), 4326)::geography
  from generate_series(1, 2400) g`,
		`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom) values ('district', 'Musterkreis', 'musterkreis', 'bkg_gvisys', 'plan-d', '10000', st_setsrid(st_makepoint(9, 50), 4326)::geography)`,
		`analyse public.gazetteer_places`)
	ctx := bounded(t)
	first, second, sea := geo.Point{Lat: 47.401, Lon: 6.15}, geo.Point{Lat: 47.58, Lon: 6.01}, geo.Point{Lat: 30, Lon: -40}
	got, err := st.MunicipalitiesNear(ctx, []geo.Point{first, sea, second}, 20000)
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if m := got[first]; m.Name != "G1" || m.AGS != "10000001" || m.ID == "" || m.Slug != nil || m.District == nil || *m.District != "Musterkreis" || m.DistanceM != 111 {
		t.Errorf("first %+v", m)
	}
	if m := got[second]; m.Name != "G60" {
		t.Errorf("second %+v", m)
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
		if _, err := tx.Exec(ctx, "prepare near(float8[], float8[], float8) as "+sql); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "explain (format json) execute near('{9.03}', '{47.73}', 20000)").Scan(&raw)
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
		_, err := s.MunicipalitiesNear(ctx, []geo.Point{first}, 20000)
		return err
	})
}
