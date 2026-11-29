//go:build integration

package store_test

import (
	"context"
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// addressObjectsSeed: Lindenufer 1 in 99998 Seeort mapped twice (an address
// node and its building's outline, 9 m apart) and once more 300 m away;
// Lindenufer 1a beside it; Lindenufer 3 mapped once with nothing named at
// it. At number 1: the building and an office whose tags carry the
// address, a kiosk with no number of its own 12 m away whose nearest
// address it is, and a café with no number of its own nearer to 1a.
var addressObjectsSeed = []string{
	`insert into public.osm_addresses (osm_type, osm_id, street, house_number, street_norm, house_number_norm, postcode, place, place_norm, geom, extract_date) values
	   ('node', 9301, 'Lindenufer', '1', 'lindenufer', '1', null, 'Seeort', 'seeort', st_setsrid(st_makepoint(-25, 72.00008), 4326)::geography, '2026-11-01'),
	   ('way', 9302, 'Lindenufer', '1', 'lindenufer', '1', '99998', 'Seeort', 'seeort', st_setsrid(st_makepoint(-25, 72), 4326)::geography, '2026-11-01'),
	   ('node', 9303, 'Lindenufer', '1', 'lindenufer', '1', '99998', 'Seeort', 'seeort', st_setsrid(st_makepoint(-25, 72.0027), 4326)::geography, '2026-11-01'),
	   ('node', 9304, 'Lindenufer', '1a', 'lindenufer', '1a', '99998', 'Seeort', 'seeort', st_setsrid(st_makepoint(-24.9995, 72), 4326)::geography, '2026-11-01'),
	   ('node', 9305, 'Lindenufer', '3', 'lindenufer', '3', '99998', 'Seeort', 'seeort', st_setsrid(st_makepoint(-24.99, 72), 4326)::geography, '2026-11-01')`,
	`insert into public.osm_pois (osm_type, osm_id, name, name_norm, category, category_value, street, house_number, postcode, place, geom, source_id, extract_date) values
	   ('way', 9311, 'Kommandantenhaus', 'kommandantenhaus', 'building', 'house', 'Lindenufer', '1', null, null, st_setsrid(st_makepoint(-25, 72.00002), 4326)::geography, 'osm', '2026-11-01'),
	   ('node', 9312, 'Stiftung am Ufer', 'stiftung am ufer', 'office', 'ngo', 'Lindenufer', '1', '99998', 'Seeort', st_setsrid(st_makepoint(-25, 72.00005), 4326)::geography, 'osm', '2026-11-01'),
	   ('node', 9313, 'Kiosk', 'kiosk', 'shop', 'kiosk', null, null, null, null, st_setsrid(st_makepoint(-25, 71.99989), 4326)::geography, 'osm', '2026-11-01'),
	   ('node', 9314, 'Café 1a', 'cafe 1a', 'amenity', 'cafe', null, null, null, null, st_setsrid(st_makepoint(-24.99955, 72), 4326)::geography, 'osm', '2026-11-01'),
	   ('node', 9315, 'Nebenan', 'nebenan', 'shop', 'books', 'Lindenufer', '1a', null, null, st_setsrid(st_makepoint(-25, 72.00001), 4326)::geography, 'osm', '2026-11-01')`,
}

// TestAnAddressFoldsOneDoorAndNamesWhatIsMappedAtIt (mcp #193 C1 to C7).
func TestAnAddressFoldsOneDoorAndNamesWhatIsMappedAtIt(t *testing.T) {
	st, pdb := private(t, addressObjectsSeed...)
	read := func(q places.AddressQuery) []places.Address {
		t.Helper()
		got, err := st.Addresses(bounded(t), q, []string{"osm"})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	got := read(places.AddressQuery{Street: "Lindenufer", HouseNumber: "1", Place: "Seeort", Limit: 3})
	// C1, C3: the node and the outline 9 m apart are one address; the point
	// 300 m away stays an address of its own, saying where it is.
	if len(got) != 2 {
		t.Fatalf("%d addresses, want 2: %+v", len(got), got)
	}
	one := got[0]
	if one.ID != "osm:way9302" || one.OSMType != "way" || len(one.Points) != 2 || one.SpreadM != 9 || one.Points[0].OSMType != "node" {
		t.Errorf("folded %+v", one)
	}
	if far := got[1]; far.ID != "osm:node9303" || len(far.Points) != 1 || far.SpreadM != 0 {
		t.Errorf("far %+v", far)
	}
	// C7: the extract's day.
	if one.DataAsOf == nil || one.DataAsOf.Format("2006-01-02") != "2026-11-01" {
		t.Errorf("data as of %v", one.DataAsOf)
	}
	// C2: the building first, then the office, then the kiosk whose nearest
	// address it is; never the café nearer to 1a, nor the shop of 1a.
	var names []string
	for _, o := range one.Objects {
		names = append(names, o.Name)
	}
	if !slices.Equal(names, []string{"Kommandantenhaus", "Stiftung am Ufer", "Kiosk"}) {
		t.Errorf("objects %v", names)
	}
	if k := one.Objects[0]; !slices.Equal(k.Kinds, []string{"building=house"}) || !k.OwnAddress || k.Family != "osm" {
		t.Errorf("building %+v", k)
	}
	if k := one.Objects[2]; k.OwnAddress || k.DistanceM != 12 {
		t.Errorf("kiosk %+v", k)
	}
	// C4: nothing named at number 3 is an empty list.
	three := read(places.AddressQuery{Street: "Lindenufer", HouseNumber: "3", Postcode: "99998", Limit: 3})
	if len(three) != 1 || three[0].Objects == nil || len(three[0].Objects) != 0 {
		t.Errorf("number 3 %+v", three)
	}
	// C5: 1a never folds into 1; it names its own shop and its café.
	oneA := read(places.AddressQuery{Street: "Lindenufer", HouseNumber: "1a", Postcode: "99998", Limit: 3})
	if len(oneA) != 1 || len(oneA[0].Points) != 1 || len(oneA[0].Objects) != 2 {
		t.Errorf("1a %+v", oneA)
	}
	// C6: the limit counts addresses after the fold.
	if lim := read(places.AddressQuery{Street: "Lindenufer", HouseNumber: "1", Place: "Seeort", Limit: 1}); len(lim) != 1 || len(lim[0].Points) != 2 {
		t.Errorf("limit 1 %+v", lim)
	}
	// Each statement of the read failing fails the read: the addresses, an
	// address's objects and their nearest addresses.
	fst, f := faultyOn(t, pdb.ReaderURL)
	failEach(t, fst, f, "Addresses", func(ctx context.Context, s *store.Store) error {
		_, err := s.Addresses(ctx, places.AddressQuery{Street: "Lindenufer", HouseNumber: "1", Place: "Seeort", Limit: 3}, []string{"osm"})
		return err
	})
}
