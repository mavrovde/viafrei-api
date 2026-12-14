//go:build integration

package store_test

import (
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// sharingNearestSeed: around (70 N, 30 W), far from every fixture, an
// open system with two stations at one spot 223 m north (a tie: b filed
// before a), a closed station of it 55 m north, a station of a system not
// admitted 111 m north, and a station 333 m north of a system whose feed a
// source rule excludes (the feed is set past the publisher check, so the
// rule's exclusion is reached). The excluded system's station and a have a
// count of the hour before.
var sharingNearestSeed = []string{
	`do $$ declare c text; begin
	   select conname into c from pg_constraint where conrelid = 'public.gbfs_systems'::regclass and pg_get_constraintdef(oid) like '%source_feed = publisher%';
	   execute format('alter table public.gbfs_systems drop constraint %I', c);
	 end $$`,
	`insert into public.gbfs_systems (system_id, publisher, name, license_id, admitted, refused_reason, licence_basis, licence_read_at, status_seen_at,
	   first_seen_at, last_seen_at, source_feed, source_publisher) values
	   ('tz_open', 'gbfs_nextbike', 'Open', 'CC0-1.0', true, null, 'stated', now(), now(), now(), now(), 'gbfs_nextbike', 'gbfs_nextbike'),
	   ('tz_shut', 'gbfs_nextbike', 'Shut', null, false, 'not admitted (test)', null, now(), now(), now(), now(), 'gbfs_nextbike', 'gbfs_nextbike'),
	   ('tz_ris', 'gbfs_nextbike', 'Excluded', 'CC0-1.0', true, null, 'stated', now(), now(), now(), now(), 'gbfs_ris_probe', 'gbfs_nextbike')`,
	`insert into public.gbfs_stations (system_id, station_id, name, geom, closed_at, first_seen_at, last_seen_at, source_feed, source_publisher) values
	   ('tz_open', 'closed', 'Closed', st_setsrid(st_makepoint(-30, 70.0005), 4326)::geography, now(), now(), now(), 'gbfs_nextbike', 'gbfs_nextbike'),
	   ('tz_shut', 'near', 'Not admitted', st_setsrid(st_makepoint(-30, 70.001), 4326)::geography, null, now(), now(), 'gbfs_nextbike', 'gbfs_nextbike'),
	   ('tz_open', 'b', 'Tie b', st_setsrid(st_makepoint(-30, 70.002), 4326)::geography, null, now(), now(), 'gbfs_nextbike', 'gbfs_nextbike'),
	   ('tz_open', 'a', 'Tie a', st_setsrid(st_makepoint(-30, 70.002), 4326)::geography, null, now(), now(), 'gbfs_nextbike', 'gbfs_nextbike'),
	   ('tz_ris', 'r', 'Excluded count', st_setsrid(st_makepoint(-30, 70.003), 4326)::geography, null, now(), now(), 'gbfs_nextbike', 'gbfs_nextbike')`,
	`select vf_test.ensure_day('public.gbfs_station_status', now() - interval '1 hour')`,
	`insert into public.gbfs_station_status (observed_at, system_id, station_id, vehicles_available) values
	   (now() - interval '1 hour', 'tz_open', 'a', 3),
	   (now() - interval '1 hour', 'tz_ris', 'r', 5)`,
}

// The nearest station is the GiST walk's first that is open, of an
// admitted system and of the key's families; of stations tied at that
// distance, the first by id. No station within 100 km is none.
func TestTheNearestSharingStationIsTheFirstByDistanceThenID(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	st, _ := private(t, sharingNearestSeed...)
	near := func(lat, lon float64, fams ...string) []transit.SharingStation {
		t.Helper()
		got, err := st.SharingNearest(bounded(t), transit.SharingQuery{At: geo.Point{Lat: lat, Lon: lon}, Now: time.Now()}, fams)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	// From the spot: the closed station and the one of a system not
	// admitted lie nearer; the tie at 223 m answers a, never b.
	if got := near(70, -30, "gbfs_nextbike"); len(got) != 1 || got[0].ID != "tz_open:a" || got[0].DistanceM != 223 || got[0].SystemName == nil || *got[0].SystemName != "Open" {
		t.Errorf("nearest %+v", got)
	}
	// Standing on the tied spot: both at 0 m, a first.
	if got := near(70.002, -30, "gbfs_nextbike"); len(got) != 1 || got[0].ID != "tz_open:a" || got[0].DistanceM != 0 {
		t.Errorf("on the tie %+v", got)
	}
	// 1 100 km south: nothing within 100 km.
	if got := near(60, -30, "gbfs_nextbike"); len(got) != 0 {
		t.Errorf("beyond 100 km %+v", got)
	}
	// A family the key may not read answers none.
	if got := near(70, -30, "gbfs_donkey"); len(got) != 0 {
		t.Errorf("another family %+v", got)
	}
}

// The stations within the radius are nearest first, a tie by id; a count
// is read unless the station's system feed is excluded by its source rule,
// decided once a feed.
func TestTheSharingStationsSkipTheCountOfAnExcludedSystemFeed(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	st, _ := private(t, sharingNearestSeed...)
	got, err := st.SharingStations(bounded(t), transit.SharingQuery{At: geo.Point{Lat: 70, Lon: -30}, RadiusM: 1000, Now: time.Now()}, []string{"gbfs_nextbike"})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range got {
		ids = append(ids, s.ID)
	}
	if len(got) != 3 || ids[0] != "tz_open:a" || ids[1] != "tz_open:b" || ids[2] != "tz_ris:r" {
		t.Fatalf("stations %v", ids)
	}
	if v := got[0].VehiclesAvailable; v == nil || *v != 3 {
		t.Errorf("a's count %v", v)
	}
	if got[1].VehiclesAvailable != nil || got[2].VehiclesAvailable != nil {
		t.Errorf("b has no count and r's system feed is excluded: %v %v", got[1].VehiclesAvailable, got[2].VehiclesAvailable)
	}
}
