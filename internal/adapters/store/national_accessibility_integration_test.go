//go:build integration

package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/national"
)

// accessibilityOf is the national accessibility figure of a kind and state
// of one family: its count and its stop places (zero when absent).
func accessibilityOf(rows []national.Row, key, family string) (n, m int) {
	for _, r := range rows {
		if r.Section == "facilities" && r.Key == key && r.Family == family {
			if r.M != nil {
				m = *r.M
			}
			return r.N, m
		}
	}
	return 0, 0
}

// The national accessibility figure counts a DB facility at the stop place
// of its station's IFOPT, and a lift or escalator at the stop place of the
// DHID its reference names, one lookup per DHID however many references
// name it: three DB lifts (one station's IFOPT a stop place, one another
// DHID's, one no DHID) add three lifts and one stop place; three escalators
// out of service, two of whose references name one DHID and one no DHID,
// add three escalators and one stop place.
func TestTheNationalAccessibilityCountsEachFacilityAtItsStationsStopPlace(t *testing.T) {
	st, pdb := private(t)
	ctx := bounded(t)
	fams := []string{"db_fasta", "openstation_siri_fm"}
	read := func() []national.Row {
		t.Helper()
		r, err := st.National(ctx, "accessibility", fams, time.Now(), time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return r.Rows
	}
	before := read()
	conn, err := pgx.Connect(ctx, pdb.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	for _, q := range []string{
		`insert into public.stops (gtfs_feed_key, id, name, geom, location_type)
		 values (1, 'de:09998:940', 'Lindenhof Ost', vf_test.point(null), 1) on conflict do nothing`,
		`insert into public.db_stations (station_no, name, content_hash, first_seen_at, last_seen_at, updated_at, ifopt, source_id)
		 values ('999000940', 'Lindenhof Ost', 'test', now(), now(), now(), 'dhid:de:09998:940', 'db_stada'),
		        ('999000941', 'Lindenhof Ostwest', 'test', now(), now(), now(), 'de:09998:9401', 'db_stada'),
		        ('999000942', 'Elsewhere', 'test', now(), now(), now(), 'x:de:09998:940', 'db_stada')`,
		`insert into public.db_facilities (equipment_no, station_no, kind, state, state_since, first_seen_at, last_seen_at, source_feed, source_publisher, description)
		 values ('9990040', '999000940', 'elevator', 'inactive', now(), now(), now(), 'db_fasta', 'DB', 'zu Gleis 1'),
		        ('9990041', '999000941', 'elevator', 'inactive', now(), now(), now(), 'db_fasta', 'DB', 'zu Gleis 1'),
		        ('9990042', '999000942', 'elevator', 'inactive', now(), now(), now(), 'db_fasta', 'DB', 'zu Gleis 1')`,
		`insert into public.station_equipment (equipment_id, kind, equipment_no, stop_place_id, description, first_seen_at, last_seen_at, source_feed, source_publisher)
		 values ('diid:9990043', 'escalator', '9990043', 'dhid:de:09998:940', 'zur Halle', now(), now(), 'openstation_netex', 'DB'),
		        ('diid:9990044', 'escalator', '9990044', 'de:09998:940:1:2', 'zu Gleis 2', now(), now(), 'openstation_netex', 'DB'),
		        ('diid:9990045', 'escalator', '9990045', 'x:de:09998:940', 'zur Halle', now(), now(), 'openstation_netex', 'DB')`,
		`insert into public.station_equipment_state (equipment_id, status, state, status_since, last_seen_at, known_equipment, source_feed, source_publisher)
		 select e.equipment_id, 'notavailable', 'inactive', now() - interval '1 day', now() - interval '1 minute', true, 'openstation_siri_fm', 'DB'
		   from public.station_equipment e where e.equipment_id in ('diid:9990043', 'diid:9990044', 'diid:9990045')`,
	} {
		if _, err := conn.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	after := read()
	for _, c := range []struct{ key, family string }{{"elevator/inactive", "db_fasta"}, {"escalator/inactive", "openstation_siri_fm"}} {
		n0, m0 := accessibilityOf(before, c.key, c.family)
		n1, m1 := accessibilityOf(after, c.key, c.family)
		if n1-n0 != 3 || m1-m0 != 1 {
			t.Errorf("%s of %s: %d facilities at %d stop places, then %d at %d; want three more at one more", c.key, c.family, n0, m0, n1, m1)
		}
	}
	// Each figure names every list it was counted from: its units', their
	// stations' where a unit has a station's number alone, and the
	// timetable's, whose stops are the stations counted.
	for _, c := range []struct {
		key   string
		lists []string
	}{{"elevator/inactive", []string{"db_fasta", "db_stada", "delfi_static"}}, {"escalator/inactive", []string{"openstation_netex", "delfi_static"}}} {
		for _, r := range after {
			if r.Key == c.key && (r.Family == "db_fasta" || r.Family == "openstation_siri_fm") && r.N >= 3 && !slices.Equal(r.Lists, c.lists) {
				t.Errorf("%s of %s was counted from %v, want %v", r.Key, r.Family, r.Lists, c.lists)
			}
		}
	}
}
