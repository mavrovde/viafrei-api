//go:build integration

package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

// A source that stamps a reading with its last change alone (#599): an
// unchanged figure is the state at its receipt, with the time it last changed,
// for as long as the source's facts say one stands; a longer one is as old as
// it is stated, and without the fact each is.
func TestAnUnchangedParkingReportIsTheStateNow(t *testing.T) {
	st, db := private(t,
		`insert into public.parking_facilities (id, source_feed, external_id, kind, name, geom, attribution_id, first_seen_at, updated_at)
	 overriding system value select v.id, p.source_feed, 'quiet-' || v.id, 'car_park', 'Quiet', p.geom, p.attribution_id, now(), now()
	 from public.parking_facilities p, (values (970111), (970112)) v(id) where p.id = 1`,
		`insert into public.parking_occupancy (facility_id, source_feed, observed_at, feed_ts, raw, spaces_free, spaces_total)
	 select v.id, o.source_feed, o.observed_at, o.observed_at - v.unchanged, '{}', 200, 550
	 from (select source_feed, observed_at from public.parking_occupancy where facility_id = 1 order by observed_at limit 1) o,
	   (values (970111, interval '20 hours'), (970112, interval '30 hours')) v(id, unchanged)`)
	conn, err := db.Owner(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	var (
		at     geo.Point
		now    time.Time
		source string
	)
	if err := conn.QueryRow(bounded(t), `select st_y(f.geom::geometry), st_x(f.geom::geometry), o.observed_at, o.source_feed
from public.parking_facilities f join public.parking_occupancy o on o.facility_id = f.id where f.id = 970111`).Scan(&at.Lat, &at.Lon, &now, &source); err != nil {
		t.Fatal(err)
	}
	listed := families(t, st, "parking")
	reports := func(freeMin int) map[string]*parking.Occupancy {
		t.Helper()
		got := map[string]*parking.Occupancy{}
		sites, _, _, err := st.ParkingNear(bounded(t), parking.Query{At: at, RadiusM: 1, Limit: 9, FreeMin: freeMin}, listed, listed, now)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range sites {
			got[s.ID] = s.Occupancy
		}
		return got
	}
	stated := func(o *parking.Occupancy, ago time.Duration) bool {
		return o != nil && o.Stale && o.ObservedAt.Equal(now.Add(-ago)) && o.UnchangedSince == nil
	}
	for id, ago := range map[string]time.Duration{"p:970111": 20 * time.Hour, "p:970112": 30 * time.Hour} {
		if o := reports(0)[id]; !stated(o, ago) {
			t.Errorf("without the fact %s is %+v", id, o)
		}
	}
	before := answers.Use(answerseed.Set(answers.Registered{Source: source, Answers: []byte(`{"reading_unchanged_max_s": 86400}`)}))
	defer answers.Use(before)
	all, free := reports(0), reports(1)
	if o := all["p:970111"]; o == nil || o.Stale || !o.ObservedAt.Equal(now) || o.UnchangedSince == nil || !o.UnchangedSince.Equal(now.Add(-20*time.Hour)) {
		t.Errorf("unchanged for 20 hours it is %+v, want the state at %v", o, now)
	}
	if o := all["p:970112"]; !stated(o, 30*time.Hour) {
		t.Errorf("unchanged for 30 hours it is %+v", o)
	}
	if free["p:970111"] == nil || free["p:970112"] != nil {
		t.Errorf("free now are %v", free)
	}
	circles, err := st.ParkingCircles(bounded(t), []parking.Query{{At: at, RadiusM: 1, Limit: 9}}, listed, listed, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range circles[0].Sites {
		if s.ID == "p:970111" && (s.Occupancy == nil || s.Occupancy.Stale || s.Occupancy.UnchangedSince == nil) {
			t.Errorf("among circles %+v", s.Occupancy)
		}
	}
}
