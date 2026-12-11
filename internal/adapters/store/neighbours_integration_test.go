//go:build integration

package store_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// neighbourTown is an open BKG Gemeinde 0899800i named name of population
// pop at longitude lon on latitude 47.5.
func neighbourTown(i int, name, pop, lon string) string {
	return fmt.Sprintf(`('city', '%s', '%s', 'bkg_gvisys', 'vfr-0899800%d', '0899800%d', %s, st_setsrid(st_makepoint(%s, 47.5), 4326)::geography)`,
		name, strings.ToLower(name), i, i, pop, lon)
}

// neighbourPoint is a location-code point lcd of road of subtype stcd
// named name (an SQL literal or null) at longitude lon on latitude 47.5.
func neighbourPoint(road, stcd, lcd, name, lon string) string {
	return `(58, 1, ` + lcd + `, '22.0', 'P', 1, ` + stcd + `, '` + road + `', null, ` + name + `, null,
	  vf_test.point(st_setsrid(st_makepoint(` + lon + `, 47.5), 4326)))`
}

// neighboursSeed: on latitude 47.5 (a degree of longitude about 75 km) in
// the Land 08, Mitte (50,000) at 8.0, the place asked from; Mittel
// (30,000) 4.5 km east, Gross (200,000) 22.5 km east, Klein (5,000) 1.5 km
// east, Fern (40,000) 67.6 km east and Zu (90,000, closed) 3 km east. The
// A98 has an exit Mittel-Ost 0.75 km east of Mittel and one Weiter 13.5 km
// west of Gross, and an interchange next to Mittel; the A99 an unnamed exit
// nearer Mittel than its exit Neun; the A97 an exit Gross-Nord 0.75 km east
// of Gross. A closure of the road operator lies at Mittel-Ost.
var neighboursSeed = []string{
	`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, population, geom) values ` +
		strings.Join([]string{
			neighbourTown(1, "Mitte", "50000", "8.00"), neighbourTown(2, "Gross", "200000", "8.30"), neighbourTown(3, "Mittel", "30000", "8.06"),
			neighbourTown(4, "Klein", "5000", "8.02"), neighbourTown(5, "Fern", "40000", "8.90"),
		}, ", "),
	`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, population, geom, closed_at) values
	   ('city', 'Zu', 'zu', 'bkg_gvisys', 'vfr-08998006', '08998006', 90000, st_setsrid(st_makepoint(8.04, 47.5), 4326)::geography, '2100-01-01T00:00:00Z'),
	   ('district', 'Probe', 'probe', 'bkg_gvisys', 'vfr-08998', '08998', null, st_setsrid(st_makepoint(8.1, 47.6), 4326)::geography, null)`,
	`insert into public.place_slugs (ags, slug, name) values ('08998001', 'mitte-probe', 'Mitte'), ('08998002', 'gross-probe', 'Gross') on conflict do nothing`,
	`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, pos_off_lcd, geom) values ` +
		strings.Join([]string{
			neighbourPoint("A98", "3", "980001", "'Mittel-Ost'", "8.07"), neighbourPoint("A98", "3", "980002", "'Weiter'", "8.12"),
			neighbourPoint("A98", "1", "980003", "'Kreuz Mittel'", "8.0601"),
			neighbourPoint("A99", "3", "990001", "null", "8.061"), neighbourPoint("A99", "3", "990002", "'Neun'", "8.065"),
			neighbourPoint("A97", "3", "970101", "'Gross-Nord'", "8.31"),
		}, ", "),
	`insert into vf_seed.message_coverage (state_code, source_ref, coverage_role, current_only) values ('08', 'autobahn', 'own', true)`,
	`insert into vf_seed.traffic_event (event_id, event_kind, road_ref, road_class, location, valid_from,
	    headline, source_ref, origin_key, recorded_at, changed_at, subtitle)
	  values ('autobahn:n-c', 'closure', 'A98', 'motorway', st_setsrid(st_makepoint(8.0701, 47.5), 4326), '2102-01-01T00:00:00Z',
	          'Vollsperrung', 'autobahn', 'n-c', '2102-01-01T00:00:00Z', '2102-01-01T00:00:00Z', 'Nord -> Süd')`,
	crossingsSeed[len(crossingsSeed)-1],
	`insert into vf_seed.source_freshness (source_ref, data_as_of, confirmed_at, confirm_interval_s) values ('autobahn', '2102-01-01T00:05:00Z', '2102-01-01T00:05:00Z', 300)`,
}

