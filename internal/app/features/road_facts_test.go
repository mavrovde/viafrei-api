package features_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// lastingRead is the lasting roads' and the road facts' part of pagesFake.
type lastingRead struct {
	lasting    []catalogue.LastingRoad
	lastingErr error
	decidedBy  []string
	facts      catalogue.RoadFacts
	noRoad     bool
	factsErr   error
	factsOf    []string
}

func (f *lastingRead) LastingRoads(_ context.Context, families []string) ([]catalogue.LastingRoad, error) {
	f.decidedBy = families
	return f.lasting, f.lastingErr
}

func (f *lastingRead) RoadFacts(_ context.Context, _ catalogue.RoadPage, families []string) (catalogue.RoadFacts, bool, error) {
	f.factsOf = slices.Sorted(slices.Values(families))
	return f.facts, !f.noRoad, f.factsErr
}

// lastingRegister holds a source of every kind of terms: open ones, one for
// ViaFrei's own keys, one for consumers alone, one whose terms a person
// accepts, one nobody may read yet.
var lastingRegister = []access.Terms{
	{Family: "traffic_bw", Domain: "roads", UseClasses: all, Version: "v1", Audience: access.AudiencePublic},
	{Family: "roadworks_bayern", Domain: "roads", UseClasses: all, Version: "v1", Audience: access.AudiencePublic},
	{Family: "bast_lcl", Domain: "roads", UseClasses: all, Version: "v1", Audience: access.AudiencePublic},
	{Family: "bkg_gvisys", Domain: "places", UseClasses: all, Version: "v1", Audience: access.AudiencePublic},
	{Family: "charge", Domain: "energy", UseClasses: all, Version: "v1", Audience: access.AudiencePublic},
	{Family: "fuel", Domain: "energy", UseClasses: []access.UseClass{"consumer"}, Version: "v1", Audience: access.AudienceOwn},
	{Family: "park", Domain: "parking", UseClasses: all, Version: "v1", Audience: access.AudiencePublic},
	{Family: "park_consumer", Domain: "parking", UseClasses: []access.UseClass{"consumer"}, Version: "v1", Audience: access.AudiencePublic},
	{Family: "park_terms", Domain: "parking", UseClasses: all, Version: "v1", Audience: access.AudiencePublic, AcceptanceRequired: true},
	{Family: "park_new", Domain: "parking", Version: "v1", Audience: access.AudiencePublic},
	{Family: "park_off", Domain: "parking", UseClasses: all, Version: "v1", Audience: access.AudiencePublic},
}

func lastingService(reg []access.Terms) (*features.Service, *pagesFake) {
	f := &pagesFake{fake: &fake{reg: reg}}
	return features.New(features.Repositories{Register: f, Pages: f}, features.Settings{Language: "de", Disabled: []string{"park_off"}}, func() time.Time { return now }), f
}

// The lasting roads of the road catalogue are decided by the sources every
// key may read for every use, whatever the key's own; those of them it may
// read are credited, and one it may not makes nothing partial. While the
// roads are not computed the catalogue fails, and without the list of road
// points it says nothing of them.
func TestTheRoadCatalogueListsTheLastingRoads(t *testing.T) {
	ctx := context.Background()
	s, f := lastingService(lastingRegister)
	f.lasting = []catalogue.LastingRoad{{Slug: "b1"}}
	k := key("consumer", []access.Scope{"roads"}, "traffic_bw", "roadworks_bayern", "bast_lcl", "charge")
	q := catalogue.Query{Kind: catalogue.Roads, Limit: 10}
	_, a, err := s.CataloguePage(ctx, k, q)
	if err != nil || a.Partial || f.q.Lasting == nil || !slices.Equal(*f.q.Lasting, f.lasting) {
		t.Fatalf("%v, partial %t, asked %+v", err, a.Partial, f.q)
	}
	if want := []string{"bast_lcl", "bkg_gvisys", "roadworks_bayern", "traffic_bw"}; !slices.Equal(f.decidedBy, want) {
		t.Errorf("decided by %v, want %v", f.decidedBy, want)
	}
	if want := []string{"bast_lcl", "roadworks_bayern", "traffic_bw"}; !slices.Equal(f.asked, want) {
		t.Errorf("read of %v, want %v", f.asked, want)
	}
	f.lastingErr = catalogue.ErrNotComputed
	if _, _, err := s.CataloguePage(ctx, k, q); !errors.Is(err, catalogue.ErrNotComputed) {
		t.Errorf("not computed: %v", err)
	}
	s, f = lastingService(lastingRegister[:1])
	if _, _, err := s.CataloguePage(ctx, k, q); err != nil || f.q.Lasting != nil || f.decidedBy != nil {
		t.Errorf("without the list: %v %+v", err, f.q)
	}
	f.regErr = errors.New("boom")
	if _, _, err := s.CataloguePage(ctx, k, q); !errors.Is(err, f.regErr) {
		t.Errorf("register: %v", err)
	}
}

