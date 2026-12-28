//go:build integration

package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
)

// A report is as old as its publisher states, however often the source repeats
// it (#599: a car park read "200 of 550 free" for a month), and a size of 0 is
// no size.
func TestAParkingReportIsAsOldAsItsPublisherStates(t *testing.T) {
	// The platform dated a figure by its receipt, also where the publisher states an older time.
	store.UnknownToThePlatform(t)
	st, db := private(t,
		`insert into public.parking_facilities (id, source_feed, external_id, kind, name, geom, attribution_id, first_seen_at, updated_at)
	 overriding system value select v.id, p.source_feed, 'stated-' || v.id, 'car_park', 'Stated', p.geom, p.attribution_id, now(), now()
	 from public.parking_facilities p, (values (970101), (970102), (970103)) v(id) where p.id = 1`,
		`insert into public.parking_occupancy (facility_id, source_feed, observed_at, feed_ts, raw, spaces_free, spaces_total, status)
	 select v.id, o.source_feed, o.observed_at, o.observed_at + v.stated, '{}', v.free, v.total, v.status
	 from (select source_feed, observed_at from public.parking_occupancy where facility_id = 1 order by observed_at limit 1) o,
	   (values (970101, interval '-15 days', 200, 550, 'spacesAvailable'), (970102, interval '5 minutes', 7, 40, null), (970103, null, 0, 0, 'closed')) v(id, stated, free, total, status)`)
	conn, err := db.Owner(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	var (
		at  geo.Point
		now time.Time
	)
	if err := conn.QueryRow(bounded(t), `select st_y(f.geom::geometry), st_x(f.geom::geometry), min(o.observed_at)
from public.parking_facilities f join public.parking_occupancy o on o.facility_id = f.id where f.id = 1 group by f.id`).Scan(&at.Lat, &at.Lon, &now); err != nil {
		t.Fatal(err)
	}
	listed := families(t, st, "parking")
	for name, q := range map[string]parking.Query{"circle": {At: at, RadiusM: 1, Limit: 9}, "list with free spaces": {At: at, RadiusM: 1, Limit: 9, FreeMin: 1}} {
		sites, _, _, err := st.ParkingNear(bounded(t), q, listed, listed, now)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]*parking.Occupancy{}
		for _, s := range sites {
			got[s.ID] = s.Occupancy
		}
		if o := got["p:970102"]; o == nil || o.Stale || !o.ObservedAt.Equal(now) {
			t.Errorf("%s: a report stated after its receipt %+v, want it as received at %v", name, o, now)
		}
		old, closed := got["p:970101"], got["p:970103"]
		if q.FreeMin > 0 {
			if old != nil || closed != nil {
				t.Errorf("%s: %+v and %+v count as free now", name, old, closed)
			}
			continue
		}
		if old == nil || !old.Stale || !old.ObservedAt.Equal(now.Add(-15*24*time.Hour)) || old.Free == nil || *old.Free != 200 {
			t.Errorf("%s: %+v, want 200 free, stale, of 15 days before %v", name, old, now)
		}
		if closed == nil || closed.State != parking.StateClosed || closed.Free != nil || closed.Total != nil || !closed.ObservedAt.Equal(now) {
			t.Errorf("%s: %+v, want closed without a count", name, closed)
		}
	}
}
