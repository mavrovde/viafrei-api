//go:build integration

package store_test

import (
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// closedGemeinde is a Gemeinde the gazetteer lists no more, twice (its newest
// row is the later closed one), under a place page slug; and a slug of a key
// the gazetteer has no row of.
var closedGemeinde = []string{
	`insert into public.gazetteer_places (source_id, external_id, kind, name, name_norm, admin_code, geom, closed_at) values
  ('bkg_gvisys', 'vfg-1', 'city', 'Altstadt', 'altstadt', '99000031', 'SRID=4326;POINT(10.1 53.1)', '2026-01-02T03:04:05Z'),
  ('bkg_gvisys', 'vfg-2', 'city', 'Altstadt (alt)', 'altstadt alt', '99000031', 'SRID=4326;POINT(10.2 53.2)', '2025-01-02T03:04:05Z')`,
	`insert into public.place_slugs (ags, slug, name, assigned_at) values ('99000031', 'vfg-altstadt', 'x', now()), ('99000032', 'vfg-nowhere', 'x', now())`,
}

// TestAPlaceTheGazetteerListsNoMoreIsReadByItsSlug: its newest closed row,
// with when it was closed; a slug of a key with no row is known and has no
// place; one nobody has is not known.
func TestAPlaceTheGazetteerListsNoMoreIsReadByItsSlug(t *testing.T) {
	st, _ := private(t, closedGemeinde...)
	p, closed, known, err := st.FormerPlace(bounded(t), "vfg-altstadt")
	if err != nil || !known || closed == nil || !closed.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) || p.Name != "Altstadt" ||
		p.Family != places.KreisFamily || p.Slug == nil || *p.Slug != "vfg-altstadt" || p.LastReported == nil || p.Location.Lat < 53 {
		t.Errorf("%+v closed %v known %v %v", p, closed, known, err)
	}
	if p, closed, known, err := st.FormerPlace(bounded(t), "vfg-nowhere"); err != nil || !known || closed != nil || p.ID != "" {
		t.Errorf("no row: %+v %v %v %v", p, closed, known, err)
	}
	if _, _, known, err := st.FormerPlace(bounded(t), "vfg-nobody"); err != nil || known {
		t.Errorf("nobody's: %v %v", known, err)
	}
}

// TestARoadIsHeldByTheListOrByAMessage: a federal road by a point of the
// list, a Land's road by one in its Land, either by a message stored on it, of
// a family asked; and without the list nothing is said of a road it would hold.
func TestARoadIsHeldByTheListOrByAMessage(t *testing.T) {
	st, pdb := private(t,
		`insert into public.gazetteer_places (source_id, external_id, kind, name, name_norm, admin_code, geom) values
  ('bkg_gvisys', 'vfr-1', 'city', 'Dorf', 'dorf', '05990001', 'SRID=4326;POINT(3.1 57.1)')`,
		`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, name, geom) values
  (58, 1, 990001, '22.0', 'P', 1, 3, 'B9901', 'Mitte', 'SRID=4326;POINT(3.1 57.1)'),
  (58, 1, 990002, '22.0', 'P', 1, 3, 'L9902', 'Mitte', 'SRID=4326;POINT(3.1 57.1)')`)
	families := []string{"roadworks_nlstbv"}
	ask := func(key, land string, held bool) {
		t.Helper()
		got, loaded, err := st.RoadHeld(bounded(t), catalogue.RoadPage{Key: key, Land: land}, families, nil)
		if err != nil || !loaded || got != held {
			t.Errorf("%s in %q: held %v loaded %v, %v; want %v", key, land, got, loaded, err, held)
		}
	}
	ask("B9901", "", true)
	ask("B9903", "", false)
	ask("L9902", "05", true)
	ask("L9902", "09", false)
	// By a stored message alone, also one that is over, of a family asked.
	ownerExec(t, pdb, `insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, source_feed, first_seen_at, updated_at, last_seen_at, closed_at)
  values ('roadworks_nlstbv', 'vfr', 'vfr-1', 1, '{}', 'roadworks', 'B 9903', 'roadworks_nlstbv', now() - interval '20 days', now(), now(), now())`)
	ask("B9903", "", true)
	families = []string{"another"}
	ask("B9903", "", false)
	ownerExec(t, pdb, `delete from public.tmc_locations`)
	if held, loaded, err := st.RoadHeld(bounded(t), catalogue.RoadPage{Key: "B9901"}, []string{"x"}, nil); err != nil || held || loaded {
		t.Errorf("no list: held %v loaded %v %v", held, loaded, err)
	}
}

// numberedCityWorks are city roadworks on numbered roads by a Gemeinde of the
// Land 01, and one no Gemeinde lies near.
var numberedCityWorks = []string{
	`insert into public.gazetteer_places (source_id, external_id, kind, name, name_norm, admin_code, geom) values
  ('bkg_gvisys', 'vfw-1', 'city', 'Dorf', 'dorf', '01990001', 'SRID=4326;POINT(3.1 57.1)')`,
	`insert into public.opendata_roadworks (source_feed, source_publisher, site_id, kind, title, closure, props, geom, anchor, content_hash, first_seen_at, last_seen_at, road_number, closed_at, answerable)
  select 'vfw_works', 'Synthetic', v.id, 'roadworks', v.id, false, '{}', v.g, v.g, md5(v.id), now() - interval '20 days', now(), v.road, v.closed, v.told
  from (values ('open', 'L9911', null, true, 'SRID=4326;POINT(3.1 57.1)'::geometry), ('ended', 'L 9912', now(), true, 'SRID=4326;POINT(3.1 57.1)'),
               ('federal', 'B9913', now(), true, 'SRID=4326;POINT(3.1 57.1)'), ('withheld', 'L9914', null, false, 'SRID=4326;POINT(3.1 57.1)'),
               ('nowhere', 'L9915', null, true, 'SRID=4326;POINT(1.1 55.1)')) v(id, road, closed, told, g)`,
}

// TestARoadIsHeldByACityRoadwork: a road only a city's roadwork names is held,
// open or ended, a Land's road in the Land the work lies in alone; not by a
// row its writer holds back, nor of a family not asked.
func TestARoadIsHeldByACityRoadwork(t *testing.T) {
	st, _ := private(t, numberedCityWorks...)
	for _, c := range []struct {
		key, land, family string
		held              bool
	}{
		{"L9911", "01", "vfw_works", true},
		{"L9911", "12", "vfw_works", false},
		{"L9911", "01", "another", false},
		{"L9912", "01", "vfw_works", true},
		{"B9913", "", "vfw_works", true},
		{"L9914", "01", "vfw_works", false},
		{"L9915", "01", "vfw_works", false},
		{"L9916", "01", "vfw_works", false},
	} {
		if held, _, err := st.RoadHeld(bounded(t), catalogue.RoadPage{Key: c.key, Land: c.land}, nil, []string{c.family}); err != nil || held != c.held {
			t.Errorf("%s in %q of %s: held %v %v, want %v", c.key, c.land, c.family, held, err, c.held)
		}
	}
}
