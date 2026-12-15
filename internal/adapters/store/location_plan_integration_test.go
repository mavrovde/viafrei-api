//go:build integration

package store_test

import (
	"encoding/json"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestTheNearestGemeindeIsReadInTheIndexDistanceOrder (#391): the nearest
// Gemeinde within 50 km is read by the Gemeinden index in its distance order
// (an Order By on the index scan), so the scan stops at the first row
// whatever the radius. Joined from the point's row, the radius was a box
// read and a sort, every Gemeinde within it read. 2 400 Gemeinden are
// planted on a grid over Germany (about 14 km apart, sparser than the BKG's
// 10 800, which keeps the seed inside TST-012's bound) and analysed: a box of
// 50 km then holds about forty of them, the nearest-first scan one.
func TestTheNearestGemeindeIsReadInTheIndexDistanceOrder(t *testing.T) {
	req.Covers(t, "NFR-PERF-001")
	var sql string
	for _, s := range store.NamedReads() {
		if s.Name == "api_location_gemeinde" {
			sql = s.SQL
		}
	}
	if sql == "" {
		t.Fatal("no api_location_gemeinde")
	}
	_, pdb := private(t, `insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom)
  select 'city', 'G' || g, 'g' || g, 'bkg_gvisys', 'plan-' || g, (10000000 + g)::text,
    st_setsrid(st_makepoint(6 + (g % 60) * 0.15, 47.4 + (g / 60) * 0.18), 4326)::geography
  from generate_series(1, 2400) g`, `analyse public.gazetteer_places`)
	ctx := bounded(t)
	conn, err := pgx.Connect(ctx, pdb.ReaderURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var raw []byte
	err = pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "prepare gp(text, float8, float8, float8, float8, text[]) as "+sql); err != nil {
			return err
		}
		// EXECUTE takes no bound parameters: a point between the grid's
		// towns that no address names, at the read's own reaches.
		return tx.QueryRow(ctx, "explain (format json) execute gp(null, 9.03, 47.73, 25000, 50000, '{bkg_gvisys}')").Scan(&raw)
	})
	if err != nil {
		t.Fatal(err)
	}
	var plan any
	if err := json.Unmarshal(raw, &plan); err != nil {
		t.Fatal(err)
	}
	if !planOrderedBy(plan, "gazetteer_places_bkg_city_geom_gist") {
		t.Errorf("the nearest Gemeinde is not read in the index's distance order:\n%s", raw)
	}
}

// planOrderedBy tells whether some node of a JSON plan scans the index in
// its own order (an Order By, a nearest-first scan).
func planOrderedBy(n any, index string) bool {
	switch v := n.(type) {
	case []any:
		for _, e := range v {
			if planOrderedBy(e, index) {
				return true
			}
		}
	case map[string]any:
		if v["Index Name"] == index && v["Order By"] != nil {
			return true
		}
		for _, e := range v {
			if planOrderedBy(e, index) {
				return true
			}
		}
	}
	return false
}

// TestTheNearestGemeindeIsFoundThoughTheSphereUnderstatesIt: the search is
// bounded by the nearest Gemeinde's distance on the sphere (the GiST's
// order, nearestPointBound), and the reach is tested on the spheroid, on
// which a distance along a meridian near the pole is longer; the bound's
// widening keeps that Gemeinde. Punktort lies 0.04 degrees north of the
// position at 80 degrees north (4 448 m on the sphere, about 4 456 m on the
// spheroid), Weitort twice as far.
func TestTheNearestGemeindeIsFoundThoughTheSphereUnderstatesIt(t *testing.T) {
	req.Covers(t, "NFR-PERF-001")
	st, _ := private(t, `insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom) values
  ('city', 'Punktort', 'punktort', 'bkg_gvisys', 'vfr-point-near', '99999002', st_setsrid(st_makepoint(-40.3, 80.04), 4326)::geography),
  ('city', 'Weitort', 'weitort', 'bkg_gvisys', 'vfr-point-far', '99999003', st_setsrid(st_makepoint(-40.3, 80.08), 4326)::geography)`)
	l, err := st.Location(bounded(t), places.LocationQuery{At: geo.Point{Lat: 80.0, Lon: -40.3}}, every(t))
	if err != nil || l.Municipality == nil || l.Municipality.Name != "Punktort" {
		t.Fatalf("%+v %v", l.Municipality, err)
	}
}
