//go:build integration

package store_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// landJamEvent is a stored row of the road operator's listing of road at
// at, titled title (second line subtitle, or null), at lon/lat; a jam when
// jam, else a warning of no traffic type.
func landJamEvent(id, at, road, title, subtitle, lon, lat string, jam bool) string {
	kind, typ := "'warning'", "null"
	if jam {
		typ = "'stationaryTraffic'"
	}
	return fmt.Sprintf(`insert into public.autobahn_events (observed_at, road, kind, ext_id, title, subtitle, abnormal_traffic_type, delay_s, geom, extent, raw, raw_hash, source)
	 values ('%s', '%s', %s, '%s', '%s', %s, %s, null, 'SRID=4326;POINT(%s %s)'::geography, null, '{}'::jsonb, decode(md5('%s'), 'hex'), 'autobahn')`,
		at, road, kind, id, title, subtitle, typ, lon, lat, id)
}

// landJamSeed: today (Berlin 2026-03-29) the ledger swept 00:00 and 02:00
// Berlin (23:00Z and 01:00Z); "A9 | Stau Nord" listed in both, its newest
// row in the last hour at Tal (Land 16), an older one at Berg (Land 09);
// "A9 | Stau Süd" (no second line) at Berg, a newer warning of no traffic
// type at Tal; "A71 | weit" far from any Gemeinde; and yesterday's hour.
var landJamSeed = []string{
	`select vf_test.ensure_day('public.autobahn_events', '2026-03-28T23:30:00Z')`,
	`select vf_test.ensure_day('public.autobahn_events', '2026-03-29T01:30:00Z')`,
	`insert into public.autobahn_roads (road) values ('A9'), ('A71') on conflict do nothing`,
	`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, population, geom) values
	   ('city', 'Tal', 'tal', 'bkg_gvisys', 'vfr-16999101', '16999101', 100, st_setsrid(st_makepoint(11.0, 50.9), 4326)::geography),
	   ('city', 'Berg', 'berg', 'bkg_gvisys', 'vfr-09999101', '09999101', 100, st_setsrid(st_makepoint(11.5, 48.1), 4326)::geography)`,
	`insert into public.autobahn_jam_hours (hour_start, road, jam_titles, jam_subtitles) values
	   ('2026-03-28 22:00Z', 'A9', array['A9 | gestern'], array['']),
	   ('2026-03-28 23:00Z', 'A9', array['A9 | Stau Nord'], array['Nord']),
	   ('2026-03-29 01:00Z', 'A9', array['A9 | Stau Nord', 'A9 | Stau Süd'], array['Nord', '']),
	   ('2026-03-29 01:00Z', 'A71', array['A71 | weit'], array[''])`,
	landJamEvent("n-old", "2026-03-28T23:20:00Z", "A9", "A9 | Stau Nord", "'Nord'", "11.5", "48.1", true),
	landJamEvent("n-new", "2026-03-29T01:20:00Z", "A9", "A9 | Stau Nord", "'Nord'", "11.0", "50.9", true),
	landJamEvent("s", "2026-03-29T01:10:00Z", "A9", "A9 | Stau Süd", "null", "11.5", "48.1", true),
	landJamEvent("s-warn", "2026-03-29T01:40:00Z", "A9", "A9 | Stau Süd", "null", "11.0", "50.9", false),
	landJamEvent("w", "2026-03-29T01:15:00Z", "A71", "A71 | weit", "null", "5.0", "55.0", true),
}

