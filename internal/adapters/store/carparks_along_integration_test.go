//go:build integration

package store_test

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
)

// carParksSeed is an A95 of two junctions 0.1° apart and OpenStreetMap's car
// parks: four at the first junction in reach for everybody, one named for
// residents, one private and for customers, one closed in the extract and one
// 1.5 km off (neither listed), one other place kind, and one at the second
// junction.
var carParksSeed = []string{
	`insert into public.autobahn_roads (road) values ('A95') on conflict do nothing`,
	`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, pos_off_lcd, geom) values
	 (58, 1, 950010, '22.0', 'P', 1, 3, 'A95', '10', 'Nordkreuz', 950011, vf_test.point(st_setsrid(st_makepoint(10.00, 48.0), 4326))),
	 (58, 1, 950011, '22.0', 'P', 1, 3, 'A95', '11', 'Südende', null, vf_test.point(st_setsrid(st_makepoint(10.10, 48.0), 4326)))`,
	`insert into public.osm_pois (osm_type, osm_id, name, name_norm, category, category_value, street, house_number, geom, source_id, extract_date, access, closed_at) values
	   ('way', 9501, 'Parkplatz Nord', 'parkplatz nord', 'amenity', 'parking', 'Ring', '1', st_setsrid(st_makepoint(10.001, 48.0), 4326)::geography, 'osm', '2026-10-27', null, null),
	   ('node', 9502, 'Rasthof Linde', 'rasthof linde', 'amenity', 'parking', null, null, st_setsrid(st_makepoint(10.002, 48.0), 4326)::geography, 'osm', '2026-10-27', 'yes', null),
	   ('node', 9503, 'Wiese', 'wiese', 'amenity', 'parking', null, null, st_setsrid(st_makepoint(10.003, 48.0), 4326)::geography, 'osm', '2026-10-27', null, null),
	   ('node', 9504, 'Vierter', 'vierter', 'amenity', 'parking', null, null, st_setsrid(st_makepoint(10.004, 48.0), 4326)::geography, 'osm', '2026-10-27', null, null),
	   ('node', 9505, 'Anwohnerparkplatz', 'anwohnerparkplatz', 'amenity', 'parking', null, null, st_setsrid(st_makepoint(10.0005, 48.0), 4326)::geography, 'osm', '2026-10-27', null, null),
	   ('node', 9506, 'Hof', 'hof', 'amenity', 'parking', null, null, st_setsrid(st_makepoint(10.0006, 48.0), 4326)::geography, 'osm', '2026-10-27', 'private; customers', null),
	   ('node', 9508, 'Alt', 'alt', 'amenity', 'parking', null, null, st_setsrid(st_makepoint(10.0008, 48.0), 4326)::geography, 'osm', '2026-10-27', null, now()),
	   ('node', 9509, 'Fern', 'fern', 'amenity', 'parking', null, null, st_setsrid(st_makepoint(10.02, 48.0), 4326)::geography, 'osm', '2026-10-27', null, null),
	   ('node', 9510, 'Café', 'cafe', 'amenity', 'cafe', null, null, st_setsrid(st_makepoint(10.0009, 48.0), 4326)::geography, 'osm', '2026-10-27', null, null),
	   ('node', 9511, 'Linde Süd', 'linde sud', 'amenity', 'parking', null, null, st_setsrid(st_makepoint(10.099, 48.0), 4326)::geography, 'osm', '2026-10-27', null, null)`,
}

// Along a motorway the car-park read takes, at each junction, OpenStreetMap's
// car parks within 1 km, those a visitor's car may use first, by the
// junctions' location codes, then distance, each with its rule and the number
// at its junction.
func TestCarParksAlongReadsTheNearestAtEachJunction(t *testing.T) {
	st, pdb := private(t, carParksSeed...)
	fams := []string{"osm"}
	got, err := st.CarParksAlong(bounded(t), "A95", fams)
	if err != nil {
		t.Fatal(err)
	}
	var read []string
	for _, c := range got.CarParks {
		read = append(read, got.Exits[c.Junction].Name+"|"+c.ID+"|"+*c.Name+"|"+strings.Join(c.Rule.Who, ",")+"|"+strconv.Itoa(c.AtJunction))
	}
	want := []string{"Nordkreuz|node/9506|Hof|customers,private|6", "Nordkreuz|way/9501|Parkplatz Nord||6", "Nordkreuz|node/9502|Rasthof Linde|public|6",
		"Nordkreuz|node/9503|Wiese||6", "Nordkreuz|node/9504|Vierter||6", "Nordkreuz|node/9505|Anwohnerparkplatz|residents|6", "Südende|node/9511|Linde Süd||1"}
	if !slices.Equal(read, want) || len(got.Exits) != 2 {
		t.Fatalf("read %v, want %v (%d exits)", read, want, len(got.Exits))
	}
	if c := got.CarParks[1]; *c.Street != "Ring" || *c.HouseNumber != "1" || *c.ExtractDate != "2026-10-27" || c.Metres < 70 || c.Metres > 78 || c.At.Lon != 10.001 {
		t.Errorf("columns %+v", c)
	}
	// a family not read lists none; a road with no junction reads none
	if got, err = st.CarParksAlong(bounded(t), "A95", []string{"x"}); err != nil || len(got.CarParks) != 0 || len(got.Exits) != 2 {
		t.Errorf("no family %+v %v", got, err)
	}
	if got, err = st.CarParksAlong(bounded(t), "A1000", fams); err != nil || got.Exits != nil || got.CarParks != nil {
		t.Errorf("no road %+v %v", got, err)
	}
	// Every statement of the read failing fails it.
	fst, f := faultyOn(t, pdb.ReaderURL)
	failEnds(t, fst, f, "CarParksAlong", func(ctx context.Context, s *store.Store) error {
		_, err := s.CarParksAlong(ctx, "A95", fams)
		return err
	})
	for _, name := range []string{"api_motorway_exits_warm", "api_motorway_car_parks"} {
		t.Run(name, func(t *testing.T) {
			f.armNamed(name)
			ctx, cancel := context.WithTimeout(context.Background(), testBound)
			defer cancel()
			_, err := fst.CarParksAlong(ctx, "A95", fams)
			fired := f.hasFired()
			f.arm(0)
			if !fired || err == nil {
				t.Errorf("%s failed (%v) and the read answered %v", name, fired, err)
			}
		})
	}
}
