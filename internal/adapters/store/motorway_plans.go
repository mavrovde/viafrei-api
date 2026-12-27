package store

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// MotorwayPlans reads the switched strategies and the plans of families on
// road at now, as the platform's motorway page reads them: the sources'
// checks, then over the current ones the strategies' and plans' statement
// (StrategyPlanMax a road, StrategyPlanDays ahead), the plans placed on the
// road's register when place is set. While the kept read of every
// motorway's plans answers (keptPlans), the rows are its, as of its read,
// and the register is worked out from the roads and Länder held in memory.
func (s *Store) MotorwayPlans(ctx context.Context, road string, families []string, now time.Time, place bool) (roads.MotorwayPlansRead, error) {
	var out roads.MotorwayPlansRead
	if len(families) == 0 {
		return out, nil
	}
	var shapes map[string]roadShape
	if place {
		var err error
		if shapes, err = s.roadShapes(ctx); err != nil {
			return out, err
		}
	}
	lands := s.lands.current(s.nowFn(), s.roads.staleFor)
	out, sourced, kept := s.keptPlans(ctx, road, families)
	if kept {
		if !place || !sourced {
			return out, nil
		}
		if _, warm := lands[road]; warm {
			reg, err := registerOf(ctx, nil, shapes, lands, road) // the Länder held: no read
			out.Register = reg
			return out, err
		}
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (roads.MotorwayPlansRead, error) {
		out := out
		if !kept {
			byRoad, stale, err := s.plansIn(ctx, tx, []string{road}, families, now)
			out = roads.MotorwayPlansRead{Rows: byRoad[road], Stale: stale}
			// Without a current source nothing is placed.
			if err != nil || !place || byRoad == nil {
				return out, err
			}
		}
		var err error
		out.Register, err = registerOf(ctx, tx, shapes, lands, road)
		return out, err
	})
}

// plansIn reads the strategies and plans of the current ones of families at
// now, by road of list in the statement's order, and the sources that are
// not current; no map when none is.
func (s *Store) plansIn(ctx context.Context, tx pgx.Tx, list, families []string, now time.Time) (map[string][]roads.StrategyRow, []roads.SourceCheck, error) {
	rows, _ := run(ctx, tx, roadStatusChecks, families)
	checks, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.SourceCheck, error) {
		var v roads.SourceCheck
		return v, r.Scan(&v.Family, &v.CadenceS, &v.CheckedAt, &v.Paused)
	})
	if err != nil {
		return nil, nil, err
	}
	current, stale := roads.CurrentStrategyFamilies(families, checks, now)
	if len(current) == 0 {
		return nil, stale, nil
	}
	rows, _ = run(ctx, tx, roadStatusStrategy, current, list, now, now.Add(roads.StrategyPlanDays*24*time.Hour),
		roads.StrategyPlanMax, roads.StrategyFamilies())
	all, err := pgx.CollectRows(rows, scanStrategyRow)
	if err != nil {
		return nil, stale, err
	}
	var points []placed
	for i := range all {
		if v := &all[i]; v.Lon != nil && v.Lat != nil {
			points = append(points, placed{*v.Lon, *v.Lat, &v.ByCode})
		}
	}
	if err := s.markCodePlaces(ctx, tx, points); err != nil {
		return nil, stale, err
	}
	byRoad := map[string][]roads.StrategyRow{}
	for _, r := range all {
		byRoad[r.Road] = append(byRoad[r.Road], r)
	}
	return byRoad, stale, nil
}

// roadPlans is one read of every motorway's plans: the roads it read, their
// rows, and the sources that were not current at it.
type roadPlans struct {
	read   map[string]bool
	byRoad map[string][]roads.StrategyRow
	stale  []roads.SourceCheck
}

// keptPlans answers road's plans of families from the kept read of every
// motorway's (WithKeeper, db.kept_refresh_at), noting its instant on ctx
// (provenance.NoteKeptRead). A place's motorways ask three roads' plans, one
// read and one admission permit each, for rows their sources change every
// quarter of an hour at most; the keeper reads all roads in one read. False
// without a kept read, which is then registered for the keeper, or for a
// road it did not read: the caller reads live. sourced is whether any source
// was current at it.
func (s *Store) keptPlans(ctx context.Context, road string, families []string) (out roads.MotorwayPlansRead, sourced, kept bool) {
	if s.nowKept == nil {
		return out, false, false
	}
	aud, families := access.AudienceOf(ctx), slices.Clone(families)
	// The families in their order: the statement ranks a road's plans by it.
	r, at, ok := s.nowKept.lookup(strings.Join([]string{string(aud), "motorway_plans", strings.Join(families, ",")}, "|"),
		func(ctx context.Context) (keptValue[any], error) {
			ctx = access.WithAudience(ctx, aud)
			now := s.nowFn()
			shapes, err := s.roadShapes(ctx)
			if err != nil {
				return keptValue[any]{}, err
			}
			list := slices.Sorted(maps.Keys(shapes))
			v, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (roadPlans, error) {
				byRoad, stale, err := s.plansIn(ctx, tx, list, families, now)
				return roadPlans{byRoad: byRoad, stale: stale}, err
			})
			v.read = make(map[string]bool, len(list))
			for _, road := range list {
				v.read[road] = true
			}
			return keptValue[any]{at: now, v: v}, err
		}, false)
	v, _ := r.v.(roadPlans) // the read's name in the key fixes the type
	if !ok || !v.read[road] {
		return out, false, false
	}
	provenance.NoteKeptRead(ctx, at)
	// Copies: the caller changes what it is answered, every request shares
	// the kept rows.
	return roads.MotorwayPlansRead{Rows: slices.Clone(v.byRoad[road]), Stale: slices.Clone(v.stale)}, v.byRoad != nil, true
}
