//go:build integration

package store_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// TestAPagesPlaceIsTheLocationOfItsPoint: the place a station's or a
// charging site's page names is describeLocation's answer at the page's
// point, read by the same statements on the store: the Gemeinde the
// nearest address names, its Kreis and Regierungsbezirk, the district and
// the Land, each fact the same, and its families credited after the page's.
func TestAPagesPlaceIsTheLocationOfItsPoint(t *testing.T) {
	at := geo.Point{Lat: 51.0004, Lon: 10.0004}
	st, _ := private(t,
		`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom, closed_at)
		 values ('district', 'Kreis Lindental', 'kreis lindental', 'bkg_gvisys', 'p-09999', '09999', vf_test.point(null), null),
		        ('admin', 'Bezirk Lindental', 'bezirk lindental', 'bkg_gvisys', 'p-099', '099', vf_test.point(null), null),
		        ('city', 'Obertal', 'obertal', 'bkg_gvisys', 'p-09999003', '09999003', st_setsrid(st_makepoint(10.0104, 51.0004), 4326)::geography, null)`,
		`insert into public.osm_addresses (osm_type, osm_id, street, house_number, postcode, place, street_norm, house_number_norm, place_norm, geom, source_id, extract_date, first_seen_at, last_seen_at, land)
		 values ('node', 999999001, 'Talweg', '1', '99999', 'Obertal, Gemeinde', 'talweg', '1', 'obertal', st_setsrid(st_makepoint(10.0004, 51.0005), 4326)::geography, 'osm', current_date, now(), now(), 'Bayern')`)
	svc := features.New(features.Repositories{Register: st, Locations: st, Rules: st}, features.Settings{Language: "de"}, time.Now)
	k := access.Record{Plan: access.Plan{Name: "t", UseClass: "commercial", Tier: "standard", Scopes: []access.Scope{"places", "transit"}, Sources: every(t)}}
	want, err := svc.Location(bounded(t), k, places.LocationQuery{At: at})
	if err != nil || want.Gemeinde == nil || want.Gemeinde.Name != "Obertal" {
		t.Fatalf("the location: %+v %v", want.Gemeinde, err)
	}
	got, fams, err := svc.PageLocation(bounded(t), k, at, nil)
	if err != nil || got == nil {
		t.Fatalf("the page's place: %v", err)
	}
	facts := func(l places.Location) string {
		b, _ := json.Marshal(l)
		return string(b)
	}
	if facts(got.Location) != facts(want.Location) {
		t.Errorf("the page's place differs:\n%s\nwant\n%s", facts(got.Location), facts(want.Location))
	}
	credited := map[string]bool{}
	for _, f := range fams {
		credited[f.Source.Family] = true
	}
	if !credited["bkg_gvisys"] || !credited["osm"] {
		t.Errorf("credited %v", credited)
	}
}
