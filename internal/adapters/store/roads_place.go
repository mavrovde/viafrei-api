package store

import (
	"context"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// placeSituations places each situation of items on the junction register
// of its motorway (roads.PlaceSituation), as the platform's motorway page
// places its entries: the register from the road shapes (shapes), each
// junction with its town from the junction Länder read while it is current
// and holds the road, else read in tx. A situation on no road of the
// register is not placed. Each road is read once. It says of each situation
// whether its point is a location code's (markCodePlaces).
func (s *Store) placeSituations(ctx context.Context, tx pgx.Tx, shapes map[string]roadShape, items []roads.Situation) error {
	var points []placed
	for i := range items {
		// The road operator's points are its own.
		if v := &items[i]; v.Location != nil && v.Family != roads.MotorwayFamily {
			points = append(points, placed{v.Location.Lon, v.Location.Lat, &v.ByCode})
		}
	}
	if err := s.markCodePlaces(ctx, tx, points); err != nil {
		return err
	}
	lands := s.lands.current(s.nowFn(), s.roads.staleFor)
	regs := map[string]*roads.Register{}
	for i := range items {
		v := &items[i]
		if v.Road == nil {
			continue
		}
		reg, read := regs[*v.Road]
		if !read {
			var err error
			if reg, err = registerOf(ctx, tx, shapes, lands, *v.Road); err != nil {
				return err
			}
			regs[*v.Road] = reg
		}
		if reg != nil {
			v.Place = roads.PlaceSituation(*reg, *v, roads.MotorwayFamily)
		}
	}
	return nil
}

// registerOf is the register of road with its junctions' towns; nil when
// the road has no register or no junction in it.
func registerOf(ctx context.Context, tx pgx.Tx, shapes map[string]roadShape, lands map[string]roadLands, road string) (*roads.Register, error) {
	sh, ok := shapes[road]
	if !ok || len(sh.register.Junctions) == 0 {
		return nil, nil
	}
	l, warm := lands[road]
	if !warm {
		var err error
		if l, err = roadLandsIn(ctx, tx, road); err != nil {
			return nil, err
		}
	}
	reg := roads.Register{Junctions: slices.Clone(sh.register.Junctions), Line: sh.register.Line, Services: sh.register.Services}
	for k := range reg.Junctions {
		reg.Junctions[k].Town = l.towns[reg.Junctions[k].Code]
		reg.Junctions[k].Land = l.byJunction["58:1:"+strconv.Itoa(reg.Junctions[k].Code)]
	}
	return &reg, nil
}
