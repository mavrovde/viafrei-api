//go:build integration

package store_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// stopsNearPlant plants two feeds' timetables and refreshes the stop
// families from them: 5 000 stops on a grid 100 m apart, every 40th
// route rail, S-Bahn, underground or tram in turn and the rest bus (about
// 3 % of the families serve a mode other than the bus, near production's
// 4 %; a grid of 5 000 keeps each test inside the per-test bound, TST-012),
// and two stops at exactly the same point, one in each feed, served by a
// tram and a bus: the same stop in two feeds. The later feed's stop is
// written first. Then viafrei-database 0384's partial indexes, built here
// as the release that names it builds them.
var stopsNearPlant = []string{
	`insert into feeds (provider, feed_version, gtfs_feed_key, source_feed) values ('ta', 'v', 81, 'tie_a'), ('tb', 'v', 82, 'tie_b')`,
	`insert into stops (gtfs_feed_key, id, name, geom, location_type)
	   select 81 + g % 2, 's' || g, 'Halt ' || g, st_setsrid(st_makepoint(9 + (g % 200) * 0.0014, 49 + (g / 200) * 0.0009), 4326)::geography, 0
	     from generate_series(0, 4999) g`,
	`insert into stops (gtfs_feed_key, id, name, geom, location_type)
	   values (82, 'tie', 'Gleich', st_setsrid(st_makepoint(9.07007, 49.04504), 4326)::geography, 0),
	          (81, 'tie', 'Gleich', st_setsrid(st_makepoint(9.07007, 49.04504), 4326)::geography, 0)`,
	`insert into routes (gtfs_feed_key, id, route_type, short_name)
	   select k, 'r' || g, case when g % 40 = 0 then (array[2, 109, 1, 0])[(g / 40) % 4 + 1] else 3 end, 'L' || g
	     from generate_series(0, 999) g cross join (values (81), (82)) f(k)`,
	`insert into routes (gtfs_feed_key, id, route_type, short_name)
	   select k, r, t, r from (values (81), (82)) f(k), (values ('rt', 0), ('rb', 3)) r(r, t)`,
	`insert into trips (gtfs_feed_key, id, route_id, service_id)
	   select k, 't' || g, 'r' || g, 'daily' from generate_series(0, 999) g cross join (values (81), (82)) f(k)`,
	`insert into trips (gtfs_feed_key, id, route_id, service_id)
	   select k, 't' || r, r, 'daily' from (values (81), (82)) f(k), (values ('rt'), ('rb')) r(r)`,
	`insert into stop_times (gtfs_feed_key, trip_id, stop_sequence, stop_id, departure)
	   select s.gtfs_feed_key, 't' || (s.g / 20), s.g % 20, s.id, make_interval(mins => s.g % 20)
	     from (select gtfs_feed_key, id, substr(id, 2)::int g from stops where gtfs_feed_key in (81, 82) and id ~ '^s[0-9]+$') s`,
	`insert into stop_times (gtfs_feed_key, trip_id, stop_sequence, stop_id, departure)
	   select k, 't' || r, 0, 'tie', interval '1 minute' from (values (81), (82)) f(k), (values ('rt'), ('rb')) r(r)`,
	`refresh materialized view transit_stop_modes`, //nolint:misspell // the SQL keyword
	`create index if not exists transit_stop_modes_geom_rail on public.transit_stop_modes using gist (geom) where modes @> '{rail}'::text[]`,
	`create index if not exists transit_stop_modes_geom_sbahn on public.transit_stop_modes using gist (geom) where modes @> '{sbahn}'::text[]`,
	`create index if not exists transit_stop_modes_geom_subway on public.transit_stop_modes using gist (geom) where modes @> '{subway}'::text[]`,
	`create index if not exists transit_stop_modes_geom_tram on public.transit_stop_modes using gist (geom) where modes @> '{tram}'::text[]`,
	`vacuum analyse transit_stop_modes`,
	`analyse feeds`,
}

// #338: the stops near a position are determined where two families lie at
// exactly the same distance at the n-th place: each mode's branch takes
// them by their key (gtfs_feed_key, root_id) after the distance, as the
// legacy form now does, so both forms answer the same row on every run, in
// either plan; and each of rail, S-Bahn, underground and tram still reads
// its own partial index (viafrei-database 0384) nearest first, the bus the
// index over every family, under the custom and the generic plan.
// One test per plan mode, so that each stays inside the per-test bound (TST-012).
func TestStopsNearTakeATieByTheFamilysKeyFromTheModesOwnIndexCustomPlan(t *testing.T) {
	stopsNearTie(t, "force_custom_plan")
}

func TestStopsNearTakeATieByTheFamilysKeyFromTheModesOwnIndexGenericPlan(t *testing.T) {
	stopsNearTie(t, "force_generic_plan")
}

