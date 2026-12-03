//go:build integration

package store_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/national"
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
	// The overview opens a Gemeinde by its page slug as by its id, under its
	// family alone; an unknown slug, a slug's case changed and an id with a
	// leading zero open none.
	byID := ps[slices.IndexFunc(ps, func(p places.Place) bool { return p.Name == "Quellingen" })].ID
	if p, err := st.Place(bounded(t), "vfr-quellingen", []string{"bkg_gvisys"}, nil); err != nil || p.ID != byID || p.Name != "Quellingen" || p.Kind != "municipality" {
		t.Errorf("by slug: %+v %v", p, err)
	}
	if p, err := st.Place(bounded(t), byID, []string{"bkg_gvisys"}, nil); err != nil || p.ID != byID {
		t.Errorf("by id: %+v %v", p, err)
	}
	for _, id := range []string{"vfr-quellingen-alt", "VFR-quellingen", "0" + byID} {
		if p, err := st.Place(bounded(t), id, []string{"bkg_gvisys"}, nil); !errors.Is(err, places.ErrNotFound) {
			t.Errorf("%q: %+v %v", id, p, err)
		}
	}
	if p, err := st.Place(bounded(t), "vfr-quellingen", []string{"osm"}, nil); !errors.Is(err, places.ErrNotFound) {
		t.Errorf("another family: %+v %v", p, err)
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

// TestACitysPunctualityRowNamesItsPlacePage: on Germany now's transit part, a
// kreisfreie Stadt's punctuality row (level city) names the place slug of
// its Kreis key and 000; its Land's row, a Landkreis's row, and every
// other, name none.
func TestACitysPunctualityRowNamesItsPlacePage(t *testing.T) {
	st, _ := private(t,
		`insert into public.transit_delays (observed_at, feed_ts, trip_id, stop_id, stop_sequence, delay_s, schedule_relationship, source)
		 select now() - interval '2 minutes', now() - interval '2 minutes', v.trip, v.stop, 1, v.delay, 'SCHEDULED', 'delfi_rt_tu'
		 from (values ('q-1', 'de:09163:1', 600), ('q-2', 'de:09163:2', 30), ('q-3', 'de:09187:1', 60)) v(trip, stop, delay)`,
		// a kreisfreie Stadt (its city row) and a Landkreis (its kreis row),
		// each with a slug under its Kreis key and 000: the Landkreis's row
		// names none all the same
		`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom)
		 values ('city', 'Testrosenheim', 'testrosenheim', 'bkg_gvisys', 'p-09163000', '09163000', vf_test.point(null)),
		        ('district', 'Testkreis Rosenheim', 'testkreis rosenheim', 'bkg_gvisys', 'p-09187', '09187', vf_test.point(null))`,
		`insert into public.place_slugs (ags, slug, name, assigned_at) values ('09163000', 'vfr-testrosenheim', 'Testrosenheim', now()),
		        ('09187000', 'vfr-testkreis', 'Testkreis', now())`)
	read, err := st.National(access.WithAudience(bounded(t), access.AudienceOwn), "transit", []string{"tripupdates"}, time.Now(), 72*time.Hour)
	rows := read.Rows
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range rows {
		if r.Section != national.SectionPunctuality {
			continue
		}
		got[r.Key] = "<nil>"
		if r.Slug != nil {
			got[r.Key] = *r.Slug
		}
	}
	if got["city:09163"] != "vfr-testrosenheim" || got["land:09"] != "<nil>" || got["kreis:09187"] != "<nil>" {
		t.Errorf("slugs %v", got)
	}
	for k, v := range got {
		if k != "city:09163" && v != "<nil>" {
			t.Errorf("%s names %s", k, v)
		}
	}
}
