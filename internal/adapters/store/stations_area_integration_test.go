//go:build integration

package store_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// area keeps a search to the stations whose district code starts with the
// key: a Kreis its own, a Land every Kreis of it, a station with no district
// none.
func TestStationsKeptToAnArea(t *testing.T) {
	st := seeded(t)
	fams := families(t, st, "transit")
	var kreis string
	owner(t, `select region_code from contract.stop_place where withdrawn_at is null and location is not null and region_code is not null
order by region_code limit 1`, &kreis)
	count := func(prefix string) int {
		t.Helper()
		var n int
		owner(t, fmt.Sprintf(`select count(*) from contract.stop_place where withdrawn_at is null and location is not null
and source_ref in (%s) and region_code like '%s%%'`, quoted(fams), prefix), &n)
		return n
	}
	for _, area := range []string{kreis, kreis[:2]} {
		ss, _, err := st.Stations(bounded(t), transit.Query{Area: area, Limit: 1000}, fams)
		if err != nil {
			t.Fatal(err)
		}
		// Expected from the rows, not from the code under test.
		if want := count(area); len(ss) != want || want == 0 {
			t.Errorf("area %s: %d stations, want %d", area, len(ss), want)
		}
		for _, s := range ss {
			if s.RegionCode == nil || !strings.HasPrefix(*s.RegionCode, area) {
				t.Errorf("area %s: %s lies in %v", area, s.ID, s.RegionCode)
			}
		}
	}
	all, _, err := st.Stations(bounded(t), transit.Query{Limit: 1000}, fams)
	if err != nil || len(all) <= count(kreis) {
		t.Errorf("no area: %d stations %v", len(all), err)
	}
}

// A search with no text, position or code (every station, the railway
// stations, those of an area, the railway stations of an area) lists the
// stations by name, then id, and a page of it is the list's head: the page
// is cut from the stops before the rest of each station is read
// (unnarrowedPage), in the order the whole list holds. Four railway
// stations are planted whose names sort against their ids, two of one
// name, beside a DB record with no EVA number and a closed one, in a
// district of their own.
func TestAPageWithNoTextPositionOrCodeIsTheListsHead(t *testing.T) {
	st, pdb := private(t,
		`insert into public.ags_regions (ags, level, name, name_norm, parent_ags, source_id)
		 values ('09998', 'kreis', 'Testkreis', 'testkreis', '09', 'destatis_gv') on conflict do nothing`,
		`insert into public.stops (gtfs_feed_key, id, name, geom, location_type)
		 values (1, 'de:09998:941', 'Testbahnhof C', vf_test.point(null), 1), (1, 'de:09998:942', 'Testbahnhof A', vf_test.point(null), 1),
		        (1, 'de:09998:943', 'Testbahnhof B', vf_test.point(null), 1), (1, 'de:09998:940', 'Testbahnhof A', vf_test.point(null), 1),
		        (1, 'de:09998:944', 'Testbahnhof 0', vf_test.point(null), 1), (1, 'de:09998:945', 'Testbahnhof 1', vf_test.point(null), 1)
		 on conflict do nothing`,
		`insert into public.db_stations (station_no, name, content_hash, first_seen_at, last_seen_at, updated_at, ifopt, source_id, eva_no, closed_at)
		 values ('999000941', 'C', 'test', now(), now(), now(), 'de:09998:941', 'db_stada', '9999941', null),
		        ('999000942', 'A', 'test', now(), now(), now(), 'de:09998:942', 'db_stada', '9999942', null),
		        ('999000943', 'B', 'test', now(), now(), now(), 'de:09998:943', 'db_stada', '9999943', null),
		        ('999000940', 'A', 'test', now(), now(), now(), 'de:09998:940', 'db_stada', '9999940', null),
		        ('999000944', '0', 'test', now(), now(), now(), 'de:09998:944', 'db_stada', null, null),
		        ('999000945', '1', 'test', now(), now(), now(), 'de:09998:945', 'db_stada', '9999945', now())`)
	fams := families(t, st, "transit")
	for _, q := range []transit.Query{{}, {Railway: true}, {Area: "09998"}, {Area: "09998", Railway: true}} {
		filter := ""
		if q.Railway {
			filter += " and eva_no is not null"
		}
		if q.Area != "" {
			filter += fmt.Sprintf(" and region_code like '%s%%'", q.Area)
		}
		// Expected from the rows, not from the code under test.
		var want []string
		ownerOf(t, pdb, fmt.Sprintf(`select coalesce(array_agg(stop_place_id order by name, stop_place_id), '{}') from contract.stop_place
where withdrawn_at is null and location is not null and source_ref in (%s)%s`, quoted(fams), filter), &want)
		if len(want) < 3 {
			t.Fatalf("%+v: %d stations, a page of 2 proves nothing", q, len(want))
		}
		q.Limit = 1000
		all, _, err := st.Stations(bounded(t), q, fams)
		if err != nil {
			t.Fatal(err)
		}
		if got := stationIDs(all); !slices.Equal(got, want) {
			t.Errorf("%+v: the list\n %q\nwant\n %q", q, got, want)
		}
		q.Limit = 2
		page, more, err := st.Stations(bounded(t), q, fams)
		if err != nil {
			t.Fatal(err)
		}
		if got := stationIDs(page); !slices.Equal(got, want[:2]) || !more {
			t.Errorf("%+v: the page %q (more %v), want %q", q, got, more, want[:2])
		}
	}
}
