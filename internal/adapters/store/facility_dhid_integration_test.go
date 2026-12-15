//go:build integration

package store_test

import (
	"slices"
	"testing"
	"time"
)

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
