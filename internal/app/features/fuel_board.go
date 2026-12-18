package features

import (
	"context"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// FuelBoards is the national fuel board's read.
type FuelBoards interface {
	// FuelBoard reads the board at the instant at (energy.FuelBoardRow, in
	// the board's order): held is the held window, window the cache window.
	FuelBoard(ctx context.Context, at time.Time, held, window time.Duration) ([]energy.FuelBoardRow, error)
	// FuelSummary reads the national summary at the instant at
	// (energy.FuelSummaryRow, one per grade in code order): window is the
	// cache window.
	FuelSummary(ctx context.Context, at time.Time, window time.Duration) ([]energy.FuelSummaryRow, error)
	// TownSlugs reads the stored page slug of each Gemeinde key of ags
	// that has one; a key with none is absent.
	TownSlugs(ctx context.Context, ags []string) (map[string]string, error)
	// MotorwayFuel reads the filling stations along the motorway road, or
	// along the stretch q of it (nil: the whole road), of the families,
	// each with its prices held at the instant at over the held window
	// (energy.MotorwayFuelRow, in the read's order), and what places them
	// on the road; an exit that is no junction of the road is
	// roads.ErrUnknownExit.
	MotorwayFuel(ctx context.Context, road string, q *roads.StretchQuery, families []string, at time.Time, held time.Duration) (roads.FuelAlong, []energy.MotorwayFuelRow, error)
}

// FuelBoard answers the national fuel board for key, as the platform builds
// it at the service's now (energy.BuildFuelBoard), with the national
// summary today's fuel tile shows above it (energy.BuildFuelSummary),
// window being the cache window, and the credits of the families it reads.
// The board is the site's alone: a key without the scope site, or one some
// family feeding the prices or the gazetteer is not permitted to, is
// refused access.ErrNonePermitted, as the board reads every family whole.
func (s *Service) FuelBoard(ctx context.Context, key access.Record, window time.Duration) (energy.FuelBoard, error) {
	answering, err := s.fuelSiteFamilies(ctx, key)
	if err != nil {
		return energy.FuelBoard{}, err
	}
	held := max(energy.FuelPriceHeldS*time.Second, window)
	at := s.now()
	rows, err := s.repos.FuelBoards.FuelBoard(ctx, at, held, window)
	if err != nil {
		return energy.FuelBoard{}, err
	}
	sum, err := s.repos.FuelBoards.FuelSummary(ctx, at, window)
	if err != nil {
		return energy.FuelBoard{}, err
	}
	b := energy.BuildFuelBoard(rows, window)
	b.At = at
	b.Summary = energy.BuildFuelSummary(sum)
	if err := s.fuelTownSlugs(ctx, b.Towns()); err != nil {
		return energy.FuelBoard{}, err
	}
	// The answer credits the prices' families and the gazetteer, each with
	// its register line, as every other answer does.
	if b.Credits, err = s.creditsOf(ctx, append(slices.Clone(answering), gazetteerFamily)); err != nil {
		return energy.FuelBoard{}, err
	}
	return b, nil
}

// FuelNational answers the national fuel figure for key: the summary
// today's fuel tile shows, read at the service's now over window (the
// national figure's own, fuel.national_window, not the cache window), of
// which each grade sampled over at least minStations stations
// is stated (energy.BuildFuelNational), with the credits of the families
// it reads. It is the site's alone, refused as the board is.
func (s *Service) FuelNational(ctx context.Context, key access.Record, window time.Duration, minStations int) (energy.FuelNational, error) {
	answering, err := s.fuelSiteFamilies(ctx, key)
	if err != nil {
		return energy.FuelNational{}, err
	}
	at := s.now()
	sum, err := s.repos.FuelBoards.FuelSummary(ctx, at, window)
	if err != nil {
		return energy.FuelNational{}, err
	}
	n := energy.BuildFuelNational(sum, window, minStations)
	n.At = at
	if err := s.fuelTownSlugs(ctx, n.Towns()); err != nil {
		return energy.FuelNational{}, err
	}
	if n.Credits, err = s.creditsOf(ctx, append(slices.Clone(answering), gazetteerFamily)); err != nil {
		return energy.FuelNational{}, err
	}
	return n, nil
}

// fuelSiteFamilies are the fuel families a site answer of key reads: a key
// without the scope site, or one some family feeding the prices or the
// gazetteer is not permitted to, is refused access.ErrNonePermitted, as
// the site's fuel answers read every family whole.
func (s *Service) fuelSiteFamilies(ctx context.Context, key access.Record) ([]string, error) {
	if !key.Plan.Has(access.ScopeSite) {
		return nil, access.ErrNonePermitted
	}
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return nil, err
	}
	answering, err := s.fuelAnswering(ctx, reg)
	if err != nil {
		return nil, err
	}
	_, partial, err := gate.Answer(answering)
	if err != nil {
		return nil, err
	}
	// Every station's town is read from the gazetteer, and the answer
	// credits it: a key the gazetteer's family is not permitted to is
	// refused the answer whole, as it is for a partial fuel family.
	if partial || !gate.Permits(gazetteerFamily) {
		return nil, access.ErrNonePermitted
	}
	return answering, nil
}

// fuelTownSlugs sets each town's place page slug, one read for every
// Gemeinde named; none is read when no town is named.
func (s *Service) fuelTownSlugs(ctx context.Context, towns []*energy.FuelTown) error {
	if len(towns) == 0 {
		return nil
	}
	keys := make([]string, 0, len(towns))
	for _, t := range towns {
		keys = append(keys, t.AGS)
	}
	slices.Sort(keys)
	slugs, err := s.repos.FuelBoards.TownSlugs(ctx, slices.Compact(keys))
	if err != nil {
		return err
	}
	for _, t := range towns {
		if v, ok := slugs[t.AGS]; ok {
			t.Slug = &v
		}
	}
	return nil
}
