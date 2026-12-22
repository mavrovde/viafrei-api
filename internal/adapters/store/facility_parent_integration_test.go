//go:build integration

package store_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// DB files a station's facilities under the DHID its platforms name as their
// parent, which need not be the DHID the timetable's station carries (S+U
// Berlin Hauptbahnhof): the station's facilities are those of its stop
// family's DHIDs and of their parents'.
func TestAStationAnswersTheFacilitiesFiledUnderItsPlatformsParent(t *testing.T) {
	st, _ := private(t,
		`insert into public.stops (gtfs_feed_key, id, name, geom, location_type)
		 values (1, 'de:09998:910', 'Lindenhof', vf_test.point(null), 0), (1, 'de:09998:911', 'Lindenhof', vf_test.point(null), 1)
		 on conflict do nothing`,
		`insert into public.stops (gtfs_feed_key, id, name, geom, location_type, parent_id)
		 values (1, 'de:09998:910:1:1', 'Lindenhof', vf_test.point(null), 0, 'de:09998:911') on conflict do nothing`,
		`insert into public.db_stations (station_no, name, content_hash, first_seen_at, last_seen_at, updated_at, ifopt, source_id)
		 values ('999000911', 'Lindenhof', 'test', now(), now(), now(), 'de:09998:911', 'db_stada')`,
		`insert into public.db_facilities (equipment_no, station_no, kind, state, state_since, first_seen_at, last_seen_at, source_feed, source_publisher, description)
		 values ('9990001', '999000911', 'elevator', 'active', now(), now(), now(), 'db_fasta', 'DB', 'zu Gleis 1')`)
	fs, err := st.Facilities(bounded(t), "1:de:09998:910", []string{"db_fasta"}, time.Now())
	if err != nil || len(fs) != 1 || fs[0].ID != "fasta:9990001" {
		t.Errorf("the station's facilities: %+v, %v", fs, err)
	}
	if fs, err := st.Facilities(bounded(t), "1:de:09998:912", []string{"db_fasta"}, time.Now()); err != nil || len(fs) != 0 {
		t.Errorf("another station: %+v, %v", fs, err)
	}
}

