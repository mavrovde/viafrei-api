package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

func plansService(r *roadFake, m *motorwaysFake) *features.Service {
	s := motorwayViews(r, m)
	r.reg = append(slices.Clone(motorwayRegister),
		access.Terms{Family: "routing_bab", Domain: "roads", UseClasses: all, Version: "v1"},
		access.Terms{Family: "routing_bayern", Domain: "roads", UseClasses: all, Version: "v1"},
		access.Terms{Family: "roadworks_akd", Domain: "roads", UseClasses: all, Version: "v1"})
	return s
}

func plansRows() []roads.StrategyRow {
	return []roads.StrategyRow{
		{Family: "routing_bab", SourceID: "s", PublicationID: "1", Road: "A3", EventType: ptr("reroutingManagement"), NowInForce: true},
		{Family: "routing_bayern", SourceID: "b", PublicationID: "2", Road: "A3", EventType: ptr("reroutingManagement"), NowInForce: true},
		{Family: "roadworks_akd", SourceID: "a", PublicationID: "3", Road: "A3", Facts: map[string]any{"pri": 1.0}},
	}
}

// The strategies and plans the key may read, each source only while
// current, the plans placed when the key may read the location code list;
// credited are the rows' sources, the list beside a strategy located
// through it and when a plan is placed.
func TestTheMotorwayPlansAnswerWhatTheOperatorPlans(t *testing.T) {
	reg := roads.Register{Junctions: []roads.RegisterJunction{{Code: 1, Name: "Nord"}}}
	r, m := &roadFake{road: roads.Road{Ref: "A3"}}, &motorwaysFake{plans: roads.MotorwayPlansRead{Rows: plansRows(), Register: &reg}}
	s := plansService(r, m)
	ctx := context.Background()
	k := key("commercial", []access.Scope{"roads"}, "routing_bab", "routing_bayern", "roadworks_akd", features.CorridorFamily)
	a, err := s.MotorwayPlans(ctx, k, "a3")
	if err != nil || m.gotRoad != "A3" || !m.gotNow.Equal(now) || !m.gotPlace || !slices.Equal(m.gotFams, []string{"routing_bab", "routing_bayern", "roadworks_akd"}) {
		t.Fatalf("asked %+v: %v", m, err)
	}
	if a.Road != "A3" || len(a.Strategies) != 2 || len(a.Plans) != 1 || a.Plans[0].Place.From.Name != "Nord" || !a.Meta.At.Equal(now) {
		t.Fatalf("answer %+v", a)
	}
	if got := famNames(a.Meta.Families); !slices.Equal(got, []string{features.CorridorFamily, "roadworks_akd", "routing_bab", "routing_bayern"}) {
		t.Fatalf("families %v", got)
	}
	// Rows of a kept read say its instant; rows read for the answer say none.
	m.keptAt = now.Add(-3 * time.Minute)
	if kept, err := s.MotorwayPlans(ctx, k, "A3"); err != nil || !kept.KeptAt.Equal(m.keptAt) || !kept.Meta.At.Equal(m.keptAt) || !a.KeptAt.IsZero() {
		t.Fatalf("kept at %v as of %v, live at %v: %v", kept.KeptAt, kept.Meta.At, a.KeptAt, err)
	}
	m.keptAt = time.Time{}
	// Without the list: not placed, a strategy located through it not said.
	k = key("commercial", []access.Scope{"roads"}, "routing_bab", "routing_bayern", "roadworks_akd")
	if a, err = s.MotorwayPlans(ctx, k, "A3"); err != nil || m.gotPlace || len(a.Strategies) != 1 || a.Strategies[0].Family != "routing_bayern" ||
		!slices.Equal(famNames(a.Meta.Families), []string{"roadworks_akd", "routing_bayern"}) {
		t.Fatalf("no list: %+v %v %v", a, famNames(a.Meta.Families), err)
	}
	// A plan placed nowhere credits no list; nothing shown credits nothing.
	m.plans = roads.MotorwayPlansRead{Rows: plansRows()[2:]}
	k = key("commercial", []access.Scope{"roads"}, "roadworks_akd", features.CorridorFamily)
	if a, err = s.MotorwayPlans(ctx, k, "A3"); err != nil || !slices.Equal(famNames(a.Meta.Families), []string{"roadworks_akd"}) || !slices.Equal(m.gotFams, []string{"roadworks_akd"}) {
		t.Fatalf("unplaced: %v %v", famNames(a.Meta.Families), err)
	}
	m.plans = roads.MotorwayPlansRead{Stale: []roads.SourceCheck{{Family: "roadworks_akd"}}}
	if a, err = s.MotorwayPlans(ctx, k, "A3"); err != nil || len(a.Meta.Families) != 0 || len(a.Stale) != 1 || len(a.Plans) != 0 {
		t.Fatalf("none: %+v %v", a, err)
	}
	m.err = errStore
	if _, err = s.MotorwayPlans(ctx, k, "A3"); !errors.Is(err, errStore) {
		t.Fatalf("store: %v", err)
	}
	m.err = nil
	r.provErr = errStore
	m.plans = roads.MotorwayPlansRead{Rows: plansRows()[2:]}
	if _, err = s.MotorwayPlans(ctx, k, "A3"); !errors.Is(err, errStore) {
		t.Fatalf("provenance: %v", err)
	}
	r.provErr, r.regErr = nil, errStore
	if _, err = s.MotorwayPlans(ctx, k, "A3"); !errors.Is(err, errStore) {
		t.Fatalf("register: %v", err)
	}
	r.regErr = nil
	if _, err = s.MotorwayPlans(ctx, key("commercial", []access.Scope{"roads"}, features.CorridorFamily), "A3"); !errors.Is(err, access.ErrNonePermitted) {
		t.Fatalf("no source: %v", err)
	}
	r.roadErr = roads.ErrUnknownRoad
	if _, err = s.MotorwayPlans(ctx, k, "A999"); !errors.Is(err, roads.ErrUnknownRoad) {
		t.Fatalf("unknown road: %v", err)
	}
}
