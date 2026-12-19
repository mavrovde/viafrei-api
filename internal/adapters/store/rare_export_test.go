package store

import (
	"context"

	"github.com/mavrovde/viafrei-api/internal/app/admission"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// AreaPunctualityOf reads an area's punctuality as Disruptions does, on the
// rare reads' own pool, for the integration tests.
func (s *Store) AreaPunctualityOf(ctx context.Context, area string, families []string) (*transit.Punctuality, error) {
	return s.areaPunctualityOf(ctx, area, families)
}

// OnRare marks ctx as a rare read's, for the integration tests.
func OnRare(ctx context.Context) context.Context { return onRare(ctx) }

// RareGate is the rare reads' gate, nil without admission, for the tests.
func (s *Store) RareGate() *admission.Gate { return s.rareGate }