// A state is current while its source restates it, whenever it began: a lift
// in service for a week and restated a minute ago is in service (Hamburg
// Hbf read 49 of 49 unknown, judged on when each state began). A unit DB's
// FaSta and OpenStation both list (one equipment number) is FaSta's alone
// where the key may read FaSta; OpenStation adds the units FaSta does not
// list, and answers alone for a key that may not read FaSta (#222).
func TestAFacilityStateIsCurrentWhileRestatedAndAUnitIsListedOnce(t *testing.T) {
	st, _ := private(t,
		// FaSta's cadence, as prod states it: 300 s, so stale after 900 s.
		`insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s)
		 values ('db_fasta', 'db', 'Deutsche Bahn AG', 'db_fasta', 300)
		 on conflict (feed_key) do update set cadence_s = 300`,
		`insert into public.stops (gtfs_feed_key, id, name, geom, location_type)
		 values (1, 'de:09998:920', 'Lindenhof Ost', vf_test.point(null), 1) on conflict do nothing`,
		`insert into public.db_stations (station_no, name, content_hash, first_seen_at, last_seen_at, updated_at, ifopt, source_id)
		 values ('999000920', 'Lindenhof Ost', 'test', now(), now(), now(), 'de:09998:920', 'db_stada')`,
		`insert into public.db_facilities (equipment_no, station_no, kind, state, state_since, first_seen_at, last_seen_at, source_feed, source_publisher, description)
		 values ('9990020', '999000920', 'elevator', 'active', now() - interval '7 days', now() - interval '7 days', now() - interval '1 minute', 'db_fasta', 'DB', 'zu Gleis 1'),
		        ('9990021', '999000920', 'elevator', 'active', now() - interval '7 days', now() - interval '7 days', now() - interval '1 day', 'db_fasta', 'DB', 'zu Gleis 2')`,
		// The operator's explanation of a state is kept verbatim.
		`update public.db_facilities set state_explanation = 'under maintenance' where equipment_no = '9990021'`,
		`insert into public.station_equipment (equipment_id, kind, equipment_no, stop_place_id, description, first_seen_at, last_seen_at, source_feed, source_publisher)
		 values ('diid:9990020', 'elevator', '9990020', 'de:09998:920', 'zu Gleis 1', now(), now(), 'openstation_netex', 'DB'),
		        ('diid:9990022', 'escalator', '9990022', 'de:09998:920', 'zur Halle', now(), now(), 'openstation_netex', 'DB'),
		        ('diid:9990023', 'escalator', null, 'de:09998:920', 'zum Ausgang', now(), now(), 'openstation_netex', 'DB')`,
		`insert into public.station_equipment_state (equipment_id, status, state, status_since, last_seen_at, known_equipment, source_feed, source_publisher)
		 values ('diid:9990020', 'available', 'inactive', now() - interval '3 days', now() - interval '1 minute', true, 'openstation_siri_fm', 'DB'),
		        ('diid:9990022', 'available', 'active', now() - interval '3 days', now() - interval '1 minute', true, 'openstation_siri_fm', 'DB'),
		        ('diid:9990023', 'available', 'active', now() - interval '3 days', now() - interval '1 minute', true, 'openstation_siri_fm', 'DB')`)
	all := []string{"db_fasta", "openstation_siri_fm", "openstation_netex"}
	fs, err := st.Facilities(bounded(t), "1:de:09998:920", all, time.Now())
	got := map[string]string{}
	for _, f := range fs {
		// The unit's DB equipment number, as its source lists it; none for
		// the unit OpenStation gives no number.
		no := "-"
		if f.EquipmentNo != nil {
			no = *f.EquipmentNo
		}
		got[f.ID] = f.State + " " + f.Family + " " + no
		// a unit whose state is the status family's names its listing's
		// family (the inventory) beside it, as today's credit line does
		if f.Listing != "" {
			got[f.ID] += " listed " + f.Listing
		}
		if f.StateExplanation != nil {
			got[f.ID] += " " + *f.StateExplanation
		}
	}
	want := map[string]string{"fasta:9990020": "active db_fasta 9990020", "fasta:9990021": "unknown db_fasta 9990021 under maintenance",
		"equipment:diid:9990022": "active openstation_siri_fm 9990022 listed openstation_netex", "equipment:diid:9990023": "active openstation_siri_fm - listed openstation_netex"}
	if err != nil || len(got) != len(want) || len(fs) != len(want) {
		t.Fatalf("the station's facilities: %v, %v", got, err)
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s: %q, want %q", id, got[id], w)
		}
	}
	fs, err = st.Facilities(bounded(t), "1:de:09998:920", []string{"openstation_siri_fm", "openstation_netex"}, time.Now())
	if err != nil || len(fs) != 3 || fs[0].ID != "equipment:diid:9990020" || fs[0].State != "inactive" {
		t.Errorf("without FaSta, OpenStation answers alone: %+v, %v", fs, err)
	}
	// a key that may not read the inventory is not credited with it
	fs, err = st.Facilities(bounded(t), "1:de:09998:920", []string{"openstation_siri_fm"}, time.Now())
	for _, f := range fs {
		if f.Listing != "" {
			t.Errorf("%s: credited %q to a key that may not read it", f.ID, f.Listing)
		}
	}
	if err != nil {
		t.Error(err)
	}
}

