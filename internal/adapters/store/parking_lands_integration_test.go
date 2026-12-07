//go:build integration

package store_test

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// A point lies in the Land of the nearest open address within 3 km, else
// in that of the nearest open Gemeinde within 20 km, else in none; an
// address of no known Land names none.
func TestLandsAtTakesTheAddressBeforeTheGemeinde(t *testing.T) {
	st, _ := private(t,
		`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom, closed_at)
		 values ('city', 'Randtal', 'randtal', 'bkg_gvisys', 'p-05999001', '05999001', st_setsrid(st_makepoint(-5, 40), 4326)::geography, null),
		        ('city', 'Alttal', 'alttal', 'bkg_gvisys', 'p-06999001', '06999001', st_setsrid(st_makepoint(-5, 40.1), 4326)::geography, now())`,
		`insert into public.osm_addresses (osm_type, osm_id, street, house_number, postcode, place, street_norm, house_number_norm, place_norm, geom, source_id, extract_date, first_seen_at, last_seen_at, land)
		 values ('node', 999998001, 'Grenzweg', '1', '99999', 'Randtal', 'grenzweg', '1', 'randtal', st_setsrid(st_makepoint(-5, 40.001), 4326)::geography, 'osm', current_date, now(), now(), 'baden-wuerttemberg'),
		        ('node', 999998002, 'Grenzweg', '2', '99999', 'Randtal', 'grenzweg', '2', 'randtal', st_setsrid(st_makepoint(-6, 40.001), 4326)::geography, 'osm', current_date, now(), now(), 'atlantis')`)
	got, err := st.LandsAt(bounded(t), []geo.Point{
		{Lat: 40, Lon: -5},     // the address decides
		{Lat: 40.1, Lon: -5},   // only the open Gemeinde, 11 km off
		{Lat: 41, Lon: -5},     // nothing near
		{Lat: 40.001, Lon: -6}, // an address of no known Land
	})
	if err != nil || !slices.Equal(got, []string{"08", "05", "", ""}) {
		t.Errorf("lands %q (%v)", got, err)
	}
	if got, err := st.LandsAt(bounded(t), nil); err != nil || len(got) != 0 {
		t.Errorf("no point: %q (%v)", got, err)
	}
}
