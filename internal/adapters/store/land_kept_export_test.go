package store

import (
	"context"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// KeptLandQueries are the kept Land questions, for the integration tests.
var KeptLandQueries = keptLandQueries

// ReadLand reads one Land with every kept question, as the keeper does, for
// the integration tests.
func (s *Store) ReadLand(ctx context.Context, state string, fams roads.Families) error {
	asked := map[string]roads.AreaQuery{}
	for _, q := range keptLandQueries {
		q.State = state
		asked[variantKey(q)] = q
	}
	_, err := s.readLand(ctx, state, fams, asked)
	return err
}
