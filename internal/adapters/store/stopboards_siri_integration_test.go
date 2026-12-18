//go:build integration

package store_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// TestStopBoardsMatchTheEstimatedTimetableByEveryRef: a stop board takes a
// call's estimated-timetable figure through each of the four refs its stop
// point is known by in that timetable (#338: the refs are read once per stop
// point, beside the stop): the stop point's own id, its parent's, an EVA
// number of the parent's station, and a bridged pair (an EVA number paired
// with the stop, taken only for a call bound where the trip is). One figure
// is planted at a time, each with its own delay, so a board that drops any
// ref kind, or every one, fails here. Read under the parity hook, the frozen
// board compares the same rows.
func TestStopBoardsMatchTheEstimatedTimetableByEveryRef(t *testing.T) {
	var (
		stop, line, parent, headsign, trip string
		order                              int
		dep, day                           time.Time
		at                                 geo.Point
	)
	if !fixtureRow(t, `select st.stop_id, st.stop_sequence, coalesce(nullif(btrim(r.short_name), ''), btrim(r.long_name)),
		       ((d.service_date + time '12:00') at time zone 'Europe/Berlin') - interval '12 hours' + st.departure,
		       sp.parent_id, btrim(t.headsign), st_y(sp.geom::geometry), st_x(sp.geom::geometry), t.id, d.service_date
		  from public.stop_times st
		  join public.stops sp on sp.gtfs_feed_key = st.gtfs_feed_key and sp.id = st.stop_id and sp.deleted_at is null and sp.parent_id is not null and sp.parent_id <> sp.id
		  join public.trips t on t.gtfs_feed_key = st.gtfs_feed_key and t.id = st.trip_id and t.deleted_at is null and nullif(btrim(t.headsign), '') is not null
		  join public.routes r on r.gtfs_feed_key = t.gtfs_feed_key and r.id = t.route_id and r.deleted_at is null and nullif(btrim(r.short_name), '') is not null
		  join public.gtfs_service_dates d on d.gtfs_feed_key = t.gtfs_feed_key and d.service_id = t.service_id
		 where st.gtfs_feed_key = 1 and st.departure is not null and st.deleted_at is null and coalesce(st.pickup_type, 0) <> 1
		   and exists (select 1 from public.stop_times nx join public.stops np on np.gtfs_feed_key = nx.gtfs_feed_key and np.id = nx.stop_id
		               where nx.gtfs_feed_key = st.gtfs_feed_key and nx.trip_id = st.trip_id and nx.stop_sequence > st.stop_sequence and nx.deleted_at is null
		                 and coalesce(np.parent_id, np.id) <> sp.parent_id)
		 order by 4, t.id limit 1`, &stop, &order, &line, &dep, &parent, &headsign, &at.Lat, &at.Lon, &trip, &day) {
		dbAsk(t, "the fixtures hold no boarding call at a stop point with a parent, on a trip with a headsign and a later stop: no figure to plant")
	}
	journey := "1:" + trip + ":" + day.Format("20060102")
	fams := every(t)
	st, cp := private(t,
		`refresh materialized view public.transit_stop_modes`, //nolint:misspell // the SQL keyword
		`update control.feed_state set last_success_at = now() where ledger = 'feed' and key = 'delfi_sa_alpha'`)
	ctx := bounded(t)
	conn, err := cp.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	plant := func(sql string) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	call := func() (transit.Departure, bool) {
		t.Helper()
		bs, err := st.StopBoards(bounded(t), transit.StopBoardsQuery{At: at, RadiusM: 300, Limit: 4, PerStop: 15, From: dep, Window: time.Minute}, fams)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range bs {
			if j := slices.IndexFunc(b.Board.Rows, func(d transit.Departure) bool { return d.JourneyID == journey && d.CallOrder == order }); j >= 0 {
				return b.Board.Rows[j], true
			}
		}
		return transit.Departure{}, false
	}
	const eva, bridged = "9099001", "9099002"
	for _, k := range []struct {
		kind, ref, destination string
		minutes                int
		support, undo          string
	}{
		{kind: "own id", ref: stop, minutes: 17},
		{kind: "parent", ref: parent, minutes: 23},
		{kind: "station EVA", ref: eva, minutes: 29,
			support: fmt.Sprintf(`insert into public.db_stations (station_no, name, content_hash, first_seen_at, last_seen_at, updated_at, ifopt, source_id, eva_no, eva_nos)
			 values ('999099001', 'Planted', 'test', now(), now(), now(), %s, 'db_stada', '%s', '{%s}')`, quoted([]string{parent}), eva, eva),
			undo: `delete from public.db_stations where station_no = '999099001'`},
		{kind: "bridged pair", ref: bridged, destination: headsign, minutes: 31,
			support: fmt.Sprintf(`insert into public.delfi_siri_et_stop_pairs (dhid, station_dhid, eva, matches, first_seen_at, confirmed_at) values (%s, %s, '%s', 1, now(), now())`, quoted([]string{stop}), quoted([]string{parent}), bridged),
			undo:    fmt.Sprintf(`delete from public.delfi_siri_et_stop_pairs where eva = '%s'`, bridged)},
	} {
		if k.support != "" {
			plant(k.support)
		}
		plant(fmt.Sprintf(`insert into public.delfi_siri_et_calls_latest (stop_ref, service_day, journey_ref, visit, source_feed, observed_at, line, aimed_dep, delay_s, recorded, cancelled, journey_cancelled, destination)
			values (%s, %s, 'planted', 1, 'delfi_sa_alpha', now(), %s, '%s', %d, false, false, false, %s)`,
			quoted([]string{k.ref}), quoted([]string{dep.Format(time.DateOnly)}), quoted([]string{line}), dep.Format(time.RFC3339), k.minutes*60, nullable(k.destination)))
		if d, ok := call(); !ok || !d.Live || d.DelayMin == nil || *d.DelayMin != k.minutes {
			t.Errorf("%s: the figure planted at %s is not the call's: %+v %v", k.kind, k.ref, d, ok)
		}
		plant(`delete from public.delfi_siri_et_calls_latest where journey_ref = 'planted'`)
		if k.undo != "" {
			plant(k.undo)
		}
	}
}

// nullable is s quoted, or null when it is empty.
func nullable(s string) string {
	if s == "" {
		return "null"
	}
	return quoted([]string{s})
}