// TestTheTownsAroundAPlaceAreAlongTheirNearestJunctions: the open Gemeinden
// of the floor within reach, nearest first, the place's own left out; each
// with the motorways it is along at its nearest named exit, and the lamp
// page of each such exit.
func TestTheTownsAroundAPlaceAreAlongTheirNearestJunctions(t *testing.T) {
	req.Covers(t, "FR-PLACE-001")
	st, cp := private(t, neighboursSeed...)
	ctx := bounded(t)
	mitte, err := st.Place(ctx, "mitte-probe", []string{places.KreisFamily}, nil)
	if err != nil {
		t.Fatal(err)
	}
	fams := roads.Families{Roads: []string{"autobahn"}}
	q := roads.NeighboursQuery{MinPopulation: 20000, RadiusM: 60000, Limit: 6}
	read, err := st.PlaceNeighbours(ctx, mitte, q, true, fams, crossingsNow)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, n := range read.Neighbours {
		got = append(got, n.Place.Name)
	}
	if strings.Join(got, ",") != "Mittel,Gross" {
		t.Fatalf("towns %v", got)
	}
	mittel, gross := read.Neighbours[0], read.Neighbours[1]
	p := mittel.Place
	if p.OfficialKey == nil || *p.OfficialKey != "08998003" || p.Kind != "municipality" || p.Family != places.KreisFamily || p.DistanceM == nil ||
		*p.DistanceM < 4400 || *p.DistanceM > 4600 || p.Population == nil || *p.Population != 30000 || p.Slug != nil || p.Kreis == nil {
		t.Fatalf("Mittel %+v", p)
	}
	if gross.Place.Slug == nil || *gross.Place.Slug != "gross-probe" || gross.Place.Location.Lon != 8.30 {
		t.Fatalf("Gross %+v", gross.Place)
	}
	roadsOf := func(n roads.Neighbour) (o []string) {
		for _, r := range n.Roads {
			o = append(o, fmt.Sprintf("%s@%d", r.Road, r.Code))
		}
		return o
	}
	if g := strings.Join(roadsOf(mittel), ","); g != "A98@980001" {
		t.Fatalf("Mittel along %s", g)
	}
	if g := strings.Join(roadsOf(gross), ","); g != "A97@970101,A98@980002" {
		t.Fatalf("Gross along %s", g)
	}
	if s := mittel.Roads[0].State; s == nil || *s != "08" {
		t.Fatalf("Mittel-Ost's Land %v", s)
	}
	at, weiter := read.Pages[roads.JunctionRef{Road: "A98", Code: 980001}], read.Pages[roads.JunctionRef{Road: "A98", Code: 980002}]
	if len(at.Messages) != 1 || len(weiter.Messages) != 0 || len(at.Sources) == 0 || len(at.Coverage) != 1 || len(read.Pages) != 3 {
		t.Fatalf("pages %+v", read.Pages)
	}
	// The floor, the reach and the limit narrow it.
	for name, c := range map[string]struct {
		q    roads.NeighboursQuery
		want string
	}{
		"floor": {roads.NeighboursQuery{MinPopulation: 0, RadiusM: 60000, Limit: 6}, "Klein,Mittel,Gross"},
		"reach": {roads.NeighboursQuery{MinPopulation: 20000, RadiusM: 100000, Limit: 6}, "Mittel,Gross,Fern"},
		"limit": {roads.NeighboursQuery{MinPopulation: 20000, RadiusM: 60000, Limit: 1}, "Mittel"},
		"near":  {roads.NeighboursQuery{MinPopulation: 20000, RadiusM: 5000, Limit: 6}, "Mittel"},
	} {
		read, err := st.PlaceNeighbours(ctx, mitte, c.q, false, fams, crossingsNow)
		var got []string
		for _, n := range read.Neighbours {
			got = append(got, n.Place.Name)
			if n.Roads != nil {
				t.Errorf("%s: roads read unasked", name)
			}
		}
		if err != nil || strings.Join(got, ",") != c.want || len(read.Pages) != 0 {
			t.Errorf("%s: %v %v", name, got, err)
		}
	}
	// A place of no Gemeinde (a stop) leaves none out.
	stop := places.Place{ID: "1:de:08:1", Location: mitte.Location}
	if read, err = st.PlaceNeighbours(ctx, stop, q, false, fams, crossingsNow); err != nil || len(read.Neighbours) != 3 || read.Neighbours[0].Place.Name != "Mitte" {
		t.Fatalf("from a stop: %+v %v", read.Neighbours, err)
	}
	// A point (no id, listNeighbouringPlacesAround): the town it lies by
	// listed too, each measured from the point, 1.5 km east of Mitte (and
	// 3 km west of Mittel).
	pt := places.Place{Location: mitte.Location}
	pt.Location.Lon += 0.02
	if read, err = st.PlaceNeighbours(ctx, pt, q, false, fams, crossingsNow); err != nil || len(read.Neighbours) != 3 ||
		read.Neighbours[0].Place.Name != "Mitte" || read.Neighbours[1].Place.Name != "Mittel" ||
		*read.Neighbours[0].Place.DistanceM < 1400 || *read.Neighbours[0].Place.DistanceM > 1600 ||
		*read.Neighbours[1].Place.DistanceM < 2900 || *read.Neighbours[1].Place.DistanceM > 3100 {
		t.Fatalf("from a point: %+v %v", read.Neighbours, err)
	}
	// None around: no motorway read.
	far := places.Place{ID: mitte.ID, Location: places.Place{}.Location}
	if read, err = st.PlaceNeighbours(ctx, far, q, true, fams, crossingsNow); err != nil || len(read.Neighbours) != 0 {
		t.Fatalf("far: %+v %v", read, err)
	}
	// A town along no motorway: its list of roads is empty, no lamp read.
	byFern := places.Place{ID: "1:de:08:2", Location: mitte.Location}
	byFern.Location.Lon = 8.89
	near := roads.NeighboursQuery{MinPopulation: 20000, RadiusM: 5000, Limit: 6}
	if read, err = st.PlaceNeighbours(ctx, byFern, near, true, fams, crossingsNow); err != nil || len(read.Neighbours) != 1 ||
		read.Neighbours[0].Place.Name != "Fern" || read.Neighbours[0].Roads == nil || len(read.Neighbours[0].Roads) != 0 || len(read.Pages) != 0 {
		t.Fatalf("by Fern: %+v %v", read, err)
	}
	fst, f := faultyOn(t, cp.ReaderURL)
	call := func(ctx context.Context, s *store.Store) error {
		_, err := s.PlaceNeighbours(ctx, mitte, q, true, fams, crossingsNow)
		return err
	}
	failEnds(t, fst, f, "PlaceNeighbours", call)
	for _, name := range []string{"api_place_neighbours", "api_kreis_names", "api_places_motorways", "api_crossing_lamp_messages", "api_road_sources", "api_road_coverage"} {
		t.Run(name, func(t *testing.T) {
			f.armNamed(name)
			ctx, cancel := context.WithTimeout(context.Background(), testBound)
			defer cancel()
			err := call(ctx, fst)
			fired := f.hasFired()
			f.arm(0)
			if !fired || err == nil {
				t.Errorf("%s failed (%v) and the read answered %v", name, fired, err)
			}
		})
	}
}

