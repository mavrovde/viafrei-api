package store

import (
	"context"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// plansKept is a store without a database whose kept read of every
// motorway's plans, for the own audience, read A3 with one plan and A4 with
// none at at.
func plansKept(t *testing.T, at time.Time, clock func() time.Time, families string) *Store {
	t.Helper()
	s := (&Store{nowFn: clock}).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2)
	v := roadPlans{read: map[string]bool{"A3": true, "A4": true}, byRoad: map[string][]roads.StrategyRow{"A3": {{SourceID: "p1", Road: "A3"}}},
		stale: []roads.SourceCheck{{Family: "b"}}}
	s.nowKept.lookup(string(access.AudienceOwn)+"|motorway_plans|"+families, func(context.Context) (keptValue[any], error) {
		return keptValue[any]{at: at, v: v}, nil
	}, false)
	s.nowKept.step(t.Context(), 10*time.Second)
	return s
}

// While the kept read answers, a road's plans take no read of the database
// (this store has none): they are the kept read's, as of its instant, and
// the caller's own copy.
func TestAMotorwaysPlansAreTheKeptReads(t *testing.T) {
	at := time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)
	s := plansKept(t, at, func() time.Time { return at }, "a,b")
	for i := range 2 {
		ctx := provenance.WithKept(access.WithAudience(t.Context(), access.AudienceOwn))
		r, err := s.MotorwayPlans(ctx, "A3", []string{"a", "b"}, at.Add(30*time.Second), false)
		if err != nil || len(r.Rows) != 1 || r.Rows[0].SourceID != "p1" || len(r.Stale) != 1 || r.Stale[0].Family != "b" || r.Register != nil {
			t.Fatalf("ask %d: %+v, %v", i, r, err)
		}
		if got := provenance.KeptReadAt(ctx); !got.Equal(at) {
			t.Errorf("noted %v, want the kept read's %v", got, at)
		}
		r.Rows[0].SourceID, r.Stale[0].Family = "changed", "changed"
	}
	r, sourced, ok := s.keptPlans(access.WithAudience(t.Context(), access.AudienceOwn), "A4", []string{"a", "b"})
	if !ok || !sourced || len(r.Rows) != 0 {
		t.Errorf("a road without plans: %+v, %v", r, ok)
	}
}

// Another audience, another list of families (the statement ranks by their
// order), a road the kept read did not read and an answer past its age are
// read live.
func TestWhatTheKeptPlansDoNotAnswer(t *testing.T) {
	at := time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)
	clock := at
	s := plansKept(t, at, func() time.Time { return clock }, "a,b")
	own := access.WithAudience(t.Context(), access.AudienceOwn)
	for name, c := range map[string]struct {
		ctx  context.Context
		road string
		fams []string
	}{
		"audience": {access.WithAudience(t.Context(), access.AudiencePublic), "A3", []string{"a", "b"}},
		"order":    {own, "A3", []string{"b", "a"}},
		"road":     {own, "A999", []string{"a", "b"}},
	} {
		if _, _, ok := s.keptPlans(c.ctx, c.road, c.fams); ok {
			t.Errorf("another %s was answered from the kept read", name)
		}
	}
	clock = at.Add(5 * time.Minute)
	if _, _, ok := s.keptPlans(own, "A3", []string{"a", "b"}); ok {
		t.Error("a kept read past its age answered")
	}
	if _, _, ok := (&Store{}).keptPlans(own, "A3", []string{"a"}); ok {
		t.Error("a store without keepers kept something")
	}
}
