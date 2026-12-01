package features

import (
	"context"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
)

// Pages is the port of the catalogue of reference records.
type Pages interface {
	// Catalogue returns one page of q.Kind's records of families at now.
	Catalogue(ctx context.Context, q catalogue.Query, families []string, now time.Time) (catalogue.Page, error)
}

// pageScopes are the scope and register domain each kind is read under:
// the stations of the transit register, the place pages of the
// gazetteer, the charging pages of the energy families, the road pages of
// the roads families and the Land pages' instant of the road operator's.
var pageScopes = map[catalogue.Kind]access.Scope{
	catalogue.Stations: "transit",
	catalogue.Places:   "places",
	catalogue.Charging: "energy",
	catalogue.Roads:    "roads",
	catalogue.States:   "roads",
}

// CataloguePage answers one page of a kind's records for key, from the
// families of the kind's domain it may read (the scope of the kind
// required), crediting the families whose records the page lists.
func (s *Service) CataloguePage(ctx context.Context, key access.Record, q catalogue.Query) (catalogue.Page, Answer[struct{}], error) {
	scope, ok := pageScopes[q.Kind]
	if !ok {
		return catalogue.Page{}, Answer[struct{}]{}, catalogue.ErrUnknownKind
	}
	if !key.Plan.Has(scope) {
		return catalogue.Page{}, Answer[struct{}]{}, ErrScopeDenied
	}
	return listedOwn(ctx, s, key, string(scope), func(permitted []string) (catalogue.Page, []string, error) {
		p, err := s.repos.Pages.Catalogue(ctx, q, permitted, s.now())
		return p, p.Families, err
	})
}