// TestTheLandTimelinePlacesEachJamInItsLand: today's swept hours, and every
// jam the ledger listed, placed in the Land of the Gemeinde centre nearest
// its newest row of the last hour it was listed in (a jam of no traffic
// type is no jam's row); a jam near no Gemeinde has no Land. The places are
// kept for the day.
func TestTheLandTimelinePlacesEachJamInItsLand(t *testing.T) {
	st, cp := private(t, landJamSeed...)
	until := time.Date(2026, 3, 29, 2, 30, 0, 0, time.UTC)
	read, err := st.LandJamHours(bounded(t), until, 20_000)
	if err != nil {
		t.Fatal(err)
	}
	h0, h2 := time.Date(2026, 3, 28, 23, 0, 0, 0, time.UTC), time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC)
	if len(read.Swept) != 2 || !read.Swept[0].Equal(h0) || !read.Swept[1].Equal(h2) {
		t.Fatalf("swept %v", read.Swept)
	}
	want := []roads.LandJam{
		{Start: h0, Road: "A9", Title: "A9 | Stau Nord", Subtitle: "Nord", Land: "16"},
		{Start: h2, Road: "A71", Title: "A71 | weit"},
		{Start: h2, Road: "A9", Title: "A9 | Stau Nord", Subtitle: "Nord", Land: "16"},
		{Start: h2, Road: "A9", Title: "A9 | Stau Süd", Land: "09"},
	}
	if len(read.Jams) != len(want) {
		t.Fatalf("jams %+v", read.Jams)
	}
	for i, j := range read.Jams {
		if !j.Start.Equal(want[i].Start) || j.Road != want[i].Road || j.Title != want[i].Title || j.Subtitle != want[i].Subtitle || j.Land != want[i].Land {
			t.Errorf("jam %d: %+v, want %+v", i, j, want[i])
		}
	}
	// The day's places are kept: with the rows gone, the jams stand where
	// they were placed, and the next day places again.
	conn, err := cp.Owner(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	if _, err := conn.Exec(bounded(t), `delete from public.autobahn_events where road in ('A9', 'A71')`); err != nil {
		t.Fatal(err)
	}
	again, err := st.LandJamHours(bounded(t), until, 20_000)
	if err != nil || len(again.Jams) != 4 || again.Jams[0].Land != "16" || again.Jams[3].Land != "09" {
		t.Fatalf("kept: %+v %v", again.Jams, err)
	}
	if _, err := conn.Exec(bounded(t), `insert into public.autobahn_jam_hours (hour_start, road, jam_titles, jam_subtitles) values
	   ('2026-03-29 23:00Z', 'A9', array['A9 | Stau Nord'], array['Nord'])`); err != nil {
		t.Fatal(err)
	}
	next, err := st.LandJamHours(bounded(t), until.Add(24*time.Hour), 20_000)
	if err != nil || len(next.Jams) != 1 || next.Jams[0].Land != "" {
		t.Fatalf("the next day: %+v %v", next.Jams, err)
	}
	fst, f := faultyOn(t, cp.ReaderURL)
	call := func(ctx context.Context, s *store.Store) error {
		s.ForgetJamPlaces()
		_, err := s.LandJamHours(ctx, until, 20_000)
		return err
	}
	failEnds(t, fst, f, "LandJamHours", call)
	for _, name := range []string{"api_land_jam_hours", "api_land_jam_places"} {
		t.Run(name, func(t *testing.T) {
			f.armNamed(name)
			ctx, cancel := context.WithTimeout(context.Background(), testBound)
			defer cancel()
			err := call(ctx, fst)
			fired := f.hasFired()
			f.arm(0)
			if !fired || err == nil {
				t.Errorf("%s failed (%v) and the read answered %v", name, fired, err)
			}
		})
	}
}

// landJamBacklog: seventy more jams in the 02:00 Berlin hour on the A4,
// each with a row at Tal (Land 16): with the seed's three, more than one
// chunk to place.
var landJamBacklog = append(append([]string{}, landJamSeed...),
	`insert into public.autobahn_roads (road) values ('A4') on conflict do nothing`,
	`insert into public.autobahn_jam_hours (hour_start, road, jam_titles, jam_subtitles)
	 select '2026-03-29 01:00Z', 'A4', array(select 'A4 | Stau ' || g from generate_series(1, 70) g), array(select '' from generate_series(1, 70) g)`,
	`insert into public.autobahn_events (observed_at, road, kind, ext_id, title, subtitle, abnormal_traffic_type, delay_s, geom, extent, raw, raw_hash, source)
	 select '2026-03-29T01:20:00Z', 'A4', 'warning', 'a4-' || g, 'A4 | Stau ' || g, null, 'stationaryTraffic', null,
	        'SRID=4326;POINT(11.0 50.9)'::geography, null, '{}'::jsonb, decode(md5('a4-' || g), 'hex'), 'autobahn'
	   from generate_series(1, 70) g`,
)