func stopsNearTie(t *testing.T, mode string) {
	t.Helper()
	req.Covers(t, "NFR-PERF-001")
	var sql string
	for _, s := range store.NamedReads() {
		if s.Name == "api_stops_near" {
			sql = s.SQL
		}
	}
	legacy := store.LegacyRead("api_stops_near")
	if sql == "" || legacy == "" {
		t.Fatal("api_stops_near or its legacy form is not registered")
	}
	_, pdb := private(t, stopsNearPlant...)
	ctx := bounded(t)
	conn, err := pgx.Connect(ctx, pdb.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	const types = "(float8, float8, float8, text[], int, text[])"
	for _, q := range []string{"prepare sn" + types + " as " + sql, "prepare sl" + types + " as " + legacy, "set random_page_cost = 1.1"} {
		if _, err := conn.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	rowsOf := func(stmt, args string) []string {
		t.Helper()
		rows, err := conn.Query(ctx, "execute "+stmt+args)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (string, error) {
			v, err := r.Values()
			return fmt.Sprint(v), err
		})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	tie := "(9.07007, 49.04504, 5000, '{tram,bus}', 1, '{tie_a,tie_b}')"
	wide := "(9.02, 49.05, 5000, '{rail,sbahn,subway,tram,bus,ferry}', 8, '{tie_a,tie_b}')"
	{
		if _, err := conn.Exec(ctx, "set plan_cache_mode = "+mode); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			got := rowsOf("sn", tie)
			if len(got) != 2 || !strings.HasPrefix(got[0], "[81:tie ") || !strings.HasPrefix(got[1], "[81:tie ") {
				t.Fatalf("%s: the tie at the first place answered %q, want the family of the lower feed key (81:tie) for the tram and the bus", mode, got)
			}
			if old := rowsOf("sl", tie); !slices.Equal(got, old) {
				t.Fatalf("%s: the tie: %q, the legacy form %q", mode, got, old)
			}
		}
		got := rowsOf("sn", wide)
		if len(got) < 5*8 {
			t.Fatalf("%s: %d rows around the grid, want 8 of each of five modes", mode, len(got))
		}
		if old := rowsOf("sl", wide); !slices.Equal(got, old) {
			t.Fatalf("%s: %q\nthe legacy form %q", mode, got, old)
		}
		plan := explain(t, ctx, conn, "explain (costs off) execute sn"+wide)
		for _, ix := range []string{"transit_stop_modes_geom_rail", "transit_stop_modes_geom_sbahn", "transit_stop_modes_geom_subway", "transit_stop_modes_geom_tram", "transit_stop_modes_geom on"} {
			if !strings.Contains(plan, "Index Scan using "+ix) {
				t.Errorf("%s: the stops near do not read %s, the whole plan:\n%s", mode, ix, plan)
			}
		}
		if n := strings.Count(plan, "Order By: (geom <->"); n < 5 {
			t.Errorf("%s: %d branches read their index nearest first, want 5 at least:\n%s", mode, n, plan)
		}
		// the families at most the n-th distance are found from the index by
		// that distance, not by the radius: never every family within it
		if n := strings.Count(plan, "::geography, (((max(("); n < 5 {
			t.Errorf("%s: %d branches find the families at the n-th distance from the index, want 5 at least:\n%s", mode, n, plan)
		}
	}
}

// explain runs an EXPLAIN on conn and joins its lines.
func explain(t *testing.T, ctx context.Context, conn *pgx.Conn, q string) string {
	t.Helper()
	rows, err := conn.Query(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(lines, "\n")
}

// A page near a position reads the nearest stops, then those within a reach
// of the last one (nearestPage). Five stops lie around (50, 1), west of the
// fixture's: one at the point, one 1001 m north and one 1003 m east, which on
// the sphere the index walks is the nearer of the two, and two feeds' stops
// at one point 1500 m away. Every page is the start of the whole list, the
// tie cut by the station's id, and says whether there is more.
func TestStationsNearAPositionAreCutWhereTheWholeListIs(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-001")
	st, _ := private(t,
		`insert into feeds (provider, feed_version, gtfs_feed_key, source_feed) values ('ta', 'v', 81, 'tie_a'), ('tb', 'v', 82, 'tie_b')`,
		`insert into stops (gtfs_feed_key, id, name, geom, location_type)
		   select k, id, 'Halt', st_setsrid(st_makepoint(lon, lat), 4326)::geography, 0
		     from (values (82, 'tie', 1, 50.013484), (81, 'tie', 1, 50.013484), (81, 'east', 1.0139909, 50),
		                  (81, 'north', 1, 50.0090022), (82, 'here', 1, 50)) v(k, id, lon, lat)`)
	whole := []string{"82:here", "81:north", "81:east", "81:tie", "82:tie"}
	both := []string{"tie_a", "tie_b"}
	for _, c := range []struct {
		name          string
		lat           float64
		radius, limit int
		fams, want    []string
		more          bool
	}{
		{"the nearest", 50, 5000, 1, both, whole[:1], true},
		{"past the point", 50, 5000, 2, both, whole[:2], true},
		{"up to the tie", 50, 5000, 3, both, whole[:3], true},
		{"through the tie", 50, 5000, 4, both, whole[:4], true},
		{"all", 50, 5000, 5, both, whole, false},
		{"fewer in the radius than the limit", 50, 1200, 5, both, whole[:3], false},
		{"few of the family", 50, 5000, 4, []string{"tie_b"}, []string{"82:here", "82:tie"}, false},
		{"none in the radius", 51, 500, 5, both, []string{}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			ss, more, err := st.Stations(bounded(t), transit.Query{At: &geo.Point{Lat: c.lat, Lon: 1}, RadiusM: c.radius, Limit: c.limit}, c.fams)
			if got := stationIDs(ss); err != nil || more != c.more || !slices.Equal(got, c.want) {
				t.Errorf("%v, more %v, want %v, more %v: %v", got, more, c.want, c.more, err)
			}
		})
	}
}
