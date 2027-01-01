//go:build integration

package store_test

import (
	"context"
	"reflect"
	"slices"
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

// The families a motorway's row counts are of every road, so the rows of all are
// one kept read: after one road's question each road, and one that is none, is
// answered as its own read answers it, and the keeper read the country once.
func TestEveryMotorwaysRowComesFromOneKeptRead(t *testing.T) {
	now, _ := busiest(t)
	st := seeded(t)
	every := families(t, st, "roads")
	kept := seeded(t).KeepMotorwaysAt(now)
	of := func(road string) roads.CatalogueQuery {
		return roads.CatalogueQuery{Road: road, Limit: 1, SummaryFresh: time.Hour}
	}
	if _, _, _, err := kept.Motorways(bounded(t), of("A101"), every, now); err != nil {
		t.Fatal(err)
	}
	if cold := kept.WarmKept(lapped(t)); len(cold) != 0 {
		t.Fatalf("not kept: %v", cold)
	}
	all, _, _, err := st.Motorways(bounded(t), roads.CatalogueQuery{Limit: 500}, every, now)
	if err != nil || len(all) < 2 {
		t.Fatalf("%d roads %v", len(all), err)
	}
	for _, road := range append([]string{"A998"}, refsOf(all)...) {
		live, counted, _, err := st.Motorways(bounded(t), of(road), every, now)
		if err != nil {
			t.Fatal(err)
		}
		ms, c, readAt, err := kept.Motorways(bounded(t), of(road), every, now)
		if err != nil || !readAt.Equal(now) || !reflect.DeepEqual(ms, live) || !reflect.DeepEqual(c, counted) {
			t.Errorf("%s: kept %+v %v as of %v %v, live %+v %v", road, ms, c, readAt, err, live, counted)
		}
	}
}

func refsOf(ms []roads.Motorway) []string {
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = m.Road
	}
	return out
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
	reg, err := st.ChargingRegister(bounded(t), []string{"charge_alpha", "charge_beta", "charge_zeta"})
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

// A road's kept motorway answer and road status are read once, at the most
// rows, and each question takes its own limit of them: one entry per road
// and read whatever the limits asked, each answer what a read at its own
// limit answers, kept or not.
func TestARoadIsKeptOnceForEveryLimitAndCutToEach(t *testing.T) {
	st, _ := private(t, append(slices.Clone(roadStatusSeed), roadStatusSecondsSeed...)...)
	now := time.Now().UTC().Truncate(time.Second)
	fams := append(every(t), "autobahn", "roadworks_akd", "roadworks_bast", "nms_events", "routing_bab", "routing_dvl_ni",
		"los_nrw", "los_nrw_sites", "los_nrw_lanes", "los_nrw_lane_sites")
	limits := []int{1, 2, 3, roads.RoadStatusMaxLimit}
	queries := func(limit int) (roads.RoadStatusQuery, roads.MotorwayQuery) {
		rq, _ := roads.RoadStatusQueryOf("A99", roads.ClassMotorway, limit, now, time.Time{}, fams)
		mq, _ := roads.MotorwayQueryOf("A99", limit, now, fams)
		return rq, mq
	}
	ask := func(ctx context.Context, limit int) (roads.RoadStatusRead, roads.MotorwayRead) {
		t.Helper()
		rq, mq := queries(limit)
		rs, err := st.RoadStatus(ctx, rq)
		mw, merr := st.Motorway(ctx, mq)
		if err != nil || merr != nil {
			t.Fatalf("limit %d: %v %v", limit, err, merr)
		}
		return rs, mw
	}
	wantRS, wantMW := map[int]roads.RoadStatusRead{}, map[int]roads.MotorwayRead{}
	for _, limit := range limits {
		rq, mq := queries(limit)
		rs, err := st.RoadStatusAt(bounded(t), rq)
		mw, merr := st.MotorwayAt(bounded(t), mq)
		if err != nil || merr != nil {
			t.Fatalf("limit %d at its own: %v %v", limit, err, merr)
		}
		wantRS[limit], wantMW[limit] = rs, mw
	}
	if w1, most := wantRS[1], wantRS[roads.RoadStatusMaxLimit]; len(w1.Live) >= len(most.Live) || len(most.Planned) == 0 ||
		len(wantMW[1].Events) >= len(wantMW[roads.RoadStatusMaxLimit].Events) {
		t.Fatalf("the seed does not tell the limits apart: live %d and %d, planned %d, events %d and %d", len(w1.Live), len(most.Live),
			len(most.Planned), len(wantMW[1].Events), len(wantMW[roads.RoadStatusMaxLimit].Events))
	}
	for _, limit := range limits { // no keeper
		rs, mw := ask(bounded(t), limit)
		if !reflect.DeepEqual(rs, wantRS[limit]) || !reflect.DeepEqual(mw, wantMW[limit]) {
			t.Fatalf("limit %d unkept differs from a read at its own limit", limit)
		}
	}
	st.KeepMotorwaysAt(now)
	for _, limit := range limits {
		ask(bounded(t), limit)
	}
	if cold := st.WarmKept(lapped(t)); len(cold) != 0 {
		t.Fatalf("not kept: %v", cold)
	}
	if keys := st.KeptMotorwayKeys(); len(keys) != 2 {
		t.Fatalf("the road is kept as %d entries, want one per read: %v", len(keys), keys)
	}
	for _, limit := range limits {
		ctx := provenance.WithKept(bounded(t))
		rs, mw := ask(ctx, limit)
		if !provenance.KeptReadAt(ctx).Equal(now) {
			t.Fatalf("limit %d not answered from the kept read", limit)
		}
		if !reflect.DeepEqual(rs, wantRS[limit]) || !reflect.DeepEqual(mw, wantMW[limit]) {
			t.Fatalf("limit %d kept differs from a read at its own limit:\n%+v\n%+v", limit, rs, wantRS[limit])
		}
	}
}
