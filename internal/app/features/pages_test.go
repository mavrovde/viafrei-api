package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
)

type pagesFake struct {
	*fake
	asked []string
}

func (f *pagesFake) Catalogue(_ context.Context, _ catalogue.Query, families []string, _ time.Time) (catalogue.Page, error) {
	f.asked = slices.Sorted(slices.Values(families))
	return catalogue.Page{Families: families}, nil
}

// TestExitPagesReadRoadsParkingAndTheJunctionList: the exit pages are read
// from the roads families, the parking families only with the scope
// parking, and the location-code list; any other kind from its own
// domain's; a key without the scope roads is refused, an unknown kind too.
func TestExitPagesReadRoadsParkingAndTheJunctionList(t *testing.T) {
	ctx := context.Background()
	reg := []access.Terms{{Family: "autobahn", Domain: "roads", UseClasses: all, Version: "v1"},
		{Family: "truckpark_static", Domain: "parking", UseClasses: all, Version: "v1"},
		{Family: "bast_lcl", Domain: "places", UseClasses: all, Version: "v1"}}
	f := &pagesFake{fake: &fake{reg: reg}}
	s := features.New(features.Repositories{Register: f, Pages: f}, features.Settings{Language: "en"}, func() time.Time { return now })
	srcs := []string{"autobahn", "truckpark_static", "bast_lcl"}
	exits := catalogue.Query{Kind: catalogue.Exits, Limit: 10}
	if _, _, err := s.CataloguePage(ctx, key("commercial", []access.Scope{"roads", "parking"}, srcs...), exits); err != nil ||
		!slices.Equal(f.asked, []string{"autobahn", "bast_lcl", "truckpark_static"}) {
		t.Errorf("with parking %v %v", f.asked, err)
	}
	if _, _, err := s.CataloguePage(ctx, key("commercial", []access.Scope{"roads"}, srcs...), exits); err != nil ||
		!slices.Equal(f.asked, []string{"autobahn", "bast_lcl"}) {
		t.Errorf("without parking %v %v", f.asked, err)
	}
	if _, _, err := s.CataloguePage(ctx, key("commercial", []access.Scope{"roads"}, srcs...), catalogue.Query{Kind: catalogue.States, Limit: 10}); err != nil ||
		!slices.Equal(f.asked, []string{"autobahn"}) {
		t.Errorf("states %v %v", f.asked, err)
	}
	if _, _, err := s.CataloguePage(ctx, key("commercial", []access.Scope{"parking"}, srcs...), exits); !errors.Is(err, features.ErrScopeDenied) {
		t.Errorf("without roads: %v", err)
	}
	if _, _, err := s.CataloguePage(ctx, key("commercial", []access.Scope{"roads"}, srcs...), catalogue.Query{Kind: "junctions"}); !errors.Is(err, catalogue.ErrUnknownKind) {
		t.Errorf("unknown kind: %v", err)
	}
}
