//go:build integration

package store_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// landTown is a Gemeinde of the Land 16 numbered i (16999i) named name with
// population pop at longitude lon on latitude 50.
func landTown(i int, name, pop, lon string) string {
	return fmt.Sprintf(`('city', '%s', '%s', 'bkg_gvisys', 'vfr-169990%02d', '169990%02d', %s, st_setsrid(st_makepoint(%s, 50.0), 4326)::geography)`,
		name, strings.ToLower(name), i, i, pop, lon)
}

// landEvent is the road operator's situation id of kind on road (of class
// class) in the Land state at lon (latitude lat), in force from from, with
// the jam delay delay (seconds, or null).
func landEvent(id, kind, road, class, state, lon, lat, from, delay string) string {
	return `insert into vf_seed.traffic_event (event_id, event_kind, road_ref, road_class, location, valid_from,
    headline, source_ref, origin_key, recorded_at, changed_at, subtitle, delay_s, state_code)
  values ('autobahn:` + id + `', '` + kind + `', '` + road + `', '` + class + `', st_setsrid(st_makepoint(` + lon + `, ` + lat + `), 4326), '` + from + `',
          'Meldung', 'autobahn', '` + id + `', '2102-01-01T00:00:00Z', '2102-01-01T00:00:00Z', 'Nord -> Süd', ` + delay + `, '` + state + `')`
}

// landSeed: eleven towns of the Land 16 about 28 km apart on latitude 50,
// Eins the largest (11,000) down to Elf (1,000), Neunstadt and Zehnstadt
// of one population (Neunstadt first by name); the capital Erfurt (500)
// ranks below them. Eins and Erfurt have a place page. Eins holds a
// closure, two jams (the longer 40 minutes), a hazard and two roadworks;
// near it lies a closure beginning tomorrow, and 7 km west a closure at
// Grenzort, a town of the Land 15 larger than any. Zwei holds a roadworks.
var landSeed = []string{
	`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, population, geom) values ` +
		strings.Join([]string{
			landTown(1, "Eins", "11000", "10.0"), landTown(2, "Zwei", "10000", "10.4"), landTown(3, "Drei", "9000", "10.8"),
			landTown(4, "Vier", "8000", "11.2"), landTown(5, "Fuenf", "7000", "11.6"), landTown(6, "Sechs", "6000", "12.0"),
			landTown(7, "Sieben", "5000", "12.4"), landTown(8, "Acht", "4000", "12.8"), landTown(9, "Zehnstadt", "3000", "13.2"),
			landTown(10, "Neunstadt", "3000", "13.6"), landTown(11, "Elf", "1000", "14.0"),
			`('city', 'Grenzort', 'grenzort', 'bkg_gvisys', 'vfr-15999001', '15999001', 90000, st_setsrid(st_makepoint(9.9, 50.0), 4326)::geography)`,
			`('city', 'Erfurt', 'erfurt', 'bkg_gvisys', 'vfr-16051000', '16051000', 500, st_setsrid(st_makepoint(14.4, 50.0), 4326)::geography)`,
			// the map's box: the Land's southernmost and northernmost centres
			`('city', 'Suedrand', 'suedrand', 'bkg_gvisys', 'vfr-16999012', '16999012', 1, st_setsrid(st_makepoint(9.95, 47.0), 4326)::geography)`,
			`('city', 'Nordrand', 'nordrand', 'bkg_gvisys', 'vfr-16999013', '16999013', 1, st_setsrid(st_makepoint(14.9, 55.0), 4326)::geography)`,
		}, ", "),
	// beyond the box, none of the Land's open, keyed Gemeinden: one withdrawn
	// and one without its eight-digit key
	`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, population, geom, closed_at) values
	   ('city', 'Weg', 'weg', 'bkg_gvisys', 'vfr-16999014', '16999014', 1, st_setsrid(st_makepoint(16.0, 56.0), 4326)::geography, '2101-01-01T00:00:00Z'),
	   ('city', 'Kurz', 'kurz', 'bkg_gvisys', 'vfr-169', '1699901', 1, st_setsrid(st_makepoint(5.0, 45.0), 4326)::geography, null)`,
	`insert into public.place_slugs (ags, slug, name) values ('16999001', 'eins-land', 'Eins'), ('16051000', 'erfurt-land', 'Erfurt') on conflict do nothing`,
	landEvent("l-c", "closure", "A71", "motorway", "16", "10.001", "50.0", "2102-01-01T00:00:00Z", "null"),
	landEvent("l-j1", "jam", "A71", "motorway", "16", "10.002", "50.0", "2102-01-01T00:00:00Z", "2400"),
	landEvent("l-j2", "jam", "A71", "motorway", "16", "10.003", "50.0", "2102-01-01T00:00:00Z", "600"),
	landEvent("l-h", "hazard", "A71", "motorway", "16", "10.004", "50.0", "2102-01-01T00:00:00Z", "null"),
	landEvent("l-r1", "roadworks", "A71", "motorway", "16", "10.005", "50.0", "2102-01-01T00:00:00Z", "null"),
	landEvent("l-r2", "roadworks", "A71", "motorway", "16", "9.995", "50.0", "2102-01-01T00:00:00Z", "null"),
	landEvent("l-15", "closure", "A71", "motorway", "15", "9.9", "50.0", "2102-01-01T00:00:00Z", "null"),
	landEvent("l-later", "closure", "A71", "motorway", "16", "10.009", "50.0", "2102-01-02T00:00:00Z", "null"),
	landEvent("l-z", "roadworks", "A71", "motorway", "16", "10.4", "50.01", "2102-01-01T00:00:00Z", "null"),
	crossingsSeed[len(crossingsSeed)-1],
	// the operator's newest sweep confirmed
	`insert into vf_seed.source_freshness (source_ref, data_as_of, confirmed_at, confirm_interval_s) values ('autobahn', '2102-01-01T00:05:00Z', '2102-01-01T00:05:00Z', 300)`,
}

