//go:build integration

package store_test

import (
	"context"
	"math"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// postcodesSeed: postcode 99971 carried by three addresses, two of them in
// Seeort; 99972 by one whose town is blank, 5.6 km from the Gemeinde
// Postdorf; 99973 by one with no town, far from every Gemeinde; 99974 by a
// closed address only; 99975 by one in Fernort; and 99971a, no postcode.
var postcodesSeed = []string{
	`insert into public.osm_addresses (osm_type, osm_id, street, house_number, street_norm, house_number_norm, postcode, place, place_norm, geom, extract_date, closed_at) values
	   ('node', 9401, 'Seeweg', '1', 'seeweg', '1', '99971', 'Seeort', 'seeort', st_setsrid(st_makepoint(-26, 72.5), 4326)::geography, '2026-11-01', null),
	   ('node', 9402, 'Seeweg', '2', 'seeweg', '2', '99971', 'Seeort', 'seeort', st_setsrid(st_makepoint(-26, 72.502), 4326)::geography, '2026-11-01', null),
	   ('node', 9403, 'Seeweg', '3', 'seeweg', '3', '99971', 'Anderort', 'anderort', st_setsrid(st_makepoint(-26.004, 72.5), 4326)::geography, '2026-11-01', null),
	   ('node', 9404, 'Postweg', '1', 'postweg', '1', '99972', ' ', null, st_setsrid(st_makepoint(-26.1, 72.6), 4326)::geography, '2026-11-01', null),
	   ('node', 9405, 'Eisweg', '1', 'eisweg', '1', '99973', null, null, st_setsrid(st_makepoint(-28, 74), 4326)::geography, '2026-11-01', null),
	   ('node', 9406, 'Altweg', '1', 'altweg', '1', '99974', 'Altort', 'altort', st_setsrid(st_makepoint(-26.3, 72.5), 4326)::geography, '2026-11-01', now()),
	   ('node', 9407, 'Fernweg', '1', 'fernweg', '1', '99975', 'Fernort', 'fernort', st_setsrid(st_makepoint(-26.2, 72.5), 4326)::geography, '2026-11-01', null),
	   ('node', 9408, 'Krummweg', '1', 'krummweg', '1', '99971a', 'Seeort', 'seeort', st_setsrid(st_makepoint(-26, 72.5), 4326)::geography, '2026-11-01', null)`,
	`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom) values
	   ('city', 'Postdorf', 'postdorf', 'bkg_gvisys', 'pc1', '07996001', st_setsrid(st_makepoint(-26.1, 72.65), 4326)::geography)`,
}

// TestPostcodesAreReadFromTheAddressesThatCarryThem (#364): the one
// postcode asked, at the centre of its open addresses, named by the town
// most of them name, else by the nearest Gemeinde within reach, read per
// request; a postcode no open address carries is none, and no neighbour of
// the code asked is ever read (data-steward ruling 2026-12-04: whole
// postcode only).
func TestPostcodesAreReadFromTheAddressesThatCarryThem(t *testing.T) {
	st, pdb := private(t, postcodesSeed...)
	both := []string{places.PostcodeFamily, places.KreisFamily}
	read := func(code string, fams []string) *places.Postcode {
		t.Helper()
		p, err := st.Postcode(bounded(t), places.PostcodeQuery{Code: code}, fams)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-6 }
	if p := read("99971", both); p == nil || p.Code != "99971" || p.Town == nil || *p.Town != "Seeort" || p.TownFamily != "" || p.Family != places.PostcodeFamily ||
		!near(p.Location.Lat, 72.5+0.002/3) || !near(p.Location.Lon, -26-0.004/3) {
		t.Errorf("99971: %+v", p)
	}
	if p := read("99972", both); p == nil || p.Town == nil || *p.Town != "Postdorf" || p.TownFamily != places.KreisFamily {
		t.Errorf("99972: %+v", p)
	}
	if p := read("99973", both); p == nil || p.Town != nil || p.TownFamily != "" {
		t.Errorf("99973: %+v", p)
	}
	if p := read("99975", both); p == nil || *p.Town != "Fernort" {
		t.Errorf("99975: %+v", p)
	}
	// A closed address's postcode, one no address carries, and a part of
	// one are none.
	for _, code := range []string{"99974", "99970", "9997"} {
		if p := read(code, both); p != nil {
			t.Errorf("%s: %+v", code, p)
		}
	}
	// Without the gazetteer no Gemeinde names a town; without the addresses
	// no postcode answers.
	if p := read("99972", []string{places.PostcodeFamily}); p == nil || p.Town != nil {
		t.Errorf("without the gazetteer: %+v", p)
	}
	if p := read("99971", []string{places.KreisFamily}); p != nil {
		t.Errorf("without the addresses: %+v", p)
	}
	// The Gemeinde's name is read per request, never kept: a renamed one
	// names the next answer.
	ownerExec(t, pdb, `update public.gazetteer_places set name = 'Neudorf' where external_id = 'pc1'`)
	if p := read("99972", both); p == nil || p.Town == nil || *p.Town != "Neudorf" {
		t.Errorf("after the rename: %+v", p)
	}
}

// TestEveryPostcodeStatementFaultFailsTheRead: the postcode's read and the
// read of the town no address names each fail the read when they fail.
func TestEveryPostcodeStatementFaultFailsTheRead(t *testing.T) {
	_, pdb := private(t, postcodesSeed...)
	st, f := faultyOn(t, pdb.ReaderURL)
	failEach(t, st, f, "Postcode", func(ctx context.Context, s *store.Store) error {
		_, err := s.Postcode(ctx, places.PostcodeQuery{Code: "99972"}, []string{places.PostcodeFamily, places.KreisFamily})
		return err
	})
}
