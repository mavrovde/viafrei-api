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

// TestPostcodesAreReadFromTheAddressesThatCarryThem (#364): the postcodes a
// prefix names, in postcode order, each at the centre of its open
// addresses, named by the town most of them name, else by the nearest
// Gemeinde within reach; a postcode no open address carries, or one that is
// not five digits, is none; one more than the limit tells more answer.
func TestPostcodesAreReadFromTheAddressesThatCarryThem(t *testing.T) {
	st, _ := private(t, postcodesSeed...)
	both := []string{places.PostcodeFamily, places.KreisFamily}
	ps, more, err := st.Postcodes(bounded(t), places.PostcodeQuery{Prefix: "9997", Limit: 3}, both)
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 3 || !more || ps[0].Code != "99971" || ps[1].Code != "99972" || ps[2].Code != "99973" {
		t.Fatalf("more %v, %+v", more, ps)
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-6 }
	if p := ps[0]; p.Town == nil || *p.Town != "Seeort" || p.TownFamily != "" || p.Family != places.PostcodeFamily ||
		!near(p.Location.Lat, 72.5+0.002/3) || !near(p.Location.Lon, -26-0.004/3) {
		t.Errorf("99971: %+v", p)
	}
	if p := ps[1]; p.Town == nil || *p.Town != "Postdorf" || p.TownFamily != places.KreisFamily {
		t.Errorf("99972: %+v", p)
	}
	if p := ps[2]; p.Town != nil || p.TownFamily != "" {
		t.Errorf("99973: %+v", p)
	}
	// The rest of the prefix: the closed address's postcode is none.
	if ps, more, err := st.Postcodes(bounded(t), places.PostcodeQuery{Prefix: "9997", Limit: 10}, both); err != nil || more || len(ps) != 4 || ps[3].Code != "99975" {
		t.Errorf("the whole prefix: %v %+v %v", more, ps, err)
	}
	// A whole postcode answers itself alone.
	if ps, more, err := st.Postcodes(bounded(t), places.PostcodeQuery{Prefix: "99975", Limit: 5}, both); err != nil || more || len(ps) != 1 || *ps[0].Town != "Fernort" {
		t.Errorf("99975: %v %+v %v", more, ps, err)
	}
	// Without the gazetteer no Gemeinde names a town; without the addresses
	// no postcode answers.
	if ps, _, err := st.Postcodes(bounded(t), places.PostcodeQuery{Prefix: "99972", Limit: 5}, []string{places.PostcodeFamily}); err != nil || len(ps) != 1 || ps[0].Town != nil {
		t.Errorf("without the gazetteer: %+v %v", ps, err)
	}
	if ps, more, err := st.Postcodes(bounded(t), places.PostcodeQuery{Prefix: "9997", Limit: 5}, []string{places.KreisFamily}); err != nil || more || len(ps) != 0 {
		t.Errorf("without the addresses: %v %+v %v", more, ps, err)
	}
}

// TestEveryPostcodeStatementFaultFailsTheRead: the postcodes' read and the
// read of the towns no address names each fail the read when they fail.
func TestEveryPostcodeStatementFaultFailsTheRead(t *testing.T) {
	_, pdb := private(t, postcodesSeed...)
	st, f := faultyOn(t, pdb.ReaderURL)
	failEach(t, st, f, "Postcodes", func(ctx context.Context, s *store.Store) error {
		_, _, err := s.Postcodes(ctx, places.PostcodeQuery{Prefix: "9997", Limit: 5}, []string{places.PostcodeFamily, places.KreisFamily})
		return err
	})
}
