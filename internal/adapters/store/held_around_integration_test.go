//go:build integration

package store_test

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// Each read a place's answer is made of beside its rows is made once for the
// requests that ask it, answers what a read finds, and gives each caller its
// own to change.
func TestTheReadsOfAPlacesAnswerAreMadeOnce(t *testing.T) {
	st, cp := private(t, slices.Concat(neighboursSeed, placeLorrySeed())...)
	kept := storeWith(t, cp.ReaderURL).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2).
		WithPlaceReads(100, 4<<20, time.Hour).WithMovingPlaceReads(30*time.Second).WithKeptRoom(1000, 16<<20, 50)
	if _, err := kept.Register(bounded(t)); err != nil {
		t.Fatal(err)
	}
	vs, err := kept.FreshnessVersions(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	mitte, err := st.Place(bounded(t), "mitte-probe", []string{places.KreisFamily}, nil)
	if err != nil {
		t.Fatal(err)
	}
	fams, now := every(t), time.Now()
	motorways := roads.Families{Roads: []string{"autobahn"}}
	lorryAt := geo.Point{Lat: 50.840925, Lon: 12.273215}
	towns := roads.NeighboursQuery{MinPopulation: 20000, RadiusM: 60000, Limit: 6}
	around := roads.AreaQuery{At: mitte.Location, RadiusM: 60000, Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 50}
	count := newStatementCounter(t, lapped(t), cp, "api_lorry_place_sevas", "api_nearby_need_toilets", "api_location_gemeinde", "api_location_address", "api_place_neighbours", "api_area_situations")
	type source interface {
		PlaceLorry(context.Context, geo.Point, []string) (roads.PlaceLorryFacts, error)
		NeedPlaces(context.Context, places.NearbyQuery, []string) (map[string]places.NeedFound, error)
		GemeindeKeyAt(context.Context, geo.Point, []string) (string, error)
		Location(context.Context, places.LocationQuery, []string) (places.Location, error)
		PlaceNeighbours(context.Context, places.Place, roads.NeighboursQuery, bool, roads.Families, time.Time) (roads.NeighboursRead, error)
		SituationsNear(context.Context, roads.AreaQuery, roads.Families, time.Time) (roads.Page, error)
	}
	for _, c := range []struct {
		name, statement string
		moving          bool
		read            func(context.Context, source) (any, error)
		change          func(any) // what a caller does to its answer
	}{
		{"lorry", "api_lorry_place_sevas", false,
			func(ctx context.Context, s source) (any, error) { return s.PlaceLorry(ctx, lorryAt, fams) },
			func(v any) { v.(roads.PlaceLorryFacts).Networks[0].Restrictions[0] = roads.PlaceLorryRestriction{} }},
		{"needs", "api_nearby_need_toilets", false,
			func(ctx context.Context, s source) (any, error) {
				return s.NeedPlaces(ctx, places.NearbyQuery{At: lorryAt, Needs: []string{"toilets"}}, fams)
			}, func(any) {}},
		{"key of the Gemeinde", "api_location_gemeinde", false,
			func(ctx context.Context, s source) (any, error) { return s.GemeindeKeyAt(ctx, lorryAt, fams) }, func(any) {}},
		{"a page's location", "api_location_address", false,
			func(ctx context.Context, s source) (any, error) {
				return s.Location(ctx, places.LocationQuery{At: lorryAt, Page: true}, fams)
			}, func(any) {}},
		{"towns", "api_place_neighbours", true,
			func(ctx context.Context, s source) (any, error) {
				return s.PlaceNeighbours(ctx, mitte, towns, true, motorways, crossingsNow)
			},
			func(v any) {
				n := v.(roads.NeighboursRead).Neighbours
				n[0].Roads = append(n[0].Roads[:0], roads.NeighbourRoad{})
				slices.Reverse(n)
			}},
		{"towns without their motorways", "api_place_neighbours", false,
			func(ctx context.Context, s source) (any, error) {
				return s.PlaceNeighbours(ctx, mitte, towns, false, motorways, crossingsNow)
			}, func(any) {}},
		{"road situations", "api_area_situations", true,
			func(ctx context.Context, s source) (any, error) { return s.SituationsNear(ctx, around, motorways, now) },
			func(v any) { clear(v.(roads.Page).Items) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			want, err := c.read(bounded(t), st)
			if err != nil {
				t.Fatal(err)
			}
			before := count.read()
			for i := range 3 {
				ctx := provenance.WithKept(provenance.WithVersions(bounded(t), vs))
				got, err := c.read(ctx, kept)
				if err != nil {
					t.Fatal(err)
				}
				if noted := !provenance.KeptReadAt(ctx).IsZero(); c.name != "road situations" && noted != (c.moving && i > 0) {
					t.Errorf("answer %d is as of a held read: %v", i, noted)
				}
				if p, ok := got.(roads.Page); ok {
					if p.ReadAt.IsZero() != (i == 0) {
						t.Errorf("answer %d as of %v", i, p.ReadAt)
					}
					p.ReadAt = time.Time{}
					got = p
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("answer %d: %+v, want %+v", i, got, want)
				}
				c.change(got)
			}
			if runs := since(before, count.read())[c.statement].calls; runs != 1 {
				t.Errorf("%s ran %d times, want 1", c.statement, runs)
			}
		})
	}
	// Past the instant at which the clock alone changes it, a held page is read
	// again though its rows are the same.
	t.Run("the clock ends a held page", func(t *testing.T) {
		// Nothing is held under a register read longer ago.
		if _, err := kept.Register(bounded(t)); err != nil {
			t.Fatal(err)
		}
		vs, err := kept.FreshnessVersions(bounded(t))
		if err != nil {
			t.Fatal(err)
		}
		ask := func(now time.Time) roads.Page {
			t.Helper()
			p, err := kept.SituationsNear(provenance.WithKept(provenance.WithVersions(bounded(t), vs)), around, motorways, now)
			if err != nil {
				t.Fatal(err)
			}
			return p
		}
		ends := ask(now).ChangesAt(now)
		if ends == nil {
			t.Fatal("nothing ends with the clock: the check proves nothing")
		}
		before := ends.Add(-time.Second)
		ask(before)
		if p := ask(before); p.ReadAt.IsZero() {
			t.Error("read again before it changes")
		}
		if p := ask(*ends); !p.ReadAt.IsZero() {
			t.Error("answered as held after it changed")
		}
	})
	// The towns around a position, which may be a person's, are read each time.
	t.Run("a position's towns", func(t *testing.T) {
		before := count.read()
		for range 2 {
			if _, err := kept.PlaceNeighbours(provenance.WithVersions(bounded(t), vs), places.Place{Location: mitte.Location}, towns, true, motorways, crossingsNow); err != nil {
				t.Fatal(err)
			}
		}
		if runs := since(before, count.read())["api_place_neighbours"].calls; runs != 2 {
			t.Errorf("%d reads, want 2", runs)
		}
	})
	// A situation that ends within the time of a held read ends it.
	t.Run("a change with the clock", func(t *testing.T) {
		q := around
		q.Limit = 49
		ctx := func() context.Context { return provenance.WithVersions(bounded(t), vs) }
		p, err := kept.SituationsNear(ctx(), q, motorways, now)
		if err != nil {
			t.Fatal(err)
		}
		at := p.ChangesAt(now)
		if at == nil {
			t.Fatal("nothing changes with the clock")
		}
		before := count.read()
		if p, err = kept.SituationsNear(ctx(), q, motorways, *at); err != nil || !p.ReadAt.IsZero() {
			t.Errorf("as of %v, %v", p.ReadAt, err)
		}
		if runs := since(before, count.read())["api_area_situations"].calls; runs != 1 {
			t.Errorf("%d reads, want 1", runs)
		}
	})
}
