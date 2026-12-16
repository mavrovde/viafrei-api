//go:build integration

package store_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// keptMotorwayIsLive asks read of kept with its keepers reading at at: the
// first question is read live and registers the road, the start lap reads
// it, and the next question is answered from that kept read. Both answer
// what live (read at at before the keepers were on) answers, and the kept
// answer notes at as its read (provenance.KeptReadAt).
func keptMotorwayIsLive[T any](t *testing.T, kept *store.Store, at time.Time, read func(ctx context.Context, s *store.Store) (T, error), live T) {
	t.Helper()
	kept.KeepMotorwaysAt(at)
	first, err := read(bounded(t), kept)
	if err != nil || !reflect.DeepEqual(first, live) {
		t.Fatalf("first question %+v %v, live %+v", first, err, live)
	}
	if cold := kept.WarmKept(lapped(t)); len(cold) != 0 {
		t.Fatalf("not kept: %v", cold)
	}
	ctx := provenance.WithKept(bounded(t))
	again, err := read(ctx, kept)
	if err != nil || !reflect.DeepEqual(again, live) {
		t.Fatalf("kept answer %+v %v, live %+v", again, err, live)
	}
	if got := provenance.KeptReadAt(ctx); !got.Equal(at) {
		t.Fatalf("kept answer as of %v, want its read %v", got, at)
	}
}

// A kept motorway page's situations are the live read at the kept read's
// instant (the whole road, both directions, the first page), dated by it;
// a later page is read on its request.
func TestAKeptMotorwaysSituationsAreTheLiveReadAtItsRead(t *testing.T) {
	now, _ := busiest(t)
	fams := roads.Families{Roads: families(t, seeded(t), "roads"), Weather: families(t, seeded(t), "weather")}
	q := roads.CorridorQuery{Road: "A101", Direction: roads.DirectionBoth, Limit: 20}
	read := func(ctx context.Context, s *store.Store) (roads.Page, error) {
		return s.SituationsOnRoad(ctx, q, fams, now)
	}
	live, err := read(bounded(t), seeded(t))
	if err != nil || len(live.Items) == 0 {
		t.Fatalf("live %d situations %v", len(live.Items), err)
	}
	kept := seeded(t).KeepMotorwaysAt(now)
	if first, err := read(bounded(t), kept); err != nil || !first.ReadAt.IsZero() {
		t.Fatalf("first question as of %v %v", first.ReadAt, err)
	}
	if cold := kept.WarmKept(lapped(t)); len(cold) != 0 {
		t.Fatalf("not kept: %v", cold)
	}
	p, err := read(bounded(t), kept)
	if err != nil || !p.ReadAt.Equal(now) {
		t.Fatalf("kept page as of %v %v, want %v", p.ReadAt, err, now)
	}
	live.ReadAt = now
	if !reflect.DeepEqual(p, live) {
		t.Fatalf("kept page %+v, live %+v", p, live)
	}
	q.Offset = 1
	if later, err := read(bounded(t), kept); err != nil || !later.ReadAt.IsZero() {
		t.Fatalf("a later page as of %v %v", later.ReadAt, err)
	}
}

// One road's row of the motorway list, kept, is the live row at its read.
func TestAKeptMotorwayRowIsTheLiveRowAtItsRead(t *testing.T) {
	now, _ := busiest(t)
	every := families(t, seeded(t), "roads")
	q := roads.CatalogueQuery{Road: "A101", Limit: 1, WithExits: true}
	live, counted, _, err := seeded(t).Motorways(bounded(t), q, every, now)
	if err != nil || len(live) != 1 {
		t.Fatalf("live %+v %v", live, err)
	}
	kept := seeded(t).KeepMotorwaysAt(now)
	if _, _, readAt, err := kept.Motorways(bounded(t), q, every, now); err != nil || !readAt.IsZero() {
		t.Fatalf("first question as of %v %v", readAt, err)
	}
	if cold := kept.WarmKept(lapped(t)); len(cold) != 0 {
		t.Fatalf("not kept: %v", cold)
	}
	ms, c, readAt, err := kept.Motorways(bounded(t), q, every, now)
	if err != nil || !readAt.Equal(now) || !reflect.DeepEqual(ms, live) || !reflect.DeepEqual(c, counted) {
		t.Fatalf("kept row %+v %v as of %v %v, live %+v %v", ms, c, readAt, err, live, counted)
	}
}

// The kept towns along a motorway are the live read at its instant.
func TestTheKeptTownsAlongAMotorwayAreTheLiveReadAtItsRead(t *testing.T) {
	st, _ := private(t, motorwayPlacesSeed...)
	fams := roads.Families{Roads: []string{"autobahn"}}
	read := func(ctx context.Context, s *store.Store) (roads.AlongRead, error) {
		return s.MotorwayPlaces(ctx, "A98", fams, crossingsNow)
	}
	live, err := read(bounded(t), st)
	if err != nil || len(live.Places) == 0 {
		t.Fatalf("live %+v %v", live, err)
	}
	keptMotorwayIsLive(t, st, crossingsNow, read, live)
}