// A station's units are those whose ref names one of its DHIDs, wherever
// the plain search for it finds it: with a "dhid:" prefix, at a platform's
// ref and as the station's own; a ref holding the DHID inside another DHID
// (a longer number) or not at its start names another station and is not
// the station's, in the register of stations as in the equipment list.
func TestAStationsUnitsAreThoseWhoseRefNamesItsDHID(t *testing.T) {
	st, _ := private(t,
		`insert into public.stops (gtfs_feed_key, id, name, geom, location_type)
		 values (1, 'de:09998:930', 'Lindenhof Nord', vf_test.point(null), 1) on conflict do nothing`,
		`insert into public.db_stations (station_no, name, content_hash, first_seen_at, last_seen_at, updated_at, ifopt, source_id)
		 values ('999000930', 'Lindenhof Nord', 'test', now(), now(), now(), 'dhid:de:09998:930', 'db_stada'),
		        ('999000931', 'Lindenhof Nordwest', 'test', now(), now(), now(), 'de:09998:9301', 'db_stada'),
		        ('999000932', 'Elsewhere', 'test', now(), now(), now(), 'x:de:09998:930', 'db_stada')`,
		`insert into public.db_facilities (equipment_no, station_no, kind, state, state_since, first_seen_at, last_seen_at, source_feed, source_publisher, description)
		 values ('9990030', '999000930', 'elevator', 'active', now(), now(), now(), 'db_fasta', 'DB', 'zu Gleis 1'),
		        ('9990031', '999000931', 'elevator', 'active', now(), now(), now(), 'db_fasta', 'DB', 'zu Gleis 1'),
		        ('9990032', '999000932', 'elevator', 'active', now(), now(), now(), 'db_fasta', 'DB', 'zu Gleis 1')`,
		`insert into public.station_equipment (equipment_id, kind, equipment_no, stop_place_id, description, first_seen_at, last_seen_at, source_feed, source_publisher)
		 values ('diid:9990033', 'escalator', '9990033', 'dhid:de:09998:930', 'zur Halle', now(), now(), 'openstation_netex', 'DB'),
		        ('diid:9990034', 'escalator', '9990034', 'de:09998:930:1:2', 'zu Gleis 2', now(), now(), 'openstation_netex', 'DB'),
		        ('diid:9990035', 'escalator', '9990035', 'de:09998:9301', 'zur Halle', now(), now(), 'openstation_netex', 'DB'),
		        ('diid:9990036', 'escalator', '9990036', 'x:de:09998:930', 'zur Halle', now(), now(), 'openstation_netex', 'DB')`,
		`insert into public.station_equipment_state (equipment_id, status, state, status_since, last_seen_at, known_equipment, source_feed, source_publisher)
		 select e.equipment_id, 'available', 'active', now() - interval '1 day', now() - interval '1 minute', true, 'openstation_siri_fm', 'DB'
		   from public.station_equipment e where e.equipment_id in ('diid:9990033', 'diid:9990034', 'diid:9990035', 'diid:9990036')`)
	fs, err := st.Facilities(bounded(t), "1:de:09998:930", []string{"db_fasta", "openstation_siri_fm", "openstation_netex"}, time.Now())
	var got []string
	for _, f := range fs {
		got = append(got, f.ID)
	}
	want := []string{"equipment:diid:9990033", "equipment:diid:9990034", "fasta:9990030"}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("the station's units: %v, %v; want %v", got, err, want)
	}
}

// A railway search by name keeps the DB stations: two stop places share
// "Frankfurt (Main) Hauptbahnhof", a bus stop with no EVA number first by
// id, so the first station of a name search was the bus stop and the train
// board asked of it was empty (prod side-by-side, #222). With Railway the
// station of the EVA number answers, as the platform's train departures
// check resolves a name against the DB station register; the town and stop
// read keeps its DB stations too.
func TestARailwaySearchByNameKeepsTheDBStations(t *testing.T) {
	st, _ := private(t,
		`insert into public.stops (gtfs_feed_key, id, name, geom, location_type)
		 values (1, '000099980001', 'Lindenhof Hauptbahnhof', vf_test.point(null), 0),
		        (1, 'de:09998:930', 'Lindenhof Hauptbahnhof', vf_test.point(null), 1) on conflict do nothing`,
		`insert into public.db_stations (station_no, name, content_hash, first_seen_at, last_seen_at, updated_at, ifopt, source_id, eva_no)
		 values ('999000930', 'Lindenhof Hbf', 'test', now(), now(), now(), 'de:09998:930', 'db_stada', '9999930')`)
	fams := families(t, st, "transit")
	for _, text := range []string{"Lindenhof Hbf", "Lindenhof(Hbf)"} {
		// Every stop too answers DB's station first: of two stops of one
		// name, the one with an EVA number leads (#191 A3), whatever the ids.
		all, _, err := st.Stations(bounded(t), transit.Query{Text: text, Limit: 1}, fams)
		if err != nil || len(all) != 1 || all[0].ID != "1:de:09998:930" {
			t.Errorf("%s, every stop: %+v, %v", text, all, err)
		}
		rail, _, err := st.Stations(bounded(t), transit.Query{Text: text, Limit: 1, Railway: true}, fams)
		if err != nil || len(rail) != 1 || rail[0].ID != "1:de:09998:930" || rail[0].EVA == nil || *rail[0].EVA != "9999930" ||
			rail[0].RegisterName == nil || *rail[0].RegisterName != "Lindenhof Hbf" || rail[0].RegisterBy == nil || *rail[0].RegisterBy != "db_stada" {
			t.Errorf("%s, railway: %+v, %v", text, rail, err)
		}
	}
}