// TestALandListsItsLargestTownsWithTheOperatorsSituations: the Land page's
// ten largest Gemeinden, the largest first (a tie by name), its capitals
// wherever they rank, and each town's situations of the road operator in
// force in the Land, placed at their nearest Gemeinde within reach.
func TestALandListsItsLargestTownsWithTheOperatorsSituations(t *testing.T) {
	req.Covers(t, "FR-ROAD-004")
	st, cp := private(t, landSeed...)
	fams := []string{"autobahn"}
	read, err := st.LandTowns(bounded(t), "16", []string{"16051000", "16999011"}, fams, 20_000, crossingsNow)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, x := range read.Towns {
		got = append(got, x.Name)
	}
	if strings.Join(got, ",") != "Eins,Zwei,Drei,Vier,Fuenf,Sechs,Sieben,Acht,Neunstadt,Zehnstadt" {
		t.Fatalf("towns %v", got)
	}
	eins := read.Towns[0]
	if eins.AGS != "16999001" || eins.ID == "" || eins.Slug == nil || *eins.Slug != "eins-land" || eins.Population == nil || *eins.Population != 11000 || read.Towns[1].Slug != nil {
		t.Fatalf("Eins %+v", eins)
	}
	if c := eins.Counts; c == nil || c.Closures != 1 || c.Jams != 2 || c.Warnings != 1 || c.Roadworks != 2 || c.WorstJamDelayS == nil || *c.WorstJamDelayS != 2400 {
		t.Fatalf("Eins's situations %+v", eins.Counts)
	}
	if c := read.Towns[1].Counts; c == nil || *c != (places.TownCounts{Roadworks: 1}) {
		t.Fatalf("Zwei's situations %+v", c)
	}
	if c := read.Towns[9].Counts; c == nil || *c != (places.TownCounts{}) {
		t.Fatalf("Zehnstadt's situations %+v", c)
	}
	if read.Operator == nil || read.Operator.At == nil || read.Operator.At.Minute() != 5 {
		t.Fatalf("the operator's confirmation %+v", read.Operator)
	}
	erfurt, elf := read.Capitals["16051000"], read.Capitals["16999011"]
	if erfurt.ID == "" || erfurt.Slug == nil || *erfurt.Slug != "erfurt-land" || elf.ID == "" || read.Capitals["16999001"].ID != eins.ID {
		t.Fatalf("capitals %+v", read.Capitals)
	}
	// The map's box: every open, keyed Gemeinde centre of the Land; the Land
	// 15's Grenzort (9.9), a withdrawn and an unkeyed Gemeinde not.
	if e := read.Extent; e == nil || *e != (places.LandExtent{Lat0: 47, Lon0: 9.95, Lat1: 55, Lon1: 14.9}) {
		t.Fatalf("extent %+v", read.Extent)
	}
	// Without the operator's family the towns carry no situations.
	read, err = st.LandTowns(bounded(t), "16", nil, nil, 20_000, crossingsNow)
	if err != nil || len(read.Towns) != 10 || read.Towns[0].Counts != nil || read.Operator != nil || len(read.Capitals) != 10 {
		t.Fatalf("no operator: %+v %v", read, err)
	}
	// A Land with no town lists none and reads no situation.
	if read, err = st.LandTowns(bounded(t), "99", nil, fams, 20_000, crossingsNow); err != nil || len(read.Towns) != 0 || read.Operator != nil || read.Extent != nil {
		t.Fatalf("none: %+v %v", read, err)
	}
	fst, f := faultyOn(t, cp.ReaderURL)
	call := func(ctx context.Context, s *store.Store) error {
		_, err := s.LandTowns(ctx, "16", []string{"16051000"}, fams, 20_000, crossingsNow)
		return err
	}
	failEnds(t, fst, f, "LandTowns", call)
	for _, name := range []string{"api_land_towns", "api_land_extent", "api_road_sources", "api_land_town_situations"} {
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

// TestTheRoadSourcesAreKeptOnlyUnderTheVersionsTheyWereReadAt: a family
// set's sources (the operator's confirmation a Land page states,
// api_road_sources) are read once within db.provenance_status_ttl for the
// answers tagged with the same versions; a confirmation made since is
// stated at once under the versions read since, and every time for a read
// no answer is tagged for.
func TestTheRoadSourcesAreKeptOnlyUnderTheVersionsTheyWereReadAt(t *testing.T) {
	req.Covers(t, "FR-ROAD-004")
	_, cp := private(t, landSeed...)
	kept := storeWith(t, cp.ReaderURL, "VFAPI_DB_PROVENANCE_STATUS_TTL=10s")
	tagged := func() context.Context {
		t.Helper()
		vs, err := kept.FreshnessVersions(bounded(t))
		if err != nil {
			t.Fatal(err)
		}
		return provenance.WithVersions(bounded(t), vs)
	}
	operator := func(ctx context.Context) time.Time {
		t.Helper()
		read, err := kept.LandTowns(ctx, "16", nil, []string{"autobahn"}, 20_000, crossingsNow)
		if err != nil || read.Operator == nil || read.Operator.At == nil {
			t.Fatalf("%+v %v", read.Operator, err)
		}
		return *read.Operator.At
	}
	before := tagged()
	first := operator(before)
	ownerExec(t, cp, `update control.feed_state set last_success_at = last_success_at + interval '1 minute' where key = 'autobahn'`)
	moved := operator(bounded(t))
	if moved.Equal(first) {
		t.Fatalf("the confirmation did not move: %v", moved)
	}
	if got := operator(before); !got.Equal(first) {
		t.Errorf("under the versions it was read at: %v, want the kept %v", got, first)
	}
	if got := operator(tagged()); !got.Equal(moved) {
		t.Errorf("under the versions read since: %v, want %v", got, moved)
	}
	store.AgeStatusMemos(kept, 10*time.Second)
	if got := operator(before); !got.Equal(moved) {
		t.Errorf("once the kept read is the ttl old: %v, want %v", got, moved)
	}
}
