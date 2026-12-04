//go:build integration

package store_test

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// placePartsSeed: a town Quellstadt an der Aue (a Gemeinde of 07998), the
// kreisfreie Stadt Großquell (07999000, with its district row and the
// district's region), and two city districts named Quellstadt, each ranked
// below every municipality (prominence -1, whatever its population): one
// part of Großquell (a Stadtteil, GeoNames id 2950001), one part of an
// unrecorded municipality (an Ortsteil, GeoNames id 2950003).
var placePartsSeed = []string{
	`insert into public.ags_regions (ags, level, name, name_norm, parent_ags, source_id)
	 values ('07999', 'kreis', 'Großquell', 'grossquell', '07', 'destatis_gv') on conflict do nothing`,
	`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, population, rank, geom) values
	   ('city', 'Quellstadt an der Aue', 'quellstadt an der aue', 'bkg_gvisys', 'q1', '07998000', 5000, 5000, st_setsrid(st_makepoint(8.1, 49.3), 4326)),
	   ('city', 'Großquell', 'grossquell', 'bkg_gvisys', 'q2', '07999000', 90000, 90000, st_setsrid(st_makepoint(8.5, 49.5), 4326)),
	   ('district', 'Großquell', 'grossquell', 'bkg_gvisys', 'q3', '07999', 90000, 90000, st_setsrid(st_makepoint(8.5, 49.5), 4326))`,
	`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, population, rank, part_of, part_type, geom) values
	   ('city', 'Quellstadt', 'quellstadt', 'geonames', '2950001', 12000, 12000, '07999000', 'stadtteil', st_setsrid(st_makepoint(8.51, 49.51), 4326)),
	   ('city', 'Quellstadt', 'quellstadt', 'geonames', '2950003', 0, 0, '07997000', 'ortsteil', st_setsrid(st_makepoint(8.9, 49.9), 4326))`,
}