// Of the stops of one name a text finds, as the platform's stop resolver
// weighs them (#229 B, #191 A3): the one with an EVA number first, then
// one whose family has a planned call, then one filed under a DHID, then by
// id; the one a person means leads at limit 1 even where two lower ids of
// the name would fill the page the limit reads.
func TestStopsOfOneNameLeadWithTheEVAThenTheServedThenTheDHID(t *testing.T) {
	st, _ := private(t,
		`insert into public.stops (gtfs_feed_key, id, name, geom, location_type)
		 values (1, '000099980711', 'Quellhof, Bahnhof (Bus)', vf_test.point(null), 0),
		        (1, '000099980712', 'Quellhof, Bahnhof (Bus)', vf_test.point(null), 0),
		        (1, '000099980713', 'Quellhof, Bahnhof (Bus)', vf_test.point(null), 0),
		        (1, '000099980721', 'Quellhof Mitte', vf_test.point(null), 0),
		        (1, '000099980722', 'Quellhof Mitte', vf_test.point(null), 0),
		        (1, '000099980731', 'Quellhof Nord', vf_test.point(null), 0),
		        (1, 'de:09998:731', 'Quellhof Nord', vf_test.point(null), 1) on conflict do nothing`,
		`insert into public.stop_times select (jsonb_populate_record(null::public.stop_times,
		     to_jsonb(s) || jsonb_build_object('stop_id', '000099980713', 'stop_sequence', 99713))).*
		   from public.stop_times s join public.trips t on t.gtfs_feed_key = s.gtfs_feed_key and t.id = s.trip_id and t.deleted_at is null
		  where s.gtfs_feed_key = 1 and s.deleted_at is null limit 1`,
		`insert into public.db_stations (station_no, name, content_hash, first_seen_at, last_seen_at, updated_at, ifopt, source_id, eva_no)
		 values ('999000722', 'Quellhof Mitte', 'test', now(), now(), now(), '000099980722', 'db_stada', '9999722')`)
	fams := families(t, st, "transit")
	for text, want := range map[string]string{
		"Quellhof, Bahnhof (Bus)": "1:000099980713",
		"Quellhof Mitte":          "1:000099980722",
		"Quellhof Nord":           "1:de:09998:731",
	} {
		ss, more, err := st.Stations(bounded(t), transit.Query{Text: text, Limit: 1}, fams)
		if err != nil || len(ss) != 1 || ss[0].ID != want || !more {
			t.Errorf("%s: %v, more %v, %v; want %s and more", text, stationIDs(ss), more, err, want)
		}
	}
	// Ties on distance and name never stretch a page past its limit: the
	// statement answers the limit it is asked, and the page holds the limit.
	for limit := 1; limit <= 3; limit++ {
		q := transit.Query{Text: "Quellhof, Bahnhof (Bus)", Limit: limit}
		n, err := st.StationRowsOf(bounded(t), q, fams)
		ss, more, serr := st.Stations(bounded(t), q, fams)
		if err != nil || serr != nil || n != limit || len(ss) != limit || more != (limit < 3) {
			t.Errorf("limit %d: statement %d rows (%v), page %v more %v (%v)", limit, n, err, stationIDs(ss), more, serr)
		}
	}
	// The rest of a name keeps the id order.
	ss, _, err := st.Stations(bounded(t), transit.Query{Text: "Quellhof, Bahnhof (Bus)", Limit: 5}, fams)
	if got := stationIDs(ss); err != nil || !slices.Equal(got, []string{"1:000099980713", "1:000099980711", "1:000099980712"}) {
		t.Errorf("the whole name: %v, %v", got, err)
	}
}

// A DB station's platforms are DB's inventory's open rows of its EVA
// numbers, of a family the key reads; a closed row is not read.
func TestPlatformsOfTheEVANumbers(t *testing.T) {
	row := func(id, kind, parent, plate string, closed bool) string {
		c := "null"
		if closed {
			c = "now()"
		}
		return `insert into public.station_accessibility (element_id, element_kind, stop_place_id, eva_nos, parent_quay_id, plate_code, has_assessment,
		  step_free_access, platform_height_cm, first_seen_at, last_seen_at, source_feed, source_publisher, closed_at)
		  values ('` + id + `', '` + kind + `', 'sp-9', '{8099001}', ` + parent + `, ` + plate + `, true, 'true', 76, now(), now(), 'openstation_netex', 'DB', ` + c + `)`
	}
	st, _ := private(t, row("q1", "quay", "null", "null", false), row("q1a", "quay", "'q1'", "'7'", false),
		row("q2", "quay", "null", "'9'", true), row("sp-9", "stop_place", "null", "null", false))
	rows, err := st.Platforms(bounded(t), []string{"8099001"}, append(every(t), "openstation_netex"))
	if err != nil || len(rows) != 3 || rows[1].ElementID != "q1" || !rows[0].StopPlace || *rows[1].HeightCm != 76 || rows[1].Family != "openstation_netex" {
		t.Fatalf("%+v %v", rows, err)
	}
	if rows, err := st.Platforms(bounded(t), []string{"8099001"}, []string{"db_fasta"}); err != nil || len(rows) != 0 {
		t.Errorf("another family: %+v %v", rows, err)
	}
}

