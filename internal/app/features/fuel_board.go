package features

import (
	"context"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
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
}

// FuelBoard answers the national fuel board for key, as the platform builds
// it at the service's now (energy.BuildFuelBoard), with the national
// summary today's fuel tile shows above it (energy.BuildFuelSummary),
// window being the cache window, and the credits of the families it reads.
// The board is the site's alone: a key without the scope site, or one some
// family feeding the prices or the gazetteer is not permitted to, is
// refused access.ErrNonePermitted, as the board reads every family whole.
func (s *Service) FuelBoard(ctx context.Context, key access.Record, window time.Duration) (energy.FuelBoard, error) {
	if !key.Plan.Has(access.ScopeSite) {
		return energy.FuelBoard{}, access.ErrNonePermitted
	}
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return energy.FuelBoard{}, err
	}
	answering, err := s.fuelAnswering(ctx, reg)
	if err != nil {
		return energy.FuelBoard{}, err
	}
	_, partial, err := gate.Answer(answering)
	if err != nil {
		return energy.FuelBoard{}, err
	}
	// Every station's town is read from the gazetteer, and the answer
	// credits it: a key the gazetteer's family is not permitted to is
	// refused the board whole, as it is for a partial fuel family.
	if partial || !gate.Permits(gazetteerFamily) {
		return energy.FuelBoard{}, access.ErrNonePermitted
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
	// Each town the site links carries its place page's slug, one read for
	// every Gemeinde the board and the summary name.
	towns := b.Towns()
	if len(towns) > 0 {
		keys := make([]string, 0, len(towns))
		for _, t := range towns {
			keys = append(keys, t.AGS)
		}
		slices.Sort(keys)
		slugs, err := s.repos.FuelBoards.TownSlugs(ctx, slices.Compact(keys))
		if err != nil {
			return energy.FuelBoard{}, err
		}
		for _, t := range towns {
			if v, ok := slugs[t.AGS]; ok {
				t.Slug = &v
			}
		}
	}
	// The answer credits the prices' families and the gazetteer, each with
	// its register line, as every other answer does.
	if b.Credits, err = s.creditsOf(ctx, append(slices.Clone(answering), gazetteerFamily)); err != nil {
		return energy.FuelBoard{}, err
	}
	return b, nil
}
