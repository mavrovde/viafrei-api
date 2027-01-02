//go:build integration

package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/pgtest"
)

// mapSeed is a closure in force on A99 titled on A99 and A8, an A97 jam
// warning swept an hour before, a motorway summary of two roads, and the
// location code points of two roads: A96 chained (a line), A95 a lone point
// (none).
var mapSeed = []string{
	`select vf_test.ensure_day('public.autobahn_events', now()), vf_test.ensure_day('public.autobahn_events', now() - interval '1 hour')`,
	`insert into public.autobahn_roads (road) values ('A99'), ('A97'), ('A8') on conflict do nothing`,
	`insert into public.autobahn_events (observed_at, road, kind, ext_id, title, subtitle, abnormal_traffic_type, delay_s, geom, extent, raw, raw_hash, source)
	 values (now() - interval '1 minute', 'A99', 'closure', 'f1', 'A99 / A8 | Vollsperrung', 'München -> Salzburg', null, null, 'SRID=4326;POINT(11.8 48.2)'::geography, '48.2,11.8,48.21,11.8',
	         jsonb_build_object('description', jsonb_build_array('Vollsperrung'), 'isBlocked', 'true', 'startTimestamp', to_char((now() - interval '1 day') at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"')),
	         decode(md5('f1'), 'hex'), 'autobahn'),
	        (now() - interval '1 minute', 'A99', 'warning', 'j1', 'A99 | AS Musterau - AS Testheim', 'München -> Salzburg', 'STATIONARY_TRAFFIC', 1200, 'SRID=4326;POINT(11.6 48.1)'::geography, '48.1,11.6,48.2,11.6',
	         jsonb_build_object('description', jsonb_build_array('Stau')), decode(md5('j1'), 'hex'), 'autobahn'),
	        (now() - interval '1 minute', 'A8', 'roadworks', 'r8', 'A8 | Baustelle', 'München -> Stuttgart', null, null, 'SRID=4326;POINT(11.4 48.2)'::geography, '48.2,11.4,48.21,11.4',
	         jsonb_build_object('description', jsonb_build_array('Baustelle'), 'isBlocked', 'false', 'startTimestamp', to_char((now() - interval '1 day') at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"')),
	         decode(md5('r8'), 'hex'), 'autobahn'),
	        (now() - interval '1 hour', 'A97', 'warning', 'w9', 'A97 | Stau', 'Nord -> Süd', 'QUEUING_TRAFFIC', 300, 'SRID=4326;POINT(11.9 48.3)'::geography, '48.3,11.9,48.31,11.9',
	         jsonb_build_object('description', jsonb_build_array('Stau')), decode(md5('w9'), 'hex'), 'autobahn')`,
	`insert into public.motorway_summary (road, refreshed_at, read_at, tick, closures, jams, warnings, roadworks, worst, sources)
	 values ('A99', now(), now() - interval '1 minute', now() - interval '1 minute', 1, 1, 0, 1, '{"kind": "warning", "delay_s": 1080}', '{autobahn}'),
	        ('A96', now(), now() - interval '1 minute', now() - interval '1 minute', 0, 0, 2, 0, null, '{autobahn}')`,
	`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, name, pos_off_lcd, geom)
	 values (58, 1, 990101, '1.0', 'P', 1, 3, 'A96', null, 990102, 'SRID=4326;POINT(10.1 48.1)'), (58, 1, 990102, '1.0', 'P', 1, 3, 'A96', null, null, 'SRID=4326;POINT(10.2 48.2)'),
	        (58, 1, 990103, '1.0', 'P', 1, 3, 'A95', null, null, 'SRID=4326;POINT(10.3 48.3)')`,
}

