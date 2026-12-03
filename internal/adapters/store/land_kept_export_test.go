package store

import (
	"context"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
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

// WarmLands registers every Land, 01 to 16, with every kept question for
// each family set of fams, for the audience of ctx, and runs the start
// lap: for the integration tests, which compare every kept question with
// its live read.
func (s *Store) WarmLands(ctx context.Context, fams []roads.Families) []string {
	if s.landKept == nil {
		return nil
	}
	for _, f := range fams {
		for key, read := range s.askEvery(access.AudienceOf(ctx), f, keptLandQueries) {
			s.landKept.kept.lookup(key, read, false)
		}
	}
	return s.landKept.kept.warm(ctx)
}