// A road's facts are read of the families of the key's domains, credited
// with those of what lies at it; the site's page slugs are its own key's;
// whether the road is lasting is the list's word, unknown while that is not
// computed.
func TestRoadFactsAreReadOfTheKeysDomains(t *testing.T) {
	ctx := context.Background()
	s, f := lastingService(lastingRegister)
	slug, works, accident := "tankstelle", "roadworks", "accident"
	set := func() {
		f.facts = catalogue.RoadFacts{Lands: []string{"09"}, Fuel: catalogue.RoadObjects{Total: 1, Families: []string{"charge"}, Nearest: []catalogue.RoadObject{{ID: "1", Slug: &slug}}},
			Messages: []catalogue.RoadMessage{{Family: "roadworks_bayern", Total: 1}, {Family: "roadworks_bayern", EventType: &works, Total: 2}, {Family: "roadworks_bayern", EventType: &accident, Total: 1},
				{Family: "roadworks_bayern", EventType: &works, Total: 1}, {Family: "park", WorkKind: "roadworks", Total: 2}, {Family: "charge", WorkKind: "roadworks", Total: 1}}}
	}
	set()
	f.lasting = []catalogue.LastingRoad{{Slug: "by/l249"}}
	road := catalogue.RoadPage{Key: "L249", Land: "09"}
	sources := []string{"bast_lcl", "bkg_gvisys", "charge", "park", "park_consumer", "roadworks_bayern"}
	a, err := s.RoadFacts(ctx, key("consumer", []access.Scope{"roads", "energy", "parking", access.ScopeSite}, sources...), road)
	if err != nil || a.Road != road || a.Permanent == nil || !*a.Permanent || !a.Meta.Partial || a.Facts.Fuel.Nearest[0].Slug != &slug {
		t.Fatalf("%v %+v", err, a)
	}
	if !slices.Equal(f.factsOf, sources) || !slices.Equal(names(a.Meta.Families), []string{"bast_lcl", "bkg_gvisys", "charge", "park", "roadworks_bayern"}) {
		t.Errorf("read of %v, credited %v", f.factsOf, names(a.Meta.Families))
	}
	if want := []features.RoadMessageKind{{Kind: "roadworks", Total: 6, Families: []string{"charge", "park", "roadworks_bayern"}}, {Kind: "accident", Total: 1, Families: []string{"roadworks_bayern"}}, {Kind: "other", Total: 1, Families: []string{"roadworks_bayern"}}}; !reflect.DeepEqual(a.Kinds, want) {
		t.Errorf("kinds %v, want %v", a.Kinds, want)
	}
	a, err = s.RoadFacts(ctx, key("consumer", []access.Scope{"roads"}, sources...), catalogue.RoadPage{Key: "L249", Land: "01"})
	if !errors.Is(err, access.ErrForbiddenItem) && err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.factsOf, []string{"bast_lcl", "bkg_gvisys"}) {
		t.Errorf("without the domains read of %v", f.factsOf)
	}
	if a.Permanent == nil || *a.Permanent || a.Meta.Partial || a.Facts.Fuel.Nearest[0].Slug != nil {
		t.Errorf("without the domains and the site: %+v", a)
	}
	f.lastingErr = catalogue.ErrNotComputed
	if a, err := s.RoadFacts(ctx, key("consumer", []access.Scope{"roads"}, sources...), road); err != nil || a.Permanent != nil {
		t.Errorf("not computed: %v %v", err, a.Permanent)
	}
	// A list only some keys may read decides nothing, for no key.
	reg := slices.Clone(lastingRegister)
	for i := range reg {
		if reg[i].Family == "bast_lcl" {
			reg[i].UseClasses = []access.UseClass{"consumer"}
		}
	}
	var log bytes.Buffer
	s, f = lastingService(reg)
	s.WithLogger(slog.New(slog.NewTextHandler(&log, nil)))
	set()
	if a, err := s.RoadFacts(ctx, key("consumer", []access.Scope{"roads"}, sources...), road); err != nil || a.Permanent != nil || f.decidedBy != nil {
		t.Errorf("no source may decide: %v %v %v", err, a.Permanent, f.decidedBy)
	}
	if !strings.Contains(log.String(), "level=ERROR") || !strings.Contains(log.String(), "kind=lasting_roads_undecided") {
		t.Errorf("no source may decide, and the log says %q", log.String())
	}
}

// A key without the list or the gazetteer, a road the list does not hold
// and a failed read are refused.
func TestRoadFactsRefusals(t *testing.T) {
	ctx, road, boom := context.Background(), catalogue.RoadPage{Key: "B1"}, errors.New("boom")
	k := key("consumer", []access.Scope{"roads"}, "bast_lcl", "bkg_gvisys")
	for _, c := range []struct {
		name string
		key  access.Record
		set  func(f *pagesFake)
		want error
	}{
		{"no list", key("consumer", []access.Scope{"roads"}, "bkg_gvisys"), func(*pagesFake) {}, access.ErrNonePermitted},
		{"no gazetteer", key("consumer", []access.Scope{"roads"}, "bast_lcl"), func(*pagesFake) {}, access.ErrNonePermitted},
		{"no such road", k, func(f *pagesFake) { f.noRoad, f.unheld = true, true }, roads.ErrUnknownRoad},
		{"no list loaded", k, func(f *pagesFake) { f.noRoad, f.unheld, f.unloaded = true, true, true }, features.ErrUnsure},
		{"a road without a fact", k, func(f *pagesFake) { f.noRoad = true }, nil},
		{"the read", k, func(f *pagesFake) { f.factsErr = boom }, boom},
		{"the lasting roads", k, func(f *pagesFake) { f.lastingErr = boom }, boom},
		{"the register", k, func(f *pagesFake) { f.regErr = boom }, boom},
	} {
		s, f := lastingService(lastingRegister)
		c.set(f)
		if _, err := s.RoadFacts(ctx, c.key, road); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
}
