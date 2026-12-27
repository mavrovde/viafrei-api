//go:build integration

package store_test

import (
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// What is around a place is read once and answers as a read does, until its
// source changes, is checked again or is restricted: then the next question
// answers what a read finds.
func TestTheHeldRowsAroundAPlaceAreWhatAReadFinds(t *testing.T) {
	st, cp := private(t, append(append([]string{}, aroundSeed...), contextNearSeed...)...)
	kept := storeWith(t, cp.ReaderURL).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2).
		WithPlaceReads(100, 1<<20, time.Hour).WithKeptRoom(1000, 16<<20, 50)
	names := []string{"api_parking_nearby_osm", "api_parking_osm_near", "api_parking_road_context", "api_road_context_near"}
	count, now := newStatementCounter(t, lapped(t), cp, names...), time.Now()
	around := parking.AroundQuery{At: aroundAt, Now: now, Sites: []geo.Point{aroundAt}, Radii: []float64{500}, OSMFamilies: []string{parking.OSMFamily},
		CarParks: true, CarParkRadiusM: 1000, CarParkFetch: 8, Context: true, ContextFamilies: []string{"ctx_now", "ctx_old"}}
	fams := []string{"ctx_near", "hh_verkehrskameras"}
	// check reads the versions as the service does, asks kept twice, and
	// holds its answers to a read's; ran is how often each statement runs.
	check := func(t *testing.T, ran ...int64) {
		t.Helper()
		vs, err := kept.FreshnessVersions(bounded(t))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := kept.Register(bounded(t)); err != nil {
			t.Fatal(err)
		}
		wantAround, err := st.ParkingAround(bounded(t), around)
		if err != nil {
			t.Fatal(err)
		}
		wantContext, err := st.RoadContext(bounded(t), contextQuery(now), fams)
		if err != nil {
			t.Fatal(err)
		}
		before := count.read()
		for range 2 {
			if got, err := kept.ParkingAround(provenance.WithVersions(bounded(t), vs), around); err != nil || !reflect.DeepEqual(got, wantAround) {
				t.Errorf("around %+v, %v, want %+v", got, err, wantAround)
			}
			if got, err := kept.RoadContext(provenance.WithVersions(bounded(t), vs), contextQuery(now), fams); err != nil || !reflect.DeepEqual(got, wantContext) {
				t.Errorf("context %+v, %v, want %+v", got, err, wantContext)
			}
		}
		runs := since(before, count.read())
		for i, name := range names {
			if runs[name].calls != ran[i] {
				t.Errorf("%s ran %d times, want %d", name, runs[name].calls, ran[i])
			}
		}
	}
	exec := func(t *testing.T, sql string) {
		t.Helper()
		conn, err := cp.Owner(bounded(t))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close(bounded(t)) }()
		if tag, err := conn.Exec(bounded(t), sql); err != nil || tag.RowsAffected() == 0 {
			t.Fatalf("%s: %v, %v", sql, tag, err)
		}
	}
	for _, c := range []struct {
		name string
		do   []string
		ran  []int64
	}{
		{"first", nil, []int64{1, 1, 1, 1}},
		{"unchanged", nil, []int64{0, 0, 0, 0}},
		{"a source checked again", []string{`update control.feed_state set last_success_at = last_success_at + interval '1 second' where key = 'ctx_now'`}, []int64{0, 0, 1, 0}},
		{"a source's data changed", []string{`update public.road_context_features set name = 'Neu' where feature_id = 'w1'`,
			`update control.feed_state set last_changed_at = now() where key = 'ctx_near'`}, []int64{0, 0, 0, 1}},
		{"a source restricted", []string{`insert into public.contract_source_rules (priority, pattern, excluded, audience, display_class) select min(priority) - 1, '^ctx_now$', false, 'partner', 'open' from public.contract_source_rules`},
			[]int64{1, 1, 1, 1}},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, sql := range c.do {
				exec(t, sql)
			}
			check(t, c.ran...)
		})
	}
	// Every language's request for a place nobody asked before, at one moment.
	t.Run("at one moment", func(t *testing.T) {
		vs, err := kept.FreshnessVersions(bounded(t))
		if err != nil {
			t.Fatal(err)
		}
		around, near := around, contextQuery(now)
		around.At.Lat += 0.0001
		around.Sites = []geo.Point{around.At}
		near.At.Lat += 0.0001
		wantAround, err := st.ParkingAround(bounded(t), around)
		if err != nil {
			t.Fatal(err)
		}
		wantContext, err := st.RoadContext(bounded(t), near, fams)
		if err != nil {
			t.Fatal(err)
		}
		before := count.read()
		var wg sync.WaitGroup
		for range 22 {
			ctx := provenance.WithVersions(bounded(t), vs)
			wg.Go(func() {
				if got, err := kept.ParkingAround(ctx, around); err != nil || !reflect.DeepEqual(got, wantAround) {
					t.Errorf("around %+v, %v, want %+v", got, err, wantAround)
				}
			})
			wg.Go(func() {
				if got, err := kept.RoadContext(ctx, near, fams); err != nil || !reflect.DeepEqual(got.Rows, wantContext.Rows) {
					t.Errorf("context %+v, %v, want %+v", got, err, wantContext)
				}
			})
		}
		wg.Wait()
		runs := since(before, count.read())
		for _, name := range names {
			if runs[name].calls != 1 {
				t.Errorf("%s ran %d times for 22 requests, want 1", name, runs[name].calls)
			}
		}
	})
}
