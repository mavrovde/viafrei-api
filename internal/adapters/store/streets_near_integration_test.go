//go:build integration

package store_test

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// streetsSeed plants open addresses around (-25, 72): Lindenufer 40 m and
// Seeweg 80 m east of the first point, a closed address nearer, and Fernweg
// 400 m from the second point. Every address names its street (the
// schema's osm_addresses.street is not null).
var streetsSeed = `insert into public.osm_addresses (osm_type, osm_id, street, house_number, street_norm, house_number_norm, postcode, place, place_norm, geom, extract_date, closed_at) values
   ('node', 9401, 'Lindenufer', '1', 'lindenufer', '1', null, 'Seeort', 'seeort', st_setsrid(st_makepoint(-24.99883, 72), 4326)::geography, '2026-11-01', null),
   ('node', 9402, 'Seeweg', '2', 'seeweg', '2', null, 'Seeort', 'seeort', st_setsrid(st_makepoint(-24.99767, 72), 4326)::geography, '2026-11-01', null),
   ('node', 9403, 'Altweg', '3', 'altweg', '3', null, 'Seeort', 'seeort', st_setsrid(st_makepoint(-24.99942, 72), 4326)::geography, '2026-11-01', now()),
   ('node', 9405, 'Fernweg', '5', 'fernweg', '5', null, 'Seeort', 'seeort', st_setsrid(st_makepoint(-25, 72.0036), 4326)::geography, '2026-11-01', null)`

// TestTheNearestStreetOfEachPointIsRead: each point gets the street of the
// nearest open address that names one within the metres asked, by its key,
// as the platform's road card reads it (STREET_NEAR_EACH_SQL); a point with
// none in reach has no row, and nothing asked reads nothing.
func TestTheNearestStreetOfEachPointIsRead(t *testing.T) {
	st, _ := private(t, streetsSeed)
	got, err := st.StreetsNear(bounded(t), []string{"a", "b"}, []geo.Point{{Lat: 72, Lon: -25}, {Lat: 72, Lon: -25}}, 150)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"a": "Lindenufer", "b": "Lindenufer"}; !maps.Equal(got, want) {
		t.Errorf("near %v, want %v", got, want)
	}
	got, err = st.StreetsNear(bounded(t), []string{"far"}, []geo.Point{{Lat: 72, Lon: -25}}, 30)
	if err != nil || len(got) != 0 {
		t.Errorf("out of reach %v %v", got, err)
	}
	got, err = st.StreetsNear(bounded(t), []string{"fern"}, []geo.Point{{Lat: 72.0036, Lon: -25.0001}}, 150)
	if err != nil || got["fern"] != "Fernweg" {
		t.Errorf("fern %v %v", got, err)
	}
	got, err = st.StreetsNear(bounded(t), nil, nil, 150)
	if err != nil || len(got) != 0 {
		t.Errorf("nothing asked %v %v", got, err)
	}
}

// TestTheNamesNearAPointAreRead: of the words asked, an open address's street
// within the metres of a street, and a quarter within those of a place, by
// their published spelling; none farther, closed, of another kind or not asked.
func TestTheNamesNearAPointAreRead(t *testing.T) {
	st, _ := private(t, streetsSeed, `insert into public.gazetteer_places (kind, name, name_norm, geom, source_id, external_id, closed_at) values
   ('city', 'Süderkoog', 'suderkoog', st_setsrid(st_makepoint(-25, 72.05), 4326)::geography, 'geonames', 'names-near-1', null),
   ('city', 'Fernkoog', 'fernkoog', st_setsrid(st_makepoint(-25, 73), 4326)::geography, 'geonames', 'names-near-2', null),
   ('city', 'Altkoog', 'altkoog', st_setsrid(st_makepoint(-25, 72.05), 4326)::geography, 'geonames', 'names-near-3', now()),
   ('stop', 'Haltkoog', 'haltkoog', st_setsrid(st_makepoint(-25, 72.05), 4326)::geography, 'geonames', 'names-near-4', null)`)
	got, err := st.NamesNear(bounded(t), translation.Point{Lat: 72, Lon: -25}, []string{"Lindenufer", "Altweg", "Fernweg", "Süderkoog", "Fernkoog", "Altkoog", "Haltkoog"}, 150, 10000)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"Lindenufer", "Süderkoog"}) {
		t.Errorf("near %q", got)
	}
}

// TestTheNearestStreetIsReadInTheIndexDistanceOrder: each point's nearest
// street is read by the open addresses' partial index in its distance
// order (osm_addresses_geom_gist, an Order By on the index scan), so each
// lateral probe stops at its first row. 6 000 addresses are planted on a
// grid about 50 m apart and analysed.
func TestTheNearestStreetIsReadInTheIndexDistanceOrder(t *testing.T) {
	var sql string
	for _, s := range store.NamedReads() {
		if s.Name == "api_street_near_each" {
			sql = s.SQL
		}
	}
	if sql == "" {
		t.Fatal("no api_street_near_each")
	}
	_, pdb := private(t, `insert into public.osm_addresses (osm_type, osm_id, street, house_number, street_norm, house_number_norm, postcode, place, place_norm, geom, extract_date)
  select 'node', 950000 + g, 'Gitterweg ' || (g / 100), (g % 100)::text, 'gitterweg ' || (g / 100), (g % 100)::text, null, 'Gitter', 'gitter',
    st_setsrid(st_makepoint(-30 + (g % 100) * 0.0015, 70 + (g / 100) * 0.00045), 4326)::geography, '2026-11-01'
  from generate_series(1, 6000) g`, `analyse public.osm_addresses`)
	ctx := bounded(t)
	conn, err := pgx.Connect(ctx, pdb.ReaderURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var raw []byte
	err = pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "prepare sn(text[], float8[], float8[], float8) as "+sql); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "explain (format json) execute sn('{a,b}', '{-29.9,-29.95}', '{70.01,70.02}', 150)").Scan(&raw)
	})
	if err != nil {
		t.Fatal(err)
	}
	var plan any
	if err := json.Unmarshal(raw, &plan); err != nil {
		t.Fatal(err)
	}
	if !planOrderedBy(plan, "osm_addresses_geom_gist") {
		t.Errorf("the nearest street is not read in the index's distance order:\n%s", raw)
	}
}
