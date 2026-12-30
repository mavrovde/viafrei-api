//go:build integration

package store_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// The first departures of the stops around a point (api_stop_boards_next)
// make the boards every departure of the window makes: a question that names
// every mode reads those (api_stop_boards_calls), and so does one whose
// sources may not all be told.
func TestTheFirstDeparturesAreTheWholeBoards(t *testing.T) {
	st, cp := private(t, `refresh materialized view public.transit_stop_modes`) //nolint:misspell // the SQL keyword
	ctx := bounded(t)
	conn, err := cp.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var from time.Time
	var at geo.Point
	// The stop with the most calls in an hour of the timetable.
	if err := conn.QueryRow(ctx, `select date_trunc('hour', ((d.service_date + time '12:00') at time zone 'Europe/Berlin') - interval '12 hours' + st.departure) h,
		       min(st_y(sp.geom::geometry)), min(st_x(sp.geom::geometry))
		  from public.stop_times st
		  join public.stops sp on sp.gtfs_feed_key = st.gtfs_feed_key and sp.id = st.stop_id and sp.deleted_at is null and sp.geom is not null
		  join public.trips t on t.gtfs_feed_key = st.gtfs_feed_key and t.id = st.trip_id and t.deleted_at is null
		  join public.gtfs_service_dates d on d.gtfs_feed_key = t.gtfs_feed_key and d.service_id = t.service_id
		 where st.departure is not null and st.deleted_at is null and coalesce(st.pickup_type, 0) <> 1
		 group by 1, st.gtfs_feed_key, st.stop_id order by count(*) desc, 1, 2 limit 1`).Scan(&from, &at.Lat, &at.Lon); err != nil {
		t.Fatal(err)
	}
	fams := every(t)
	some := slices.DeleteFunc(slices.Clone(fams), func(f string) bool { return f != transit.TimetableFamily && f != "db_stada" })
	departures := 0
	for name, families := range map[string][]string{"every source": fams, "the timetable alone": some} {
		for _, perStop := range []int{1, 2, 4, 15} {
			q := transit.StopBoardsQuery{At: at, RadiusM: 5000, Limit: 20, PerStop: perStop, From: from, Window: 6 * time.Hour}
			got, err := st.StopBoards(bounded(t), q, families)
			if err != nil {
				t.Fatal(err)
			}
			q.Modes = transit.Modes
			want, err := st.StopBoards(bounded(t), q, families)
			if err != nil || len(got) != len(want) || len(got) == 0 {
				t.Fatalf("%s: %d boards, want %d (%v)", name, len(got), len(want), err)
			}
			for i := range want {
				departures += len(want[i].Board.Rows)
				if store.JSONOf(got[i].Board.Rows) != store.JSONOf(want[i].Board.Rows) || store.JSONOf(got[i].Lines) != store.JSONOf(want[i].Lines) {
					t.Errorf("%s, %d a stop, %s:\n%s\n%s\nwant\n%s\n%s", name, perStop, want[i].Stop.Name, store.JSONOf(got[i].Board.Rows), store.JSONOf(got[i].Lines),
						store.JSONOf(want[i].Board.Rows), store.JSONOf(want[i].Lines))
				}
			}
		}
	}
	if departures < 20 {
		t.Errorf("only %d departures compared", departures)
	}
}
