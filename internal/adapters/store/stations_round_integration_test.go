//go:build integration

package store_test

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// The stops of the 100-question round (#308), as the timetable holds them:
// "Alexanderplatz" answers Berlin's station among the other towns' stops of
// that name, and "Fulda Bahnhof" offers the bus hub "Fulda Bahnhof/ZOB"
// beside the rail station.
func TestTheRoundsStopsAreFoundByTheirNames(t *testing.T) {
	st, _ := private(t,
		`insert into public.stops (gtfs_feed_key, id, name, geom, location_type)
		 values (1, 'de:11000:900100003', 'S+U Alexanderplatz Bhf (Berlin)', vf_test.point(null), 1),
		        (1, 'de:05114:21906:0:1', 'Krefeld Alexanderplatz', vf_test.point(null), 0),
		        (1, 'de:06631:11049', 'Fulda Bahnhof', vf_test.point(null), 1),
		        (1, 'de:06631:20062', 'Fulda Bahnhof/ZOB', vf_test.point(null), 1),
		        (1, 'de:14713:8010205', 'Leipzig Hbf', vf_test.point(null), 0),
		        (1, 'de:14713:8010205_G', 'Leipzig Hbf', vf_test.point(null), 0),
		        (1, 'de:14713:13000', 'Leipzig, Hauptbahnhof (Tram/Bus)', vf_test.point(null), 0),
		        (1, 'de:14713:13000::01', 'Leipzig, Hauptbahnhof (Tram/Bus)', vf_test.point(null), 0),
		        (1, '000001300091', 'Leipzig, Hauptbahnhof (Tram/Bus)', vf_test.point(null), 0),
		        (1, 'de:14713:10811', 'Leipzig, Hauptbahnhof/Ostseite', vf_test.point(null), 0),
		        (1, 'de:14713:10811::05', 'Leipzig Hbf', vf_test.point(null), 0),
		        (1, 'de:14713:15738::01', 'Leipzig, Hauptbahnhof/Goethestr.', vf_test.point(null), 0),
		        (1, 'de:14713:12995::01', 'Leipzig, Hauptbahnhof/Westseite', vf_test.point(null), 0),
		        (1, 'de:14713:11412::01', 'Leipzig, Hauptbahnhof/Wintergartenstr.', vf_test.point(null), 0)
		 on conflict do nothing`)
	const fam = "delfi_static"
	ids := func(ss []transit.Station) []string {
		out := []string{}
		for _, s := range ss {
			out = append(out, s.ID)
		}
		return out
	}
	for asked, want := range map[string][]string{
		"Alexanderplatz": {"1:de:11000:900100003"},
		"Fulda Bahnhof":  {"1:de:06631:11049", "1:de:06631:20062"},
		"Leipzig Hbf":    {"1:de:14713:8010205", "1:de:14713:13000"},
	} {
		ss, _, err := st.Stations(bounded(t), transit.Query{Text: asked, Limit: 6}, []string{fam})
		got := ids(ss)
		for _, w := range want {
			if err != nil || !slices.Contains(got, w) {
				t.Errorf("%q: %v lacks %s (%v)", asked, got, w, err)
			}
		}
	}
}
