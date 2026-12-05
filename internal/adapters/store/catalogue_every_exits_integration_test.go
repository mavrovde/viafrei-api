//go:build integration

package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestEveryMotorwayCarriesItsExitsWhenAsked: the list asked with its exits
// reads them for every road in one statement, live (no junction Länder
// read yet) or with the junction Länder, and either failing fails the list.
// TestRoadSnapshotTTL holds each road's exits equal to the road asked alone.
func TestEveryMotorwayCarriesItsExitsWhenAsked(t *testing.T) {
	req.Covers(t, "FR-ROAD-004")
	fst, f := faulty(t)
	call := func(ctx context.Context, s *store.Store) error {
		ms, _, _, err := s.Motorways(ctx, roads.CatalogueQuery{Limit: 500, WithExits: true}, nil, time.Now())
		if err == nil && (len(ms) == 0 || len(ms[0].Exits) == 0) {
			t.Errorf("no exits: %+v", ms)
		}
		return err
	}
	failEnds(t, fst, f, "Motorways with exits", call)
	armed := func(name string) {
		t.Run(name, func(t *testing.T) {
			f.armNamed(name)
			ctx, cancel := context.WithTimeout(context.Background(), testBound)
			defer cancel()
			err := call(ctx, fst)
			fired := f.hasFired()
			f.arm(0)
			if !fired || err == nil {
				t.Errorf("%s failed (%v) and the list answered %v", name, fired, err)
			}
		})
	}
	armed("api_motorway_exits_every")
	if err := fst.WarmRoads(bounded(t)); err != nil {
		t.Fatal(err)
	}
	armed("api_motorway_exits_every_warm")
}
