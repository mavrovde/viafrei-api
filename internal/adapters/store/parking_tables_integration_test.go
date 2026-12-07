//go:build integration

package store_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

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
	plantShareAlike(t, bounded(t))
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

// plantShareAlike plants, the fixtures holding none, two share-alike sites
// (one CC BY-SA, one ODbL) where the first two of the platform's own lie, of
// their families and with their publishers' ids, and removes them when the
// test ends.
func plantShareAlike(t *testing.T, ctx context.Context) {
	t.Helper()
	o, err := pgx.Connect(ctx, db.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = o.Close(context.WithoutCancel(ctx)) }()
	if _, err := o.Exec(ctx, `insert into vf_seed.parking_facility (facility_id, name, parking_kind, operator_name, location, acceptance_required,
    source_ref, origin_key, recorded_at, changed_at, confidentiality)
  select k.prefix || (990000 + f.n), f.name, 'park_and_ride', f.operator, f.geom::geometry, false, f.source_feed, 'sa-' || f.id, f.first_seen_at, f.updated_at, f.confidentiality
  from (select x.*, row_number() over (order by x.id) n from public.parking_facilities x
        where x.geom is not null and x.closed_at is null and x.deleted_at is null order by x.id limit 2) f
  join (values (1, 'bysa:'), (2, 'odbl:')) k(n, prefix) on k.n = f.n`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := context.WithoutCancel(ctx)
		o, err := pgx.Connect(ctx, db.OwnerURL)
		if err == nil {
			_, err = o.Exec(ctx, `delete from public.parking_facilities_bysa where id = 990001;
delete from public.parking_facilities_odbl where id = 990002`)
			_ = o.Close(ctx)
		}
		if err != nil {
			t.Error(err)
		}
	})
}

// shareAlikeParkingCases are the position read's cases over the planted
// share-alike sites.
func shareAlikeParkingCases(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
	t.Helper()
	plantShareAlike(t, ctx)
	return casesOf(parkingCases(false, true))(t, ctx, c)
}

// shareAlikeNextCases are the next report's cases over the planted
// share-alike sites.
func shareAlikeNextCases(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
	t.Helper()
	plantShareAlike(t, ctx)
	return casesOf(parkingCases(false, false))(t, ctx, c)
}

func init() {
	namedCases["api_parking_near_share_alike"] = shareAlikeParkingCases
	namedCases["api_parking_next_near_share_alike"] = shareAlikeNextCases
}
