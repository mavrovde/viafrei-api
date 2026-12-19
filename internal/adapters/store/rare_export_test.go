package store

import (
	"context"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// AreaPunctualityOf reads an area's punctuality as Disruptions does, on the
// rare reads' own pool, for the integration tests.
func (s *Store) AreaPunctualityOf(ctx context.Context, area string, families []string) (*transit.Punctuality, error) {
	return s.areaPunctualityOf(ctx, area, families)
}
