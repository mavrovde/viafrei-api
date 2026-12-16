package store

import (
	"context"
	"slices"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// KeptLandQueries are the kept Land questions, for the integration tests;
// KeptCountryQueries the whole country's, its own (keptNationalQueries)
// with them.
var (
	KeptLandQueries    = keptLandQueries
	KeptCountryQueries = append(slices.Clone(keptLandQueries), keptNationalQueries...)
)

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

// WarmCountry registers the whole country (de) with every kept question of
// it (KeptCountryQueries) for each family set and reads it once, as its
// first question and the keeper's step do; it answers the keys left cold.
func (s *Store) WarmCountry(ctx context.Context, fams []roads.Families) []string {
	if s.landKept == nil {
		return nil
	}
	for _, f := range fams {
		for key, read := range s.askOf(access.AudienceOf(ctx), f, KeptCountryQueries, nationalState) {
			s.landKept.kept.lookup(key, read, false)
		}
	}
	return s.landKept.kept.warm(ctx)
}