// #191 A2: the spellings a person types of Frankfurt's and Köln's main
// stations, asked at limit 1 as the MCP server's train board asks, answer
// the station of the EVA number, on rows as the timetable and the DB
// station register store them: a stop of the same name with no EVA number
// (a lower id) beside each station. "Frankfurt Hbf" and "Frankfurt
// Hauptbahnhof" name no stop of the timetable; they answer through the
// stations of the town "Frankfurt am Main" (stationsInTown), on the
// gazetteer this fixture does not hold: read on prod (8000105, 2026-11-29).
func TestTheMainStationsAnswerEverySpelling(t *testing.T) {
	st, _ := private(t,
		`insert into public.stops (gtfs_feed_key, id, name, geom, location_type)
		 values (1, '000010900302', 'Frankfurt (Main) Hauptbahnhof', vf_test.point(null), 0),
		        (1, 'de:06412:10', 'Frankfurt (Main) Hauptbahnhof', vf_test.point(null), 1),
		        (1, '000000811201', 'Köln Hbf', vf_test.point(null), 0),
		        (1, 'de:05315:11201', 'Köln Hbf', vf_test.point(null), 1) on conflict do nothing`,
		`insert into public.db_stations (station_no, name, content_hash, first_seen_at, last_seen_at, updated_at, ifopt, source_id, eva_no)
		 values ('1866', 'Frankfurt (Main) Hbf', 'test', now(), now(), now(), 'de:06412:10', 'db_stada', '8000105'),
		        ('3320', 'Köln Hbf', 'test', now(), now(), now(), 'de:05315:11201', 'db_stada', '8000207')`)
	fams := families(t, st, "transit")
	for text, eva := range map[string]string{
		"Frankfurt(Main)Hbf": "8000105", "Frankfurt (Main) Hbf": "8000105", "Frankfurt am Main Hauptbahnhof": "8000105",
		"Köln Hbf": "8000207", "Koeln Hbf": "8000207", "Köln Hauptbahnhof": "8000207",
	} {
		for _, railway := range []bool{false, true} {
			got, _, err := st.Stations(bounded(t), transit.Query{Text: text, Limit: 1, Railway: railway}, fams)
			if err != nil || len(got) != 1 || got[0].EVA == nil || *got[0].EVA != eva {
				t.Errorf("%q (railway %v): %+v, %v", text, railway, got, err)
			}
		}
	}
}

