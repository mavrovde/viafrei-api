//go:build integration

package store_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestParkingNearSplitsTheTablesByLicence: a read of the tables of no
// share-alike licence and a read of the share-alike ones are the read of
// every table, split; each site says which it is and carries the stored
// kind and the publisher's id the twin rule compares; a report past its
// family's stale threshold says so.
func TestParkingNearSplitsTheTablesByLicence(t *testing.T) {
	req.Covers(t, "FR-PARK-002", "LIC-010")
	st := seeded(t)
	listed := families(t, st, "parking")
	var at geo.Point
	owner(t, `select st_y(geom::geometry), st_x(geom::geometry) from public.parking_facilities_bysa where geom is not null and closed_at is null order by id limit 1`, &at.Lat, &at.Lon)
	read := func(set parking.Tables, radius int) []parking.Site {
		t.Helper()
		got, _, _, err := st.ParkingNear(bounded(t), parking.Query{At: at, RadiusM: radius, Limit: 10000, Tables: set}, listed, listed, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range got {
			shared := strings.HasPrefix(s.ID, "bysa:") || strings.HasPrefix(s.ID, "odbl:")
			if s.ShareAlike != shared || s.StoredKind == "" {
				t.Errorf("site %s: shareAlike %v, stored kind %q", s.ID, s.ShareAlike, s.StoredKind)
			}
			if set == parking.TablesOwn && shared || set == parking.TablesShareAlike && !shared {
				t.Errorf("the set %d read %s", set, s.ID)
			}
		}
		return got
	}
	ids := func(sites []parking.Site) []string {
		var out []string
		for _, s := range sites {
			out = append(out, s.ID)
		}
		return slices.Sorted(slices.Values(out))
	}
	all, own, shared := read(parking.TablesAll, everywhere), read(parking.TablesOwn, everywhere), read(parking.TablesShareAlike, everywhere)
	if len(shared) == 0 || len(own) == 0 {
		t.Fatalf("the fixture no longer proves the split: %d own, %d share-alike", len(own), len(shared))
	}
	if split := ids(append(slices.Clone(own), shared...)); !slices.Equal(split, ids(all)) {
		t.Errorf("own and share-alike %v are not every table's %v", split, ids(all))
	}
	var withID int
	owner(t, `select count(*) from public.parking_facilities where external_id is not null and deleted_at is null`, &withID)
	carried := slices.DeleteFunc(read(parking.TablesOwn, everywhere*100), func(s parking.Site) bool { return s.ExternalID == nil })
	if withID > 0 && len(carried) == 0 {
		t.Errorf("no site carries the publisher's id (%d stored)", withID)
	}

	var (
		fid    string
		fAt    geo.Point
		report time.Time
		after  time.Duration
	)
	owner(t, `select 'p:' || f.id, st_y(f.geom::geometry), st_x(f.geom::geometry), o.observed_at, make_interval(secs => 3 * c.cadence_s)
from public.parking_facilities f join public.parking_occupancy o on o.facility_id = f.id join public.contract_sources c on c.source_ref = o.source_feed
where o.spaces_free is not null and c.cadence_s is not null and f.geom is not null and f.closed_at is null and f.deleted_at is null
order by o.observed_at desc limit 1`, &fid, &fAt.Lat, &fAt.Lon, &report, &after)
	stale := func(now time.Time) bool {
		t.Helper()
		got, _, _, err := st.ParkingNear(bounded(t), parking.Query{At: fAt, RadiusM: 1, Limit: 5}, listed, listed, now)
		i := slices.IndexFunc(got, func(s parking.Site) bool { return s.ID == fid })
		if err != nil || i < 0 || got[i].Occupancy == nil {
			t.Fatalf("read %+v: %v", got, err)
		}
		return got[i].Occupancy.Stale
	}
	if stale(report.Add(after)) || !stale(report.Add(after+time.Second)) {
		t.Errorf("the stale threshold of %s is not %v after its report", fid, after)
	}
}
