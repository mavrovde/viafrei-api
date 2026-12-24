package features

import (
	"context"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// PlansAnswer is a motorway's switched strategies and plans with their
// provenance.
type PlansAnswer struct {
	Road string
	roads.MotorwayPlans
	Meta Answer[struct{}]
	// KeptAt is the instant of the kept read the rows are from; zero when
	// they were read for this answer.
	KeptAt time.Time
}

// MotorwayPlans answers "what does the motorway operator plan or recommend
// on this motorway" for key, as the platform's motorway page says it on the
// whole motorway: the switched strategies of the strategy sources and the
// plans of the plans-only sources the key may read (roads.MotorwayPlansOf),
// each source only while it is current, a stale one named with its last
// check. A plan is placed on the road's junction register only when the key
// may read the location code list. A key that may read none of the sources
// reads none (access.ErrNonePermitted). Credited are the sources of the
// rows shown, the location code list beside a strategy located through it
// (roads.TMCLocatedStrategyFamilies), and the list when a plan is placed on
// it. A road the register does not hold is roads.ErrUnknownRoad.
func (s *Service) MotorwayPlans(ctx context.Context, key access.Record, road string) (PlansAnswer, error) {
	r, err := s.repos.Roads.Road(ctx, road)
	if err != nil {
		return PlansAnswer{}, err
	}
	_, gate, err := s.gate(ctx, key)
	if err != nil {
		return PlansAnswer{}, err
	}
	permitted := slices.DeleteFunc(roads.PlanReadFamilies(), func(f string) bool { return !gate.Permits(f) })
	if len(permitted) == 0 {
		return PlansAnswer{}, access.ErrNonePermitted
	}
	tmc := gate.Permits(CorridorFamily)
	now, kctx := s.now(), provenance.WithKept(ctx) // the plans may be a kept read's
	read, err := s.repos.Motorways.MotorwayPlans(kctx, r.Ref, permitted, now, tmc)
	if err != nil {
		return PlansAnswer{}, err
	}
	if !tmc {
		// Without the list nothing is placed on it, and a strategy located
		// through it is not said.
		read.Register = nil
		read.Rows = slices.DeleteFunc(read.Rows, func(x roads.StrategyRow) bool {
			return roads.LocatedByCode(x.Family)
		})
	}
	p := roads.MotorwayPlansOf(read.Rows, read.Stale, read.Register)
	s.plansWithoutCodes(&p)
	var credited []string
	for _, st := range p.Strategies {
		credited = append(append(credited, st.Family), publishers(st.Origins)...)
		if roads.LocatedByCode(st.Family) {
			credited = append(credited, CorridorFamily)
		}
	}
	for _, pl := range p.Plans {
		credited = append(append(credited, pl.Family), publishers(pl.Origins)...)
	}
	if p.Placed {
		credited = append(credited, CorridorFamily)
	}
	slices.Sort(credited)
	credited = slices.Compact(credited)
	attributed, err := s.attributed(ctx, credited)
	if err != nil {
		return PlansAnswer{}, err
	}
	s.translateTexts(ctx, attributed, planTexts(ctx, &p))
	keptAt := provenance.KeptReadAt(kctx)
	return PlansAnswer{Road: r.Ref, MotorwayPlans: p, KeptAt: keptAt, Meta: Answer[struct{}]{Families: attributed, At: oldestRead(now, keptAt)}}, nil
}