// A station's register rows and equipment units are those whose reference
// names one of its DHIDs (dhidAmong), with the dhid: prefix or without it,
// with a quay after it or none: not a longer DHID that holds one of them
// (de:09998:9300 holds de:09998:930), not a reference that names no DHID,
// not a closed unit.
func TestAStationsFacilitiesAreThoseNamingItsDHIDExactly(t *testing.T) {
	st, _ := private(t,
		`insert into public.stops (gtfs_feed_key, id, name, geom, location_type)
		 values (1, 'de:09998:930', 'Lindenhof Süd', vf_test.point(null), 1) on conflict do nothing`,
		`insert into public.db_stations (station_no, name, content_hash, first_seen_at, last_seen_at, updated_at, ifopt, source_id)
		 values ('999000930', 'Lindenhof Süd', 'test', now(), now(), now(), 'de:09998:930', 'db_stada'),
		        ('999000931', 'Lindenhof Süd Gleis', 'test', now(), now(), now(), 'dhid:de:09998:930:1', 'db_stada'),
		        ('999009300', 'Lindenhofen', 'test', now(), now(), now(), 'de:09998:9300', 'db_stada'),
		        ('999000939', 'Ohne DHID', 'test', now(), now(), now(), null, 'db_stada'),
		        ('999000938', 'Kein DHID', 'test', now(), now(), now(), 'Lindenhof de:09998:930', 'db_stada')`,
		`insert into public.db_facilities (equipment_no, station_no, kind, state, state_since, first_seen_at, last_seen_at, source_feed, source_publisher, description)
		 values ('9990930', '999000930', 'elevator', 'active', now(), now(), now(), 'db_fasta', 'DB', 'a'),
		        ('9990931', '999000931', 'elevator', 'active', now(), now(), now(), 'db_fasta', 'DB', 'b'),
		        ('9999300', '999009300', 'elevator', 'active', now(), now(), now(), 'db_fasta', 'DB', 'c'),
		        ('9990939', '999000939', 'elevator', 'active', now(), now(), now(), 'db_fasta', 'DB', 'd'),
		        ('9990938', '999000938', 'elevator', 'active', now(), now(), now(), 'db_fasta', 'DB', 'e')`,
		`insert into public.station_equipment (equipment_id, kind, equipment_no, stop_place_id, description, first_seen_at, last_seen_at, closed_at, source_feed, source_publisher)
		 values ('diid:9990940', 'elevator', '9990940', 'dhid:de:09998:930:EdB', 'f', now(), now(), null, 'openstation_netex', 'DB'),
		        ('diid:9990941', 'elevator', '9990941', 'de:09998:930:1:2', 'g', now(), now(), null, 'openstation_netex', 'DB'),
		        ('diid:9990942', 'elevator', '9990942', 'de:09998:9301:1', 'h', now(), now(), null, 'openstation_netex', 'DB'),
		        ('diid:9990943', 'elevator', '9990943', 'Gleis 1', 'i', now(), now(), null, 'openstation_netex', 'DB'),
		        ('diid:9990944', 'elevator', '9990944', 'de:09998:930', 'j', now(), now(), now(), 'openstation_netex', 'DB'),
		        ('diid:9990945', 'elevator', '9990945', 'x de:09998:930', 'k', now(), now(), null, 'openstation_netex', 'DB')`,
		`insert into public.station_equipment_state (equipment_id, status, state, status_since, last_seen_at, known_equipment, source_feed, source_publisher)
		 select 'diid:' || g, 'available', 'active', now() - interval '1 day', now() - interval '1 minute', true, 'openstation_siri_fm', 'DB'
		   from generate_series(9990940, 9990945) g`)
	fs, err := st.Facilities(bounded(t), "1:de:09998:930", []string{"db_fasta", "openstation_siri_fm", "openstation_netex"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range fs {
		got = append(got, f.ID)
	}
	slices.Sort(got)
	want := []string{"equipment:diid:9990940", "equipment:diid:9990941", "fasta:9990930", "fasta:9990931"}
	if !slices.Equal(got, want) {
		t.Errorf("the station's facilities %v, want %v", got, want)
	}
}

// A list of stops reads each stop's station and facilities as the reads of
// one stop do, in the list's order, a stop named twice twice; a stop no
// station answers for is none.
func TestAListOfStopsReadsEachStopAsTheReadOfOne(t *testing.T) {
	st := seeded(t)
	var ids, fams []string
	owner(t, `select `+facilityStops, &ids)
	owner(t, `select array_agg(source_ref order by source_ref) from public.contract_sources`, &fams)
	ids = append(ids, ids[0])
	units := 0
	for _, at := range []time.Time{time.Now(), time.Now().Add(240 * time.Hour)} {
		got, err := st.StopFacilities(bounded(t), ids, fams, fams, at)
		if err != nil || len(got) != len(ids) {
			t.Fatalf("%d of %d stops, %v", len(got), len(ids), err)
		}
		for i, id := range ids {
			station, err := st.Station(bounded(t), id, fams)
			if errors.Is(err, transit.ErrNotFound) {
				if got[i] != nil {
					t.Errorf("%s: %+v, want none", id, got[i])
				}
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			fs, err := st.Facilities(bounded(t), id, fams, at)
			if err != nil {
				t.Fatal(err)
			}
			if got[i] == nil {
				t.Errorf("%s: none in the list, alone %+v", id, station)
				continue
			}
			units += len(fs)
			if !reflect.DeepEqual(got[i].Station, station) || len(got[i].Facilities) != len(fs) || (len(fs) > 0 && !reflect.DeepEqual(got[i].Facilities, fs)) {
				t.Errorf("%s in the list: %+v, alone: %+v %+v", id, *got[i], station, fs)
			}
		}
	}
	if units == 0 {
		t.Error("no stop answered a facility: the check proves nothing")
	}
}
