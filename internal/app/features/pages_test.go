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
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

type pagesFake struct {
	*fake
	roadSituationsRead
	asked []string
	q     catalogue.Query
	items []catalogue.Entry
	lastingRead
}

func (f *pagesFake) Catalogue(_ context.Context, q catalogue.Query, families []string, _ time.Time) (catalogue.Page, error) {
	f.asked = slices.Sorted(slices.Values(families))
	f.q = q
	return catalogue.Page{Families: families, Items: slices.Clone(f.items)}, nil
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

// The station catalogue credits the zHV for the timetable register's
// stations and names it as their family, as the site's station catalogue
// does, while the post-check stays on the families read (a key not
// permitted the zHV reads the page); any other kind keeps its families.
func TestTheStationCatalogueCreditsTheZHV(t *testing.T) {
	ctx := context.Background()
	reg := []access.Terms{{Family: transit.TimetableFamily, Domain: "transit", UseClasses: all, Version: "v1"},
		{Family: "db_stada", Domain: "transit", UseClasses: all, Version: "v1"},
		{Family: "autobahn", Domain: "roads", UseClasses: all, Version: "v1"}}
	tt, stada := transit.TimetableFamily, "db_stada"
	f := &pagesFake{fake: &fake{reg: reg}, items: []catalogue.Entry{{Slug: "a", Family: &tt}, {Slug: "b", Family: &stada}, {Slug: "c"}}}
	s := features.New(features.Repositories{Register: f, Pages: f}, features.Settings{Language: "en"}, func() time.Time { return now })
	k := key("commercial", []access.Scope{"transit", "roads"}, tt, stada, "autobahn")
	p, a, err := s.CataloguePage(ctx, k, catalogue.Query{Kind: catalogue.Stations, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if *p.Items[0].Family != transit.ZHVFamily || *p.Items[1].Family != stada || p.Items[2].Family != nil {
		t.Errorf("entries %+v", p.Items)
	}
	if got := names(a.Families); !slices.Contains(got, transit.ZHVFamily) || !slices.Contains(got, stada) || slices.Contains(got, tt) {
		t.Errorf("credits %v", got)
	}
	f.items = []catalogue.Entry{{Slug: "a", Family: &tt}}
	if p, a, err = s.CataloguePage(ctx, k, catalogue.Query{Kind: catalogue.States, Limit: 10}); err != nil || *p.Items[0].Family != tt ||
		!slices.Equal(names(a.Families), []string{"autobahn"}) {
		t.Errorf("states %+v %v %v", p.Items, names(a.Families), err)
	}
}

// TestThePlaceCatalogueIsCappedAboveAFloorOnly: a floor above 0 asks the
// store for the PlacesLargest largest, a floor of 0 for every place; another
// kind is never capped, whatever its caller sent.
func TestThePlaceCatalogueIsCappedAboveAFloorOnly(t *testing.T) {
	ctx := context.Background()
	reg := []access.Terms{{Family: "bkg_gvisys", Domain: "places", UseClasses: all, Version: "v1"},
		{Family: "autobahn", Domain: "roads", UseClasses: all, Version: "v1"}}
	f := &pagesFake{fake: &fake{reg: reg}}
	s := features.New(features.Repositories{Register: f, Pages: f}, features.Settings{Language: "en", PlacesLargest: 3000}, func() time.Time { return now })
	k := key("commercial", []access.Scope{"places", "roads"}, "bkg_gvisys", "autobahn")
	for _, c := range []struct {
		q    catalogue.Query
		want int
	}{
		{catalogue.Query{Kind: catalogue.Places, Limit: 10, MinPopulation: catalogue.PlacesMinPopulation}, 3000},
		{catalogue.Query{Kind: catalogue.Places, Limit: 10, MinPopulation: 1}, 3000},
		{catalogue.Query{Kind: catalogue.Places, Limit: 10, PlacesLargest: 7}, 0},
		{catalogue.Query{Kind: catalogue.Roads, Limit: 10, MinPopulation: 5, PlacesLargest: 7}, 0},
	} {
		if _, _, err := s.CataloguePage(ctx, k, c.q); err != nil || f.q.PlacesLargest != c.want {
			t.Errorf("%+v: asked the store %+v, %v", c.q, f.q, err)
		}
	}
}

// TestFuelAndStopPagesReadTheirOwnDomains: the fuel pages are read from
// the energy families under the scope energy, the stop pages from the
// transit families under the scope transit, each keeping the families it
// reads (a stop's timetable family is never credited to the zHV); a key
// without the kind's scope is refused.
func TestFuelAndStopPagesReadTheirOwnDomains(t *testing.T) {
	ctx := context.Background()
	reg := []access.Terms{{Family: "tankerkoenig", Domain: "energy", UseClasses: all, Version: "v1"},
		{Family: transit.TimetableFamily, Domain: "transit", UseClasses: all, Version: "v1"},
		{Family: "autobahn", Domain: "roads", UseClasses: all, Version: "v1"}}
	f := &pagesFake{fake: &fake{reg: reg}}
	s := features.New(features.Repositories{Register: f, Pages: f}, features.Settings{Language: "en"}, func() time.Time { return now })
	srcs := []string{"tankerkoenig", transit.TimetableFamily, "autobahn"}
	both := key("commercial", []access.Scope{"energy", "transit"}, srcs...)
	if _, _, err := s.CataloguePage(ctx, both, catalogue.Query{Kind: catalogue.Fuel, Limit: 10}); err != nil || !slices.Equal(f.asked, []string{"tankerkoenig"}) {
		t.Errorf("fuel %v %v", f.asked, err)
	}
	tt := transit.TimetableFamily
	f.items = []catalogue.Entry{{Slug: "koeln-hbf/de-05315-11211", Family: &tt}}
	p, a, err := s.CataloguePage(ctx, both, catalogue.Query{Kind: catalogue.Stops, Limit: 10})
	if err != nil || !slices.Equal(f.asked, []string{tt}) || *p.Items[0].Family != tt || !slices.Equal(names(a.Families), []string{tt}) {
		t.Errorf("stops %v %+v %v %v", f.asked, p.Items, names(a.Families), err)
	}
	if _, _, err := s.CataloguePage(ctx, key("commercial", []access.Scope{"transit"}, srcs...), catalogue.Query{Kind: catalogue.Fuel, Limit: 10}); !errors.Is(err, features.ErrScopeDenied) {
		t.Errorf("fuel without energy: %v", err)
	}
	if _, _, err := s.CataloguePage(ctx, key("commercial", []access.Scope{"energy"}, srcs...), catalogue.Query{Kind: catalogue.Stops, Limit: 10}); !errors.Is(err, features.ErrScopeDenied) {
		t.Errorf("stops without transit: %v", err)
	}
}
