//go:build integration

package store_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// mainStations are the main stations of the 16 capitals and 20 more cities
// (#598), each planted in one of the ways the timetables write such a name:
// stop is its name there, db its name in DB's station register where that
// record is planted too, town the city's district where the stop's name does
// not say the city.
var mainStations = []struct{ city, stop, db, town string }{
	{"Berlin", "S+U Berlin Hauptbahnhof", "", ""},
	{"Potsdam", "S Potsdam Hauptbahnhof", "", ""},
	{"Hamburg", "Hamburg Hbf", "", ""},
	{"Bremen", "Bremen Hauptbahnhof", "", ""},
	{"Hannover", "Hannover Hauptbahnhof", "", ""},
	{"Kiel", "Kiel Hbf", "", ""},
	{"Schwerin", "Schwerin, Hauptbahnhof", "", ""},
	{"Magdeburg", "Magdeburg, Hauptbahnhof", "", ""},
	{"Erfurt", "Erfurt, Hauptbahnhof", "", ""},
	{"Dresden", "Dresden Hauptbahnhof", "", ""},
	{"Düsseldorf", "Düsseldorf Hbf", "", ""},
	{"Mainz", "Mainz Hauptbahnhof", "", ""},
	{"Wiesbaden", "Wiesbaden Hauptbahnhof", "", ""},
	{"Saarbrücken", "Saarbrücken Hauptbahnhof", "", ""},
	{"Stuttgart", "Stuttgart Hauptbahnhof (oben)", "Stuttgart Hbf", ""},
	{"München", "München Hbf", "", ""},
	{"Köln", "Köln Hbf", "", ""},
	{"Frankfurt am Main", "Frankfurt (Main) Hauptbahnhof", "Frankfurt (Main) Hbf", ""},
	{"Leipzig", "Leipzig Hbf", "", ""},
	{"Nürnberg", "Nürnberg Hbf", "", ""},
	{"Dortmund", "Dortmund Hbf", "", ""},
	{"Essen", "S Essen Hauptbahnhof", "", ""},
	{"Duisburg", "Duisburg Hbf", "", ""},
	{"Bochum", "U Bochum Hbf", "", ""},
	{"Wuppertal", "Wuppertal Hbf", "", ""},
	{"Bonn", "Bonn Hbf", "", ""},
	{"Karlsruhe", "Hauptbahnhof", "Karlsruhe Hbf", "08212"},
	{"Mannheim", "Mannheim, Hauptbahnhof", "", ""},
	{"Augsburg", "Augsburg Hbf", "", ""},
	{"Freiburg", "Freiburg Hauptbahnhof", "", ""},
	{"Kassel", "Kassel Hauptbahnhof", "", ""},
	{"Rostock", "Rostock Hauptbahnhof", "", ""},
	{"Lübeck", "Lübeck Hbf", "", ""},
	{"Regensburg", "Vorplatz am Hauptbahnhof", "Regensburg Hbf", "09362"},
	{"Ulm", "Ulm Hauptbahnhof", "", ""},
	{"Chemnitz", "Chemnitz, Hauptbahnhof", "", ""},
}

// leaves plants one call of a live trip at each stop.
func leaves(ids ...string) string {
	return `insert into public.stop_times select (jsonb_populate_record(null::public.stop_times,
	     to_jsonb(s) || jsonb_build_object('stop_id', p.id, 'stop_sequence', 59800 + p.n))).*
	   from (select s.* from public.stop_times s join public.trips t on t.gtfs_feed_key = s.gtfs_feed_key and t.id = s.trip_id and t.deleted_at is null
	          where s.gtfs_feed_key = 1 and s.deleted_at is null limit 1) s
	  cross join unnest(array['` + strings.Join(ids, "','") + `']) with ordinality p(id, n)`
}

