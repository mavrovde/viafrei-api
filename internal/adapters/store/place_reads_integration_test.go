//go:build integration

package store_test

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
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
	// ask is the context of a read. Once a source is restricted it is one
	// without the parity check: the statements judge the families asked by
	// the rules, the frozen views do not, and the service never asks a
	// restricted one.
	ask := bounded
	unchecked := func(t *testing.T) context.Context {
		ctx, cancel := context.WithTimeout(context.Background(), testBound)
		t.Cleanup(cancel)
		return ctx
	}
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
		wantAround, err := st.ParkingAround(ask(t), around)
		if err != nil {
			t.Fatal(err)
		}
		wantContext, err := st.RoadContext(ask(t), contextQuery(now), fams)
		if err != nil {
			t.Fatal(err)
		}
		before := count.read()
		for range 2 {
			if got, err := kept.ParkingAround(provenance.WithVersions(ask(t), vs), around); err != nil || !reflect.DeepEqual(got, wantAround) {
				t.Errorf("around %+v, %v, want %+v", got, err, wantAround)
			}
			if got, err := kept.RoadContext(provenance.WithVersions(ask(t), vs), contextQuery(now), fams); err != nil || !reflect.DeepEqual(got, wantContext) {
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
			if c.name == "a source restricted" {
				ask = unchecked
			}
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
		wantAround, err := st.ParkingAround(ask(t), around)
		if err != nil {
			t.Fatal(err)
		}
		wantContext, err := st.RoadContext(ask(t), near, fams)
		if err != nil {
			t.Fatal(err)
		}
		before := count.read()
		var wg sync.WaitGroup
		for range 22 {
			ctx := provenance.WithVersions(ask(t), vs)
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
	// The request that reads leaves while its transaction runs, held up by a
	// lock: the read goes on, and those who wait for it get its rows.
	t.Run("the reading request leaves", func(t *testing.T) {
		vs, err := kept.FreshnessVersions(bounded(t))
		if err != nil {
			t.Fatal(err)
		}
		near := contextQuery(now)
		near.At.Lat += 0.0002
		want, err := st.RoadContext(ask(t), near, fams)
		if err != nil {
			t.Fatal(err)
		}
		conn, err := cp.Owner(bounded(t))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close(bounded(t)) }()
		lock, err := conn.Begin(bounded(t))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = lock.Rollback(bounded(t)) }()
		if _, err := lock.Exec(bounded(t), `lock table public.road_context_features in access exclusive mode`); err != nil {
			t.Fatal(err)
		}
		before, asked := count.read(), store.PlaceReadsAsked(kept, "api_road_context_near")
		ask := func(ctx context.Context) (roads.ContextNear, error) {
			return kept.RoadContext(provenance.WithVersions(ctx, vs), near, fams)
		}
		leading, leave := context.WithCancel(bounded(t))
		defer leave()
		left := make(chan error, 1)
		go func() { _, err := ask(leading); left <- err }()
		until(t, "the read waits for the lock", func() bool {
			var n int
			if err := lock.QueryRow(bounded(t), `select count(*) from pg_locks where relation = 'public.road_context_features'::regclass and not granted`).Scan(&n); err != nil {
				t.Fatal(err)
			}
			return n > 0
		})
		var wg sync.WaitGroup
		for range 3 {
			ctx := bounded(t)
			wg.Go(func() {
				if got, err := ask(ctx); err != nil || !reflect.DeepEqual(got.Rows, want.Rows) {
					t.Errorf("%+v, %v, want %+v", got, err, want)
				}
			})
		}
		until(t, "the others wait", func() bool { return store.PlaceReadsAsked(kept, "api_road_context_near") >= asked+4 })
		leave()
		if err := <-left; !errors.Is(err, store.ErrClientGone) {
			t.Errorf("the request that left: %v", err)
		}
		if err := lock.Rollback(bounded(t)); err != nil {
			t.Fatal(err)
		}
		wg.Wait()
		if runs := since(before, count.read())["api_road_context_near"].calls; runs != 1 || store.PlaceFlights(kept) != 0 {
			t.Errorf("%d reads, want 1; %d still run", runs, store.PlaceFlights(kept))
		}
	})
}

// until waits for ok, a second at most.
func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not within a second: %s", what)
		}
	}
}
