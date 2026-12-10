package features

import (
	"context"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// MotorwayFuelAnswer is the fuel along a motorway, as the platform's
// motorway fuel card lists it: its stations in road order, what places
// them on the road, and the cache window that marks a price current.
type MotorwayFuelAnswer struct {
	Road     string
	Along    roads.FuelAlong
	Stations []energy.MotorwayFuelStation
	Window   time.Duration
	Meta     Answer[struct{}]
}

// MotorwayFuel answers the filling stations along the motorway road, or
// the stretch q of it (nil: the whole road), for key, as the platform's
// motorway fuel card reads them at the service's now: every station within
// reach of a service area or a junction of it, with its prices held over
// the held window (energy.FuelPriceHeldS, or the cache window when wider),
// a price inside the cache window window being current; at most
// energy.MotorwayFuelMax (energy.MotorwayFuelStations). It is the site's
// alone, as the card is: a key without the scope site is refused
// access.ErrNonePermitted. A motorway the road register does not hold is
// roads.ErrUnknownRoad.
func (s *Service) MotorwayFuel(ctx context.Context, key access.Record, road string, q *roads.StretchQuery, window time.Duration) (MotorwayFuelAnswer, error) {
	r, err := s.repos.Roads.Road(ctx, road)
	if err != nil {
		return MotorwayFuelAnswer{}, err
	}
	if !key.Plan.Has(access.ScopeSite) {
		return MotorwayFuelAnswer{}, access.ErrNonePermitted
	}
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return MotorwayFuelAnswer{}, err
	}
	answering, err := s.fuelAnswering(ctx, reg)
	if err != nil {
		return MotorwayFuelAnswer{}, err
	}
	permitted, partial, err := gate.Answer(answering)
	if err != nil {
		return MotorwayFuelAnswer{}, err
	}
	now := s.now()
	along, rows, err := s.repos.FuelBoards.MotorwayFuel(ctx, r.Ref, q, permitted, now, max(energy.FuelPriceHeldS*time.Second, window))
	if err != nil {
		return MotorwayFuelAnswer{}, err
	}
	out := MotorwayFuelAnswer{Road: r.Ref, Along: along, Window: window,
		Stations: energy.MotorwayFuelStations(rows, now, window, energy.MotorwayFuelMax)}
	// The answer credits the families of the stations it lists, each with
	// its register line, as every other answer does.
	var listed []string
	for _, st := range out.Stations {
		listed = append(listed, st.Family)
	}
	slices.Sort(listed)
	fams, err := s.creditsOf(ctx, slices.Compact(listed))
	if err != nil {
		return MotorwayFuelAnswer{}, err
	}
	out.Meta = Answer[struct{}]{Families: fams, Partial: partial, At: now}
	return out, nil
}
