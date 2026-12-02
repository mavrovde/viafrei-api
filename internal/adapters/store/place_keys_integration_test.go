//go:build integration

package store_test

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// TestAPlaceNamesItsPageAndAPoiItsID: a municipality with a place page
// names its slug in the place search and as the Gemeinde of a position in
// it; one without, and a locality of it, name none; a place of interest
// answers the platform's own id.
func TestAPlaceNamesItsPageAndAPoiItsID(t *testing.T) {
	st, cp := private(t, append([]string{
		`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom)
		 values ('city', 'Quellingen', 'quellingen', 'bkg_gvisys', 'p-09998001', '09998001', st_setsrid(st_makepoint(10.2004, 51.2004), 4326)::geography),
		        ('city', 'Quellingenhof', 'quellingenhof', 'bkg_gvisys', 'p-09998002', '09998002', st_setsrid(st_makepoint(10.4004, 51.4004), 4326)::geography)`,
		`insert into public.place_slugs (ags, slug, name, assigned_at) values ('09998001', 'vfr-quellingen', 'Quellingen', now())`,
		// an address beside each, as TestAPositionLiesInAGemeindeThatNamesItsKreisAndBezirk plants one
		`insert into public.osm_addresses (osm_type, osm_id, street, house_number, postcode, place, street_norm, house_number_norm, place_norm, geom, source_id, extract_date, first_seen_at, last_seen_at, land)
		 values ('node', 999998001, 'Quellweg', '1', '99998', 'Quellingen', 'quellweg', '1', 'quellingen', st_setsrid(st_makepoint(10.2004, 51.2005), 4326)::geography, 'osm', current_date, now(), now(), 'Bayern'),
		        ('node', 999998002, 'Hofweg', '1', '99998', 'Quellingenhof', 'hofweg', '1', 'quellingenhof', st_setsrid(st_makepoint(10.4004, 51.4005), 4326)::geography, 'osm', current_date, now(), now(), 'Bayern')`,
	}, poiOrderSeed...)...)
	ps, _, err := st.Places(bounded(t), places.Query{Text: "Quellingen", Limit: 5}, []string{"bkg_gvisys"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, p := range ps {
		got[p.Name] = "<nil>"
		if p.Slug != nil {
			got[p.Name] = *p.Slug
		}
	}
	if got["Quellingen"] != "vfr-quellingen" || got["Quellingenhof"] != "<nil>" {
		t.Errorf("slugs %v", got)
	}
	l, err := st.Location(bounded(t), places.LocationQuery{At: geo.Point{Lat: 51.2004, Lon: 10.2004}}, every(t))
	if err != nil || l.Gemeinde == nil || l.Gemeinde.Slug == nil || *l.Gemeinde.Slug != "vfr-quellingen" {
		t.Errorf("gemeinde %+v %v", l.Gemeinde, err)
	}
	if l, err := st.Location(bounded(t), places.LocationQuery{At: geo.Point{Lat: 51.4004, Lon: 10.4004}}, every(t)); err != nil || l.Gemeinde == nil || l.Gemeinde.Slug != nil {
		t.Errorf("a Gemeinde without a page: %+v %v", l.Gemeinde, err)
	}
	pois, err := st.Pois(bounded(t), places.PoiQuery{Name: "Apotheke", At: &poiOrderAt, RadiusM: 2000}, []string{"osm"})
	if err != nil || len(pois) != 3 {
		t.Fatalf("%+v %v", pois, err)
	}
	for _, p := range pois {
		var want int64
		ownerOf(t, cp, `select o.id from public.osm_pois o where `+store.PoiRef("o")+` = '`+p.ID+`'`, &want)
		if p.Key != want || p.Key < 1 {
			t.Errorf("%s: id %d, want %d", p.ID, p.Key, want)
		}
	}
}
