//go:build integration

package store_test

import (
	"slices"
	"strings"
	"testing"
	"time"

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

// The trams of Leipzig Hbf (#308, the 100-question round's empty board, now
// and for tomorrow 07:30) run from its own stop place "Leipzig,
// Hauptbahnhof (Tram/Bus)" (de:14713:13000): its board, read from its
// platform's recorded calls, answers the trams of the hour asked, today's
// and those of tomorrow's service day from 07:30 Europe/Berlin, each
// without the other's.
func TestLeipzigHbfsTramStopAnswersItsTrams(t *testing.T) {
	const station = "1:de:14713:13000"
	// The stop place, its platform and the stop each tram calls at next
	// (a call departs only when its trip calls again); three trams from
	// now, three from 07:30 tomorrow (Europe/Berlin), each on its own
	// service day.
	trams := func(name, first, day string) string {
		return `insert into vf_seed.departure (stop_place_id, stop_point_id, journey_id, call_order, line_name, transport_mode, planned_departure_at,
		   boarding, realtime_source, cancelled, delay_s, source_ref)
		 select '1:de:14713:13000', '1:de:14713:13000::01', '1:tram-` + name + `-' || n || ':' || to_char(` + day + `, 'YYYYMMDD'), 1,
		        'STR ' || n, 'tram', ` + first + ` + n * interval '5 minutes', true, null, false, null, 'delfi_static'
		   from generate_series(0, 2) n`
	}
	st, _ := private(t,
		`insert into public.stops (gtfs_feed_key, id, name, geom, location_type)
		 values (1, 'de:14713:13000', 'Leipzig, Hauptbahnhof (Tram/Bus)', vf_test.point(null), 1),
		        (1, 'next:de:14713:13000::01', 'Leipzig, Augustusplatz', vf_test.point(null), 0)
		 on conflict do nothing`,
		`insert into public.stops (gtfs_feed_key, id, name, geom, location_type, parent_id)
		 values (1, 'de:14713:13000::01', 'Leipzig, Hauptbahnhof (Tram/Bus)', vf_test.point(null), 0, 'de:14713:13000') on conflict do nothing`,
		trams("now", "date_trunc('minute', now()) + interval '5 minutes'", "now() at time zone 'Europe/Berlin'"),
		trams("tomorrow", "(((now() at time zone 'Europe/Berlin')::date + 1) + time '07:30') at time zone 'Europe/Berlin'",
			"(now() at time zone 'Europe/Berlin')::date + 1"))
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(berlin)
	tomorrow := time.Date(now.Year(), now.Month(), now.Day()+1, 7, 30, 0, 0, berlin)
	fams := families(t, st, "transit")
	for name, c := range map[string]struct {
		from time.Time
		want string
	}{
		"now":            {now.Truncate(time.Minute), "now"},
		"tomorrow 07:30": {tomorrow, "tomorrow"},
	} {
		ds, err := st.Departures(bounded(t), transit.DepartureQuery{StationID: station, From: c.from, Window: time.Hour, Limit: 10}, fams)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, d := range ds {
			if d.Mode == "tram" && strings.HasPrefix(d.JourneyID, "1:tram-"+c.want+"-") {
				n++
			} else if strings.HasPrefix(d.JourneyID, "1:tram-") {
				t.Errorf("%s: another hour's tram %s", name, d.JourneyID)
			}
		}
		if n != 3 {
			t.Errorf("%s: %d trams of %+v", name, n, ds)
		}
	}
}