// TestAJunctionsLampPageIsReadByItsRef: the lamp pages of named junctions
// (a nearby motorway's nearest) are read as a town's junction is: its
// messages, the sources of the families read and the coverage of its Land;
// a junction named twice is read once, one the list lacks has an empty
// page, and none named reads nothing.
func TestAJunctionsLampPageIsReadByItsRef(t *testing.T) {
	req.Covers(t, "FR-PLACE-001")
	st, cp := private(t, neighboursSeed...)
	ctx := bounded(t)
	fams := roads.Families{Roads: []string{"autobahn"}}
	ost, weiter, none := roads.JunctionRef{Road: "A98", Code: 980001}, roads.JunctionRef{Road: "A98", Code: 980002}, roads.JunctionRef{Road: "A1", Code: 979797}
	pages, err := st.JunctionPages(ctx, []roads.JunctionRef{ost, weiter, ost, none}, fams, crossingsNow)
	if err != nil || len(pages) != 3 {
		t.Fatalf("pages %+v: %v", pages, err)
	}
	if p := pages[ost]; len(p.Messages) != 1 || len(p.Sources) == 0 || len(p.Coverage) != 1 || len(p.States) != 1 || p.States[0] != "08" {
		t.Errorf("Mittel-Ost %+v", p)
	}
	if p := pages[weiter]; len(p.Messages) != 0 || len(p.Coverage) != 1 {
		t.Errorf("Weiter %+v", p)
	}
	if p := pages[none]; len(p.Messages) != 0 || len(p.States) != 0 || len(p.Coverage) != 0 {
		t.Errorf("a junction the list lacks %+v", p)
	}
	if pages, err = st.JunctionPages(ctx, nil, fams, crossingsNow); err != nil || len(pages) != 0 {
		t.Errorf("none: %+v %v", pages, err)
	}
	fst, f := faultyOn(t, cp.ReaderURL)
	for _, name := range []string{"api_junction_lands", "api_crossing_lamp_messages", "api_road_sources", "api_road_coverage"} {
		t.Run(name, func(t *testing.T) {
			f.armNamed(name)
			ctx, cancel := context.WithTimeout(context.Background(), testBound)
			defer cancel()
			_, err := fst.JunctionPages(ctx, []roads.JunctionRef{ost}, fams, crossingsNow)
			fired := f.hasFired()
			f.arm(0)
			if !fired || err == nil {
				t.Errorf("%s failed (%v) and the read answered %v", name, fired, err)
			}
		})
	}
}