// TestALandJamPlacementKeepsEachChunkItRead: a placement that fails on its
// second chunk keeps the first chunk's places, so the next read places only
// the rest, in one chunk.
func TestALandJamPlacementKeepsEachChunkItRead(t *testing.T) {
	_, cp := private(t, landJamBacklog...)
	st, f := faultyOn(t, cp.ReaderURL)
	until := time.Date(2026, 3, 29, 2, 30, 0, 0, time.UTC)
	f.armNamedAt("api_land_jam_places", 2)
	if _, err := st.LandJamHours(bounded(t), until, 20_000); err == nil || !f.hasFired() {
		t.Fatalf("the second chunk failed (%v) and the read answered %v", f.hasFired(), err)
	}
	f.armNamedAt("api_land_jam_places", 0)
	read, err := st.LandJamHours(bounded(t), until, 20_000)
	if err != nil {
		t.Fatal(err)
	}
	if n := f.runsOf(); n != 1 {
		t.Fatalf("the rest placed in %d reads, want 1: the first chunk was not kept", n)
	}
	var a4 int
	for _, j := range read.Jams {
		if j.Road == "A4" {
			a4++
			if j.Land != "16" {
				t.Errorf("%s in %q", j.Title, j.Land)
			}
		}
	}
	if a4 != 70 {
		t.Fatalf("%d A4 jams", a4)
	}
}

// TestALandJamReadWaitsItsTurnToPlace: while another read holds the placing
// turn, a read with jams to place waits; when its own time ends first it
// fails with that, and has read no placement. (Its ledger read shares the
// deadline: on a loaded machine it can end there first, which passes the
// test without reaching the wait.)
func TestALandJamReadWaitsItsTurnToPlace(t *testing.T) {
	_, cp := private(t, landJamSeed...)
	st, f := faultyOn(t, cp.ReaderURL)
	until := time.Date(2026, 3, 29, 2, 30, 0, 0, time.UTC)
	f.armNamedAt("api_land_jam_places", 0)
	release, err := st.HoldJamPlacing(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithTimeout(bounded(t), 300*time.Millisecond)
	defer cancel()
	if _, err := st.LandJamHours(ctx, until, 20_000); !errors.Is(err, context.DeadlineExceeded) || f.runsOf() != 0 {
		t.Fatalf("while another places: %v, %d placement reads", err, f.runsOf())
	}
}

// TestALandJamPlacementReadsItsConfiguredChunk: the placement reads
// db.land_jam_place_chunk jams at a time. The backlog takes two reads at the
// default 60 (TestALandJamPlacementKeepsEachChunkItRead), so it holds more
// than 60 jams, and at 6 it takes at least eleven.
func TestALandJamPlacementReadsItsConfiguredChunk(t *testing.T) {
	_, cp := private(t, landJamBacklog...)
	st, f := faultyOn(t, cp.ReaderURL, "VFAPI_DB_LAND_JAM_PLACE_CHUNK=6")
	if st.LandJamPlaceChunk() != 6 {
		t.Fatalf("the store places %d jams a read", st.LandJamPlaceChunk())
	}
	f.armNamedAt("api_land_jam_places", 0)
	if _, err := st.LandJamHours(bounded(t), time.Date(2026, 3, 29, 2, 30, 0, 0, time.UTC), 20_000); err != nil {
		t.Fatal(err)
	}
	if n := f.runsOf(); n < 11 {
		t.Fatalf("%d placement reads at a chunk of 6, want at least 11", n)
	}
}