func checkA96(t *testing.T, lines []roads.MapLine) {
	t.Helper()
	var a96 *roads.MapLine
	for i, l := range lines {
		if l.Road == "A95" {
			t.Errorf("a lone point drew a line: %+v", l)
		}
		if l.Road == "A96" {
			a96 = &lines[i]
		}
	}
	if a96 == nil || len(a96.Chains) != 1 || len(a96.Chains[0]) != 2 || a96.Chains[0][0] != (roads.LatLon{Lat: 48.1, Lon: 10.1}) {
		t.Fatalf("A96 %+v of %d lines", a96, len(lines))
	}
}

// The lines read on every call with the snapshot off, and from the snapshot
// renewed with the road shapes when it is on.
func TestTheLiveMapDrawsEveryChainedRoad(t *testing.T) {
	_, pdb := private(t, mapSeed...)
	off, f := faultyOn(t, pdb.ReaderURL)
	lines, err := off.MotorwayLines(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	checkA96(t, lines)
	// Off, every call reads: a lost connection fails the next one.
	f.arm(1)
	if _, err := off.MotorwayLines(bounded(t)); err == nil {
		t.Error("the snapshot answered with it off")
	}
	cfg, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_URL=" + pdb.ReaderURL}, RequireSecrets: true})
	if err != nil {
		t.Fatal(err)
	}
	on, err := store.Open(bounded(t), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(on.Close)
	if err := on.WarmRoads(lapped(t)); err != nil {
		t.Fatal(err)
	}
	// The points dropped after the background read: the snapshot still
	// draws them.
	conn, err := pgx.Connect(bounded(t), pdb.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	if _, err := conn.Exec(bounded(t), `delete from public.tmc_locations where lcd in (990101, 990102)`); err != nil {
		t.Fatal(err)
	}
	if lines, err = on.MotorwayLines(bounded(t)); err != nil {
		t.Fatal(err)
	}
	checkA96(t, lines)
}

func TestTheLiveMapsCountsNowAreTheSummarys(t *testing.T) {
	st, _ := private(t, mapSeed...)
	c, err := st.MotorwayCountsNow(bounded(t), []string{"autobahn"}, time.Now(), 30*time.Minute)
	if err != nil || len(c) != 2 || c["A99"] != (roads.SituationCounts{Closures: 1, Jams: 1, Roadworks: 1}) || c["A96"] != (roads.SituationCounts{Warnings: 2}) {
		t.Fatalf("%+v %v", c, err)
	}
	// Past its freshness, or of a family the key may not read, none.
	if c, err = st.MotorwayCountsNow(bounded(t), []string{"autobahn"}, time.Now().Add(time.Hour), 30*time.Minute); err != nil || len(c) != 0 {
		t.Errorf("stale: %+v %v", c, err)
	}
	if c, err = st.MotorwayCountsNow(bounded(t), []string{"roads_alpha"}, time.Now(), 30*time.Minute); err != nil || len(c) != 0 {
		t.Errorf("not permitted: %+v %v", c, err)
	}
}

// A past frame counts each road at its latest sweep within half an hour
// before the instant, as the summary counts: on A99 the jam and the closure
// in force; on A8, swept itself, its works and that closure, whose title
// names A8 too; a road without a sweep counts nothing; with no sweep of any
// road the frame is unknown.
func TestALiveMapFrameCountsEachRoadAtItsSweep(t *testing.T) {
	inEitherTable(t, mapSeed, framesCountEachRoad)
}

func framesCountEachRoad(t *testing.T, st *store.Store, _ *pgtest.DB) {
	at := time.Now()
	refs := []string{"A8", "A96", "A97", "A99"}
	c, err := st.MotorwayFrame(bounded(t), refs, at)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]roads.SituationCounts{"A99": {Closures: 1, Jams: 1}, "A8": {Closures: 1, Roadworks: 1}, "A96": {}, "A97": {}}
	if len(c) != len(want) {
		t.Fatalf("frame %+v", c)
	}
	for r, w := range want {
		if c[r] != w {
			t.Errorf("%s: %+v, want %+v", r, c[r], w)
		}
	}
	// Just after A97's sweep an hour before: that sweep alone, a jam warning.
	if c, err = st.MotorwayFrame(bounded(t), refs, at.Add(-59*time.Minute)); err != nil || c["A97"] != (roads.SituationCounts{Jams: 1}) || c["A99"] != (roads.SituationCounts{}) {
		t.Errorf("an hour before: %+v %v", c, err)
	}
	// Two hours before: no sweep at all.
	if c, err = st.MotorwayFrame(bounded(t), refs, at.Add(-2*time.Hour)); err != nil || c != nil {
		t.Errorf("no sweep: %+v %v", c, err)
	}
}

// A settled frame of today, and the frame of the hour now is in for a
// minute, are answered without a read; a frame of the Berlin day before,
// which the slider no longer offers (roads.FrameHours), is dropped when
// today's frame is kept and is read again. The frame cache runs on a fixed
// clock, in the first hour of a Berlin day (no hour of it is settled yet)
// and at midday, so the test holds at any hour of the wall clock.
func TestASettledFrameIsKept(t *testing.T) {
	_, pdb := private(t, mapSeed...)
	st, f := faultyOn(t, pdb.ReaderURL)
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	refs := []string{"A99"}
	for _, c := range []struct {
		name    string
		now     time.Time
		settled bool
	}{
		{"00:30 Berlin", time.Date(2026, 12, 5, 0, 30, 0, 0, berlin), false},
		{"12:30 Berlin", time.Date(2026, 12, 4, 12, 30, 0, 0, berlin), true},
	} {
		t.Run(c.name, func(t *testing.T) {
			now := func() time.Time { return c.now }
			hours := roads.FrameHours(c.now)
			// The last second of the Berlin day before, read first.
			yesterday := hours[0].At.Add(-time.Second)
			ats := []time.Time{yesterday}
			var settled []time.Time
			for _, h := range hours {
				if h.At.Before(c.now.Truncate(time.Hour)) {
					settled = append(settled, h.At)
				}
			}
			if (len(settled) > 0) != c.settled {
				t.Fatalf("settled hours of today at %s: %v", c.name, settled)
			}
			ats = append(append(ats, settled...), c.now)
			for _, at := range ats {
				if _, err := st.MotorwayFrameAt(bounded(t), refs, at, now); err != nil {
					t.Fatal(err)
				}
			}
			f.arm(1)
			defer f.arm(0)
			for _, at := range settled {
				if _, err := st.MotorwayFrameAt(bounded(t), refs, at, now); err != nil {
					t.Errorf("the settled frame at %s was read again: %v", at, err)
				}
			}
			// The current hour's frame answers for a minute after its read
			// (db.map_frame_fresh_for; the bound itself is the unit test's).
			if _, err := st.MotorwayFrameAt(bounded(t), refs, c.now, now); err != nil {
				t.Errorf("the current hour's frame was read again inside its bound: %v", err)
			}
			if _, err := st.MotorwayFrameAt(bounded(t), refs, yesterday, now); err == nil || !f.hasFired() {
				t.Errorf("the frame of the day before was kept: %v", err)
			}
		})
	}
}

func TestTheLiveMapsReadsFailOnEachStatement(t *testing.T) {
	_, pdb := private(t, mapSeed...)
	fst, f := faultyOn(t, pdb.ReaderURL)
	failEach(t, fst, f, "MotorwayLines", func(ctx context.Context, s *store.Store) error { _, err := s.MotorwayLines(ctx); return err })
	failEach(t, fst, f, "MotorwayCountsNow", func(ctx context.Context, s *store.Store) error {
		_, err := s.MotorwayCountsNow(ctx, []string{"autobahn"}, time.Now(), 30*time.Minute)
		return err
	})
	// The current hour's frame, never kept: each statement of each call.
	failEach(t, fst, f, "MotorwayFrame", func(ctx context.Context, s *store.Store) error {
		_, err := s.MotorwayFrame(ctx, []string{"A99"}, time.Now())
		return err
	})
}