// TestPlacesNameCityDistrictsAsPartsOfTheirMunicipality: a city district is
// a locality with the municipality it is part of, that municipality's Kreis
// and its population; a municipality whose name starts with the text comes
// before a district spelt as the text (#307).
func TestPlacesNameCityDistrictsAsPartsOfTheirMunicipality(t *testing.T) {
	st, _ := private(t, placePartsSeed...)
	ps, _, err := st.Places(bounded(t), places.Query{Text: "Quellstadt", Limit: 5}, []string{"bkg_gvisys", "geonames"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 3 {
		t.Fatalf("%d places: %+v", len(ps), ps)
	}
	if ps[0].Name != "Quellstadt an der Aue" || ps[0].Kind != "municipality" || ps[0].Population == nil || *ps[0].Population != 5000 || ps[0].PartOf != nil {
		t.Errorf("first: %+v", ps[0])
	}
	// The two districts tie in rank; each is found by the municipality it is
	// part of.
	var d, o places.Place
	for _, p := range ps[1:] {
		switch {
		case p.PartOfKey != nil && *p.PartOfKey == "07999000":
			d = p
		case p.PartOfKey != nil && *p.PartOfKey == "07997000":
			o = p
		}
	}
	if d.RegionCode == nil || *d.RegionCode != "07999" {
		t.Errorf("the district of Großquell's districtCode: %v, want 07999", d.RegionCode)
	}
	if d.Name != "Quellstadt" || d.Kind != "locality" || d.PartOf == nil || *d.PartOf != "Großquell" || d.PartOfKey == nil || *d.PartOfKey != "07999000" ||
		d.Kreis == nil || *d.Kreis != "kreisfreie Stadt Großquell" || d.Population == nil || *d.Population != 12000 || d.AGS() != nil {
		t.Errorf("the district of Großquell: %+v", d)
	}
	// Without the family that names it, the municipality is not named.
	if ps, _, err := st.Places(bounded(t), places.Query{Text: "Quellstadt", Kind: "locality", Limit: 5}, []string{"geonames"}, nil, nil); err != nil || len(ps) != 2 || ps[0].PartOf != nil {
		t.Errorf("districts without the naming family: %+v, %v", ps, err)
	}
	if o.Kind != "locality" || o.PartOf != nil || o.Population != nil {
		t.Errorf("the district of an unrecorded municipality: %+v", o)
	}
}

// geonameSeed: beside placePartsSeed, an island (a locality that is no
// city district), and six rows the site's liveDistrict refuses, each
// failing one of its tests: a district whose external id is no GeoNames
// id, an island with the part pair of a district (kind; it is no part of
// a municipality either), a BKG row with the part pair (source), a
// GeoNames town with no part pair and one with a part_of but no part_type
// (part_type), and a district whose part_of is a Kreis's five digits
// (part_of). The last two break the schema's checks on part_of
// (gazetteer_places_part_of_ags, gazetteer_places_part_pair), which are
// dropped on this throwaway copy: the predicate must refuse such a row on
// its own, as the site's does.
var geonameSeed = append(slices.Clone(placePartsSeed),
	`alter table public.gazetteer_places drop constraint gazetteer_places_part_of_ags`,
	`alter table public.gazetteer_places drop constraint gazetteer_places_part_pair`,
	`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, rank, part_of, part_type, geom) values
	   ('island', 'Quellstadt-Werder', 'quellstadt-werder', 'geonames', '2950002', 0, null, null, st_setsrid(st_makepoint(8.7, 49.7), 4326)),
	   ('city', 'Quellstadt-Nord', 'quellstadt-nord', 'geonames', 'g4', 0, '07999000', 'stadtteil', st_setsrid(st_makepoint(8.52, 49.52), 4326)),
	   ('island', 'Quellstadt-Insel', 'quellstadt-insel', 'geonames', '2950006', 0, '07999000', 'stadtteil', st_setsrid(st_makepoint(8.53, 49.53), 4326)),
	   ('city', 'Quellstadt-Amt', 'quellstadt-amt', 'bkg_gvisys', '2950007', 0, '07999000', 'ortsteil', st_setsrid(st_makepoint(8.54, 49.54), 4326)),
	   ('city', 'Quellstadt-Dorf', 'quellstadt-dorf', 'geonames', '2950008', 0, null, null, st_setsrid(st_makepoint(8.56, 49.56), 4326)),
	   ('city', 'Quellstadt-Frei', 'quellstadt-frei', 'geonames', '2950009', 0, '07999000', null, st_setsrid(st_makepoint(8.57, 49.57), 4326)),
	   ('city', 'Quellstadt-Kurz', 'quellstadt-kurz', 'geonames', '2950005', 0, '07999', 'ortsteil', st_setsrid(st_makepoint(8.55, 49.55), 4326))`)

// TestPlacesGiveACityDistrictItsGeonameID: a city district, a Stadtteil or
// an Ortsteil, carries its GeoNames id, the key the platform's district
// picker names it by (#363); a row the site's liveDistrict refuses, an
// island and a municipality carry none.
func TestPlacesGiveACityDistrictItsGeonameID(t *testing.T) {
	st, _ := private(t, geonameSeed...)
	ps, _, err := st.Places(bounded(t), places.Query{Text: "Quellstadt", Limit: 10}, []string{"bkg_gvisys", "geonames"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]*int{}
	for _, p := range ps {
		key := string(p.Kind) + ":" + p.Name
		if p.PartOfKey != nil {
			key += ":" + *p.PartOfKey
		}
		ids[key] = p.GeonameID
	}
	if len(ids) != 10 {
		t.Fatalf("%d places: %+v", len(ps), ps)
	}
	for k, want := range map[string]int{"locality:Quellstadt:07999000": 2950001, "locality:Quellstadt:07997000": 2950003} {
		if g := ids[k]; g == nil || *g != want {
			t.Errorf("%s: geonameId %v, want %d", k, g, want)
		}
	}
	for _, k := range []string{"locality:Quellstadt-Werder", "locality:Quellstadt-Nord:07999000", "locality:Quellstadt-Insel", "locality:Quellstadt-Amt:07999000", "locality:Quellstadt-Kurz:07999", "municipality:Quellstadt-Dorf",
		"municipality:Quellstadt-Frei", "municipality:Quellstadt an der Aue"} {
		if g, ok := ids[k]; !ok || g != nil {
			t.Errorf("%s: present %v, geonameId %v, want present without one", k, ok, g)
		}
	}
}
