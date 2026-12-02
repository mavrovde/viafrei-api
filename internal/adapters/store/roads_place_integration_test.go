//go:build integration

package store_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// plantTown is a BKG municipality of pop people at longitude lon on the
// latitude of A101's junction Sausneskamp.
func plantTown(ags, name, pop, lon string) string {
	return `insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, population, geom)
	 values ('city', '` + name + `', lower('` + name + `'), 'bkg_gvisys', 'vfr-` + ags + `', '` + ags + `', ` + pop + `,
	         st_setsrid(st_makepoint(` + lon + `, 50.840925), 4326)::geography)`
}

// junctionTownsSeed are the towns near A101's junction Sausneskamp: one of
// 20,000 people 1 km away with its place page, one of 9,999 nearer, one of
// 500,000 11 km away.
var junctionTownsSeed = []string{
	plantTown("99000101", "Placestadt", "20000", "12.287"), plantTown("99000102", "Kleinort", "9999", "12.2735"), plantTown("99000103", "Fernstadt", "500000", "12.43"),
	`insert into public.place_slugs (ags, slug, name, assigned_at) values ('99000101', 'vfr-placestadt', 'Placestadt', now())`,
}

// TestSituationsArePlacedOnTheJunctionRegister: every read that states a
// situation places it on its motorway's register, as the platform's
// motorway page places an entry. A101's junction Sausneskamp (lcd 1001,
// number 1) has a town planted 1 km away; a second town of 9,999 people
// nearer is no town of a junction, nor is one 11 km away. The road
// operator's item at the junction's point is at it, with its town; its item
// with no point is placed by the stretch its title names, with no town (no
// town near its junctions); a traffic message with no point is not placed;
// a road with no register places nothing. Read live, then from the warm
// junction Länder.
func TestSituationsArePlacedOnTheJunctionRegister(t *testing.T) {
	req.Covers(t, "FR-ROAD-002", "FR-ROAD-003", "FR-ROAD-006")
	at, named, loose, off := "autobahn:ev-at-junction", "autobahn:ev-named", "datex:syn:ev-loose", "autobahn:ev-off-register"
	st, cp := private(t, append(slices.Clone(junctionTownsSeed),
		`insert into vf_seed.traffic_event (event_id, event_kind, road_ref, road_class, location, valid_from,
    headline, source_ref, origin_key, recorded_at, changed_at, subtitle)
  values ('`+at+`', 'jam', 'A101', 'motorway', st_setsrid(st_makepoint(12.273215, 50.840925), 4326), '2102-01-01T00:00:00Z',
          'Stau', 'autobahn', 'ev-at-junction', '2102-01-01T00:00:00Z', '2102-01-01T00:00:00Z', 'Nord -> Süd'),
         ('`+named+`', 'roadworks', 'A101', 'motorway', null, '2102-01-01T00:00:00Z',
          'A101 | Scheirlauckingen - Gautminwerder', 'autobahn', 'ev-named', '2102-01-01T00:00:00Z', '2102-01-01T00:00:00Z', null),
         ('`+off+`', 'roadworks', 'A7', 'motorway', st_setsrid(st_makepoint(12.273215, 50.840925), 4326), '2102-01-01T00:00:00Z',
          'A7 | Sausneskamp - Gautminwerder', 'autobahn', 'ev-off-register', '2102-01-01T00:00:00Z', '2102-01-01T00:00:00Z', null)`,
		`insert into vf_seed.traffic_event (event_id, event_kind, road_ref, road_class, location, valid_from,
    headline, source_ref, origin_key, recorded_at, changed_at)
  select '`+loose+`', 'hazard', 'A101', 'motorway', null, '2102-01-01T00:00:00Z',
         'VehicleOnWrongCarriageway', e.source_ref, 'ev-loose', '2102-01-01T00:00:00Z', '2102-01-01T00:00:00Z'
  from vf_seed.traffic_event e where e.event_id = 'datex:syn:ev-00030'`)...)
	// The road operator's family is read by the lists as any registered
	// family is: through its source rule.
	plantRule(t, cp, 0, "^autobahn$", "public", "open")
	fams := append(families(t, st, "roads"), "autobahn")
	// Within 30 minutes of the operator's sweep, as its list keeps it.
	now := time.Date(2102, 1, 1, 0, 10, 0, 0, time.UTC)
	check := func(form string, items []roads.Situation) {
		t.Helper()
		got := map[string]roads.Placement{}
		for _, v := range items {
			got[v.ID] = v.Place
		}
		p := got[at]
		if !p.Placed() || p.From.Name != "Sausneskamp" || p.To.Code != 1001 || p.From.No == nil || *p.From.No != "1" || p.From.Type != "AS" {
			t.Fatalf("%s: at the junction: %+v %+v", form, p.From, p.To)
		}
		if p.Town == nil || p.Town.Name != "Placestadt" || p.Town.AGS != "99000101" || p.Town.ID == "" || p.Town.Slug == nil || *p.Town.Slug != "vfr-placestadt" {
			t.Errorf("%s: its town: %+v", form, p.Town)
		}
		if q, listed := got[named]; listed || form == "by id" {
			if !q.Placed() || q.From.Name == q.To.Name || q.Town != nil ||
				(q.From.Name != "Scheirlauckingen" && q.From.Name != "Gautminwerder") || (q.To.Name != "Scheirlauckingen" && q.To.Name != "Gautminwerder") {
				t.Errorf("%s: by its title's stretch, no town near: %+v", form, q)
			}
		}
		for _, id := range []string{loose, off} {
			if q := got[id]; q.Placed() {
				t.Errorf("%s: %s placed: %+v", form, id, q)
			}
		}
	}
	page, err := st.SituationsOnRoad(bounded(t), roads.CorridorQuery{Road: "A101", Direction: roads.DirectionBoth, Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 100}, onRoads(fams), now)
	if err != nil {
		t.Fatal(err)
	}
	check("on the road", page.Items)
	near, err := st.SituationsNear(bounded(t), roads.AreaQuery{At: geo.Point{Lat: 50.840925, Lon: 12.273215}, RadiusM: 1000, Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 100}, onRoads(fams), now)
	if err != nil {
		t.Fatal(err)
	}
	check("near", near.Items)
	s, err := st.Situation(bounded(t), at, fams, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	o, err := st.Situation(bounded(t), off, fams, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	l, err := st.Situation(bounded(t), named, fams, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	check("by id", []roads.Situation{s, o, l})
	// The towns warm with the junction Länder: the same places from them.
	if err := st.WarmRoads(bounded(t)); err != nil {
		t.Fatal(err)
	}
	warm, err := st.SituationsOnRoad(bounded(t), roads.CorridorQuery{Road: "A101", Direction: roads.DirectionBoth, Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 100}, onRoads(fams), now)
	if err != nil {
		t.Fatal(err)
	}
	check("warm", warm.Items)
}
