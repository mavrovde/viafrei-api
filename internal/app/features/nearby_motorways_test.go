package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// nmFake is the motorways category's stores: the nearest motorways, the
// catalogue, the road register and the plans.
type nmFake struct {
	*catFake
	near     []roads.NearestMotorway
	nearErr  error
	catErr   error
	gotFams  []string
	gotLimit int
	gotAt    geo.Point
}

func (f *nmFake) Junctions(context.Context, places.NearbyQuery, []string) (places.Junctions, error) {
	return places.Junctions{}, nil
}

func (f *nmFake) NeedPlaces(context.Context, places.NearbyQuery, []string) (map[string]places.NeedFound, error) {
	return nil, nil
}

func (f *nmFake) NearestMotorways(_ context.Context, at geo.Point, limit int, families []string) ([]roads.NearestMotorway, error) {
	f.gotAt, f.gotLimit, f.gotFams = at, limit, families
	return slices.Clone(f.near), f.nearErr
}

// Motorways is the catalogue's read, failing with catErr when it is set.
func (f *nmFake) Motorways(ctx context.Context, q roads.CatalogueQuery, fams []string, now time.Time) ([]roads.Motorway, []string, time.Time, error) {
	if f.catErr != nil {
		return nil, nil, time.Time{}, f.catErr
	}
	return f.catFake.Motorways(ctx, q, fams, now)
}

func nmService(f *nmFake, m *motorwaysFake) *features.Service {
	f.reg = append(slices.Clone(motorwayRegister), access.Terms{Family: "roadworks_akd", Domain: "roads", UseClasses: all, Version: "v1"})
	return features.New(features.Repositories{Register: f, Roads: f, Catalogue: f, Motorways: m, Nearby: f}, features.Settings{Language: "en", PartDeadline: time.Second},
		func() time.Time { return now })
}

// TestNearbyMotorwaysAnswerTheCard: the motorways category lists the
// motorways nearest the position by their nearest junction, three at most,
// each with its catalogue row and its plans; it credits the location code
// list, the catalogue's and the plans' families, each once; a motorway the
// catalogue lacks has none, a key that may read no plan source reads no
// plans, and a failed read fails the category alone.
func TestNearbyMotorwaysAnswerTheCard(t *testing.T) {
	req.Covers(t, "FR-PLACE-001")
	two := 2
	f := &nmFake{catFake: &catFake{roadFake: &roadFake{fake: &fake{}, road: roads.Road{Ref: "A3"}},
		ms: []roads.Motorway{{Road: "A3", Family: roads.MotorwayFamily, Counts: &roads.SituationCounts{Jams: 2}, WorstDelayS: &two}, {Road: "A1", Family: roads.MotorwayFamily}}},
		near: []roads.NearestMotorway{{Road: "A3", Code: 7, DistanceM: 900}, {Road: "A99", Code: 8, DistanceM: 4000}}}
	m := &motorwaysFake{plans: roads.MotorwayPlansRead{Rows: plansRows()[2:]}}
	s := nmService(f, m)
	ctx := context.Background()
	k := key("commercial", []access.Scope{"roads"}, roads.MotorwayFamily, features.CorridorFamily, "roadworks_akd")
	q := nbQuery("motorways")
	q.At.At = geo.Point{Lat: 50.1, Lon: 8.6}
	a, err := s.Nearby(ctx, k, q)
	if err != nil || a.Motorways == nil || len(a.Parts) != 1 || a.Parts[0].Status != features.StatusOK {
		t.Fatalf("answer %+v: %v", a, err)
	}
	if f.gotLimit != features.NearbyPerCategory || f.gotAt != q.At.At || !slices.Contains(f.gotFams, features.CorridorFamily) {
		t.Errorf("asked %d %v %v", f.gotLimit, f.gotAt, f.gotFams)
	}
	items := a.Motorways.Items
	if len(items) != 2 || items[0].Road != "A3" || items[0].Motorway == nil || items[0].Motorway.Counts.Jams != 2 || items[1].Motorway != nil {
		t.Fatalf("items %+v", items)
	}
	if items[0].Plans == nil || len(items[0].Plans.Plans) != 1 || items[1].Plans == nil {
		t.Errorf("plans %+v", items)
	}
	if got := famNames(a.Meta.Families); !slices.Contains(got, features.CorridorFamily) || !slices.Contains(got, "roadworks_akd") || !slices.Contains(got, roads.MotorwayFamily) {
		t.Errorf("credits %v", got)
	}
	if got := famNames(a.Motorways.Families); len(got) != len(slices.Compact(slices.Sorted(slices.Values(got)))) {
		t.Errorf("a family credited twice: %v", got)
	}
	// Plans a kept read answered are as of it, and so is the card.
	m.keptAt = now.Add(-30 * time.Second)
	if a, err = s.Nearby(ctx, k, q); err != nil || !a.Motorways.Items[0].Plans.Meta.At.Equal(m.keptAt) || !a.Motorways.At.Equal(m.keptAt) || !a.Meta.At.Equal(m.keptAt) {
		t.Errorf("as of %v, want the kept read's %v: %v", a.Meta.At, m.keptAt, err)
	}
	// A key that may read no plan source, and a road the register lacks:
	// no plans, the category still answers.
	k = key("commercial", []access.Scope{"roads"}, roads.MotorwayFamily, features.CorridorFamily)
	if a, err = s.Nearby(ctx, k, q); err != nil || a.Motorways.Items[0].Plans != nil {
		t.Errorf("no plan source: %+v %v", a.Motorways, err)
	}
	k = key("commercial", []access.Scope{"roads"}, roads.MotorwayFamily, features.CorridorFamily, "roadworks_akd")
	f.roadErr = roads.ErrUnknownRoad
	if a, err = s.Nearby(ctx, k, q); err != nil || a.Motorways.Items[0].Plans != nil {
		t.Errorf("unknown road: %+v %v", a.Motorways, err)
	}
	// Any other failure of the plans or the catalogue fails the category.
	f.roadErr = errStore
	if _, err = s.Nearby(ctx, k, q); !errors.Is(err, features.ErrNoPart) {
		t.Errorf("plans failed: %v", err)
	}
	f.roadErr, f.catErr = nil, errStore
	if _, err = s.Nearby(ctx, k, q); !errors.Is(err, features.ErrNoPart) {
		t.Errorf("catalogue failed: %v", err)
	}
	f.catErr = nil
	// None near: nothing more is read and nothing credited.
	f.near = nil
	if a, err = s.Nearby(ctx, k, q); err != nil || len(a.Motorways.Items) != 0 || len(a.Motorways.Families) != 0 {
		t.Errorf("none near: %+v %v", a.Motorways, err)
	}
	f.nearErr = errStore
	if _, err = s.Nearby(ctx, k, q); !errors.Is(err, features.ErrNoPart) {
		t.Errorf("near failed: %v", err)
	}
	// The category needs the scope roads.
	f.nearErr = nil
	if a, err = s.Nearby(ctx, key("commercial", []access.Scope{"energy"}, roads.MotorwayFamily), q); !errors.Is(err, features.ErrNoPart) || a.Parts[0].Status != features.StatusNotPermitted {
		t.Errorf("no roads scope: %+v %v", a.Parts, err)
	}
}