// A main station is found by its name however an operator writes it, before
// the stops whose names only hold it, half of them without a departure.
func TestAMainStationsNameFindsTheStation(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-001")
	var stops, stations, areas, served []string
	for i, m := range mainStations {
		district, side := "09998", m.city+", Hauptbahnhof/Allee"
		if m.town != "" {
			district, side = m.town, "Hauptbahnhof/Allee"
			areas = append(areas, fmt.Sprintf(`('%s', 'kreis', '%s', '%s', '%s', 'destatis_gv')`, district, m.city, transit.NameFold(m.city), district[:2]))
		}
		id := fmt.Sprintf("de:%s:98%02d", district, i)
		stops = append(stops, fmt.Sprintf(`('%s', '%s')`, id, m.stop),
			fmt.Sprintf(`('de:%s:97%02d', '%s')`, district, i, side), fmt.Sprintf(`('de:%s:96%02d', 'Am %s')`, district, i, side))
		served = append(served, id)
		if i%2 == 0 {
			served = append(served, fmt.Sprintf("de:%s:97%02d", district, i))
		}
		if m.db != "" {
			stations = append(stations, fmt.Sprintf(`('9598%02d', '%s', 'test', now(), now(), now(), '%s', 'db_stada', '95980%02d')`, i, m.db, id, i))
		}
	}
	st, _ := private(t,
		`insert into public.ags_regions (ags, level, name, name_norm, parent_ags, source_id) values `+strings.Join(areas, ", ")+` on conflict do nothing`,
		`insert into public.stops (gtfs_feed_key, id, name, geom, location_type) select 1, v.id, v.name, vf_test.point(null), 1 from (values `+strings.Join(stops, ", ")+`) v(id, name)`,
		`insert into public.db_stations (station_no, name, content_hash, first_seen_at, last_seen_at, updated_at, ifopt, source_id, eva_no) values `+strings.Join(stations, ", "),
		leaves(served...))
	for i, m := range mainStations {
		t.Run(m.city, func(t *testing.T) {
			for _, asked := range []string{m.city + " Hauptbahnhof", m.city + " Hbf", "S " + m.city + " Hauptbahnhof"} {
				ss, _, err := st.Stations(bounded(t), transit.Query{Text: asked, Limit: 1}, []string{"delfi_static"})
				if err != nil || len(ss) != 1 || !strings.HasSuffix(ss[0].ID, fmt.Sprintf(":98%02d", i)) {
					t.Errorf("%q: %+v, %v; want %s", asked, ss, err, m.stop)
				}
			}
		})
	}
}

// Of the stops whose names fit a text as well as each other, the ones
// something leaves from come first; a better fit still comes before them. An
// operator's letters before a name make it no worse a fit, and a name that
// merely starts with such a letter is none of theirs.
func TestAStopWithoutDeparturesNeverLeadsOneThatHasSome(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-001")
	st, _ := private(t,
		`insert into public.stops (gtfs_feed_key, id, name, geom, location_type)
		 select 1, 'de:09998:98' || v.n, v.name, vf_test.point(null), 1
		   from (values (1, 'Zwirnau'), (2, 'Zwirnau Aue'), (3, 'Zwirnau Bad'), (4, 'U Zwirnau Dorf'), (5, 'Alt Zwirnau'), (6, 'Bad Zwirnau'), (7, 'Szwirnau'), (8, 'S+U Zwirnau'), (9, 'Zwirnau Damm')) v(n, name)`,
		leaves("de:09998:983", "de:09998:984", "de:09998:986", "de:09998:987", "de:09998:988"))
	for _, c := range []struct {
		asked string
		limit int
		want  string
		more  bool
	}{
		// Of the name: 8 leaves, 1 does not. Starting with it: 4 ("U
		// Zwirnau Dorf", by its whole name) and 3 leave, 2 and 9 do not.
		// Holding it: 6 and 7 leave, 5 does not.
		{"Zwirnau", 20, "8 1 4 3 2 9 6 7 5", false},
		{"Zwirnau", 3, "8 1 4", true},
		{"Zwirnau", 1, "8", true},
		{"Zwirnau", 6, "8 1 4 3 2 9", true},
		{"Zwirnau", 8, "8 1 4 3 2 9 6 7", true},
		{"S Zwirnau", 1, "8", true},
		{"Zwirnau D", 5, "4 9", false},
		{"Szwirnau", 5, "7", false},
	} {
		ss, more, err := st.Stations(bounded(t), transit.Query{Text: c.asked, Limit: c.limit}, []string{"delfi_static"})
		var got []string
		for _, s := range ss {
			got = append(got, strings.TrimPrefix(s.ID, "1:de:09998:98"))
		}
		if err != nil || !slices.Equal(got, strings.Fields(c.want)) || more != c.more {
			t.Errorf("%q at %d: %q, more %v, %v; want %s, more %v", c.asked, c.limit, got, more, err, c.want, c.more)
		}
	}
}
