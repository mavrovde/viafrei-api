//go:build integration

package store_test

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
)

// TestAUnitIsToldOnceWhicheverTableHoldsIt: a station's own units move from
// the DB facilities to the station equipment, where they carry the station's
// number and no stop place. Before, during and after the move each is told
// once, under the same id, with the state of the table that saw it last; the
// other list's row of the same unit stays left out; the national figure and
// the board of affected stations count it once.
func TestAUnitIsToldOnceWhicheverTableHoldsIt(t *testing.T) {
	st, pdb := private(t,
		// the guards ask for the source's facts, which come with its first run
		`alter table public.station_equipment disable trigger user`,
		`alter table public.station_equipment_state disable trigger user`,
		`insert into public.stops (gtfs_feed_key, id, name, geom, location_type)
		 values (1, 'de:09998:970', 'Lindenhof Sued', vf_test.point(null), 1) on conflict do nothing`,
		`insert into public.db_stations (station_no, name, content_hash, first_seen_at, last_seen_at, updated_at, ifopt, source_id)
		 values ('999000970', 'Lindenhof Sued', 'test', now(), now(), now(), 'de:09998:970', 'db_stada')`,
		`insert into public.station_equipment (equipment_id, kind, equipment_no, stop_place_id, first_seen_at, last_seen_at, source_feed, source_publisher)
		 values ('diid:9990070', 'elevator', '9990070', 'de:09998:970', now(), now(), 'openstation_netex', 'DB')`,
		`insert into public.station_equipment_state (equipment_id, status, state, status_since, last_seen_at, known_equipment, source_feed, source_publisher)
		 values ('diid:9990070', 'notavailable', 'inactive', now(), now(), true, 'openstation_siri_fm', 'DB')`)
	// Not compared with the frozen views (WithTest): they read the DB facilities
	// alone and know nothing of the move this test plants; the rows are asserted here.
	ctx, cancel := context.WithTimeout(context.Background(), testBound)
	defer cancel()
	conn, err := pgx.Connect(ctx, pdb.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	exec := func(sql string) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	var lifts string
	for _, r := range store.NamedReads() {
		if r.Name == "api_affected_lifts" {
			lifts = r.SQL
		}
	}
	all := []string{"db_fasta", "openstation_siri_fm", "openstation_netex"}
	units := func(families []string) map[string]string {
		t.Helper()
		fs, err := st.Facilities(ctx, "1:de:09998:970", families, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		for _, f := range fs {
			if got[f.ID] != "" {
				t.Errorf("%s is told twice", f.ID)
			}
			got[f.ID] = f.State + " " + f.Family
		}
		return got
	}
	country := func() (active, inactive int) {
		t.Helper()
		r, err := st.National(ctx, "accessibility", all, time.Now(), time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		active, _ = accessibilityOf(r.Rows, "elevator/active", "db_fasta")
		inactive, _ = accessibilityOf(r.Rows, "elevator/inactive", "db_fasta")
		return active, inactive
	}
	// lists are the source lists named beside the operator's lifts in service.
	lists := func() []string {
		t.Helper()
		r, err := st.National(ctx, "accessibility", all, time.Now(), time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range r.Rows {
			if row.Section == "facilities" && row.Key == "elevator/active" && row.Family == "db_fasta" {
				return row.Lists
			}
		}
		return nil
	}
	board := func() int {
		t.Helper()
		var n int
		if err := conn.QueryRow(ctx, `select coalesce(sum(n), 0)::int from (`+lifts+`) f(place, n, families) where place = '1:de:09998:970'`, all).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// old writes the DB facilities' rows of the two units, seen so many
	// minutes ago, moved the station equipment's.
	old := func(minutes int, first, second string) {
		exec(fmt.Sprintf(`insert into public.db_facilities (equipment_no, station_no, kind, state, state_since, first_seen_at, last_seen_at, source_feed, source_publisher)
			select n, '999000970', 'elevator', s, now(), now(), now() - make_interval(mins => %d), 'db_fasta', 'DB' from (values ('9990070', '%s'), ('9990071', '%s')) v(n, s)
			on conflict (equipment_no) do update set state = excluded.state, last_seen_at = excluded.last_seen_at`, minutes, first, second))
	}
	listed := func() {
		exec(`insert into public.station_equipment (equipment_id, kind, equipment_no, station_no, first_seen_at, last_seen_at, source_feed, source_publisher)
			select 'fasta:' || n, 'elevator', n, '999000970', now(), now(), 'db_fasta', 'DB' from (values ('9990070'), ('9990071')) v(n) on conflict do nothing`)
	}
	moved := func(minutes int, first, second string) {
		listed()
		exec(fmt.Sprintf(`insert into public.station_equipment_state (equipment_id, status, state, status_since, last_seen_at, known_equipment, source_feed, source_publisher)
			select 'fasta:' || n, s, s, now(), now() - make_interval(mins => %d), true, 'db_fasta', 'DB' from (values ('9990070', '%s'), ('9990071', '%s')) v(n, s)
			on conflict (equipment_id) do update set state = excluded.state, last_seen_at = excluded.last_seen_at`, minutes, first, second))
	}
	active0, inactive0 := country()
	on, off := "active db_fasta", "inactive db_fasta"
	two := func(first, second string) map[string]string {
		return map[string]string{"fasta:9990070": first, "fasta:9990071": second}
	}
	one := map[string]string{"fasta:9990070": on}
	other := map[string]string{"equipment:diid:9990070": "inactive openstation_siri_fm"}
	for _, c := range []struct {
		name             string
		do               func()
		want             map[string]string
		active, inactive int
		board            int
	}{
		{"only the other list holds the unit", func() {}, other, 0, 0, 1},
		{"before the move", func() { old(1, "active", "inactive") }, two(on, off), 1, 1, 1},
		{"listed anew without a state yet", listed, two(on, off), 1, 1, 1},
		{"both, the new table seen last", func() { moved(0, "inactive", "active") }, two(off, on), 1, 1, 1},
		{"both, the old table seen last", func() { moved(2, "inactive", "active") }, two(on, off), 1, 1, 1},
		{"after the move, the old rows left behind", func() { moved(0, "active", "active"); old(24*60, "inactive", "inactive") }, two(on, on), 2, 0, 0},
		{"a unit closed since", func() {
			exec(`update public.station_equipment set closed_at = now() where equipment_id = 'fasta:9990071'`)
		}, one, 1, 0, 0},
		{"the old rows gone", func() { exec(`delete from public.db_facilities where equipment_no like '999007%'`) }, one, 1, 0, 0},
	} {
		c.do()
		if got := units(all); !maps.Equal(got, c.want) {
			t.Errorf("%s: the station's units %v, want %v", c.name, got, c.want)
		}
		if a, i := country(); a-active0 != c.active || i-inactive0 != c.inactive {
			t.Errorf("%s: %d active and %d inactive more in the country, want %d and %d", c.name, a-active0, i-inactive0, c.active, c.inactive)
		}
		if n := board(); n != c.board {
			t.Errorf("%s: %d out of service on the board, want %d", c.name, n, c.board)
		}
	}
	// The station of a unit with no stop place is found in the stations' list,
	// so that list is named beside the unit's own and the stop places'. No
	// other row of the figure brings it: the DB facilities, whose stations
	// come from the same list, are gone.
	exec(`delete from public.db_facilities`)
	if got, want := lists(), []string{"db_fasta", "db_stada", "delfi_static"}; !slices.Equal(slices.Sorted(slices.Values(got)), want) {
		t.Errorf("a unit without a stop place is read from the lists %v, want %v", got, want)
	}
	// a key that may not read the operator's family is told the other list's row
	if got := units(all[1:]); !maps.Equal(got, other) {
		t.Errorf("without the operator's family: %v, want %v", got, other)
	}
}
