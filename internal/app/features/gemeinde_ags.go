package features

import (
	"context"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// GemeindeByAGS answers the Gemeinde whose official key is ags for key, as
// the platform names a Gemeinde by its key (the site's motorway, fuel and
// place pages): of the places families the key may read, its family
// credited; places.ErrNotFound when none holds it.
func (s *Service) GemeindeByAGS(ctx context.Context, key access.Record, ags string) (places.AgsGemeinde, Answer[struct{}], error) {
	var g places.AgsGemeinde
	_, meta, err := listedOwn(ctx, s, key, "places", func(permitted []string) (struct{}, []string, error) {
		var err error
		if g, err = s.repos.Places.GemeindeByAGS(ctx, ags, permitted); err != nil {
			return struct{}{}, nil, err
		}
		return struct{}{}, []string{g.Family}, nil
	})
	if err != nil {
		return places.AgsGemeinde{}, Answer[struct{}]{}, err
	}
	return g, meta, nil
}