// The kept crossings of a motorway are the live read at its instant.
func TestTheKeptCrossingsOfAMotorwayAreTheLiveReadAtItsRead(t *testing.T) {
	st, _ := private(t, crossingsSeed...)
	fams := roads.Families{Roads: append(families(t, st, "roads"), "autobahn"), Weather: families(t, st, "weather")}
	read := func(ctx context.Context, s *store.Store) (roads.CrossingsRead, error) {
		return s.MotorwayCrossings(ctx, "A97", fams, crossingsNow)
	}
	live, err := read(bounded(t), st)
	if err != nil || len(live.Crossings) == 0 {
		t.Fatalf("live %+v %v", live, err)
	}
	keptMotorwayIsLive(t, st, crossingsNow, read, live)
}

// corridor is a read of the charging along a motorway.
type corridor struct {
	Recs, Exits any
}

// The kept charging along a motorway is the live read at its instant; a
// read under another register is another read.
func TestTheKeptChargingAlongAMotorwayIsTheLiveReadAtItsRead(t *testing.T) {
	st, _ := private(t, corridorSeed...)
	reg, err := st.ChargingRegister(bounded(t), []string{"afir_alpha", "afir_beta", "afir_zeta"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	read := func(ctx context.Context, s *store.Store) (corridor, error) {
		recs, exits, err := s.ChargingCorridor(ctx, "A93", 500, 10, reg, now)
		return corridor{recs, exits}, err
	}
	live, err := read(bounded(t), st)
	if err != nil || live.Recs == nil {
		t.Fatalf("live %+v %v", live, err)
	}
	keptMotorwayIsLive(t, st, now, read, live)
	other := reg
	other.Sites = other.Sites[:1]
	ctx := provenance.WithKept(bounded(t))
	if _, _, err := st.ChargingCorridor(ctx, "A93", 500, 10, other, now); err != nil || !provenance.KeptReadAt(ctx).IsZero() {
		t.Fatalf("another register answered from the kept read (%v, %v)", provenance.KeptReadAt(ctx), err)
	}
}

// The kept motorway answer of a road (the conditions' motorway read) is
// the live read at its instant.
func TestAKeptMotorwayAnswerIsTheLiveReadAtItsRead(t *testing.T) {
	st, _ := private(t, motorwaySeed...)
	now := time.Now().UTC().Truncate(time.Second)
	q, ok := roads.MotorwayQueryOf("A99", 10, now, append(every(t), "autobahn", "roadworks_akd", "los_nrw", "los_nrw_sites", "los_nrw_lanes", "los_nrw_lane_sites"))
	if !ok {
		t.Fatalf("query %+v", q)
	}
	read := func(ctx context.Context, s *store.Store) (roads.MotorwayRead, error) {
		return s.Motorway(ctx, q)
	}
	live, err := read(bounded(t), st)
	if err != nil || live.Tick.IsZero() || len(live.Lamp) == 0 || len(live.Counts) == 0 {
		t.Fatalf("live %+v %v", live, err)
	}
	keptMotorwayIsLive(t, st, now, read, live)
}

// The kept road status of a road over the tool's horizon (the conditions'
// road status read) is the live read at its instant; a window of its own
// is read on its request, never from the kept read.
func TestAKeptRoadStatusIsTheLiveReadAtItsRead(t *testing.T) {
	st, _ := private(t, roadStatusSeed...)
	now := time.Now().UTC().Truncate(time.Second)
	fams := append(every(t), "autobahn", "roadworks_bast", "nms_events", "routing_bab", "routing_dvl_ni")
	q, ok := roads.RoadStatusQueryOf("A99", roads.ClassMotorway, 10, now, time.Time{}, fams)
	if !ok {
		t.Fatalf("query %+v", q)
	}
	read := func(ctx context.Context, s *store.Store) (roads.RoadStatusRead, error) {
		return s.RoadStatus(ctx, q)
	}
	live, err := read(bounded(t), st)
	if err != nil || live.Tick.IsZero() || len(live.Live) == 0 {
		t.Fatalf("live %+v %v", live, err)
	}
	keptMotorwayIsLive(t, st, now, read, live)
	own, _ := roads.RoadStatusQueryOf("A99", roads.ClassMotorway, 10, now, now.Add(24*time.Hour), fams)
	ctx := provenance.WithKept(bounded(t))
	if _, err := st.RoadStatus(ctx, own); err != nil || !provenance.KeptReadAt(ctx).IsZero() {
		t.Fatalf("a window of its own answered as of %v %v", provenance.KeptReadAt(ctx), err)
	}
}
