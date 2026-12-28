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

// roadSituationsRead is the road page read of pagesFake: what it returns
// and what it was asked.
type roadSituationsRead struct {
	rsRows  []catalogue.RoadSituationRow
	rsErr   error
	rsFeeds []string
	rsLimit int
	rsAt    time.Time
	rsRoad  catalogue.RoadPage
	rsReads int
	// heldErr, unheld and unloaded are what RoadHeld says of a road.
	heldErr          error
	unheld, unloaded bool
	heldAsked        []catalogue.RoadPage
}

func (f *pagesFake) RoadHeld(_ context.Context, p catalogue.RoadPage, _ []string) (held, loaded bool, err error) {
	f.heldAsked = append(f.heldAsked, p)
	return !f.unheld, !f.unloaded, f.heldErr
}

func (f *pagesFake) RoadSituations(_ context.Context, p catalogue.RoadPage, families []string, at time.Time, limit int) ([]catalogue.RoadSituationRow, error) {
	f.rsRoad, f.rsFeeds, f.rsAt, f.rsLimit = p, families, at, limit
	f.rsReads++
	return slices.Clone(f.rsRows), f.rsErr
}

func rsService(reg []access.Terms) (*features.Service, *pagesFake) {
	f := &pagesFake{fake: &fake{reg: reg}}
	return features.New(features.Repositories{Register: f, Pages: f}, features.Settings{Language: "de"}, func() time.Time { return now }), f
}

var rsRegister = []access.Terms{
	{Family: "traffic_bw", Domain: "roads", UseClasses: all, Version: "v1"},
	{Family: "roadworks_bayern", Domain: "roads", UseClasses: all, Version: "v1"},
	{Family: "autobahn", Domain: "roads", UseClasses: all, Version: "v1"},
	{Family: "bkg_gvisys", Domain: "places", UseClasses: all, Version: "v1"},
}

// The readings of a federal road are read from every road page family the
// key may read, at the service's now; the read's extra row says more; a
// row's kind is its type's, its group the road page's; the Gemeinde named
// is credited with the families of the rows listed.
func TestRoadSituationsReadTheRoadPageFamilies(t *testing.T) {
	s, f := rsService(rsRegister)
	works, acc := "constructionWorks", "accident"
	ags, name := "08111000", "Stuttgart"
	coded := "roadClosed bis Montag"
	ended := now.Add(-time.Hour)
	f.rsRows = []catalogue.RoadSituationRow{
		{Family: "traffic_bw", PublicationID: "p1", EventType: &works, PlaceText: &name, DetailText: &coded, InForce: true, Fresh: true, GemAGS: &ags, GemName: &name},
		{Family: "roadworks_bayern", PublicationID: "p2", EventType: &acc, Closes: true, EndedAt: &ended},
		{Family: "traffic_bw", PublicationID: "p3"},
	}
	k := key("consumer", []access.Scope{"roads"}, "traffic_bw", "roadworks_bayern", "autobahn", "bkg_gvisys")
	a, err := s.RoadSituations(context.Background(), k, catalogue.RoadPage{Key: "B10"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.rsFeeds, []string{"roadworks_bayern", "traffic_bw"}) || f.rsLimit != 2 || !f.rsAt.Equal(now) || f.rsRoad.Key != "B10" {
		t.Errorf("asked %v %d %v %v", f.rsFeeds, f.rsLimit, f.rsAt, f.rsRoad)
	}
	if !a.More || len(a.Items) != 2 || a.Road.Key != "B10" || !a.Meta.At.Equal(now) || a.Meta.Partial {
		t.Fatalf("answer %+v", a)
	}
	if i := a.Items[0]; i.Kind != "roadworks" || i.Group != catalogue.RoadGroupNow || i.Closes || *i.GemName != "Stuttgart" || i.PlaceText != &name || i.DetailText != nil {
		t.Errorf("first %+v", i)
	}
	if i := a.Items[1]; i.Kind != "accident" || i.Group != catalogue.RoadGroupEnded || !i.Closes {
		t.Errorf("second %+v", i)
	}
	var credited []string
	for _, c := range a.Meta.Families {
		credited = append(credited, c.Source.Family)
	}
	if !slices.Equal(credited, []string{"bkg_gvisys", "roadworks_bayern", "traffic_bw"}) {
		t.Errorf("credits %v", credited)
	}
}

// A Land's road is read from its Land's families alone; without the
// gazetteer no Gemeinde is named (and the answer is partial); a Land none
// of whose families the key may read reads nothing.
func TestRoadSituationsOfALandsRoad(t *testing.T) {
	s, f := rsService(rsRegister)
	ags, name := "08111000", "Stuttgart"
	f.rsRows = []catalogue.RoadSituationRow{{Family: "traffic_bw", PublicationID: "p1", GemAGS: &ags, GemName: &name}}
	k := key("consumer", []access.Scope{"roads"}, "traffic_bw", "roadworks_bayern")
	a, err := s.RoadSituations(context.Background(), k, catalogue.RoadPage{Key: "L1100", Land: "08"}, 40)
	if err != nil || !slices.Equal(f.rsFeeds, []string{"traffic_bw"}) || a.More || len(a.Items) != 1 || a.Items[0].GemAGS != nil ||
		a.Items[0].Kind != "other" || !a.Meta.Partial || len(a.Meta.Families) != 1 {
		t.Fatalf("%v %v %+v", err, f.rsFeeds, a)
	}
	f.rsReads = 0
	k = key("consumer", []access.Scope{"roads"}, "traffic_bw", "bkg_gvisys")
	if a, err := s.RoadSituations(context.Background(), k, catalogue.RoadPage{Key: "L100", Land: "09"}, 40); err != nil || f.rsReads != 0 ||
		a.Items == nil || len(a.Items) != 0 || len(a.Meta.Families) != 0 {
		t.Errorf("no family: %v %+v", err, a)
	}
}

// A key that may read none of the families, a failed register and a
// failed read are refused.
func TestRoadSituationsRefusals(t *testing.T) {
	s, f := rsService(rsRegister)
	ctx := context.Background()
	if _, err := s.RoadSituations(ctx, key("consumer", []access.Scope{"roads"}, "autobahn"), catalogue.RoadPage{Key: "B10"}, 40); !errors.Is(err, access.ErrNonePermitted) {
		t.Errorf("none permitted: %v", err)
	}
	boom := errors.New("boom")
	f.rsErr = boom
	k := key("consumer", []access.Scope{"roads"}, "traffic_bw")
	if _, err := s.RoadSituations(ctx, k, catalogue.RoadPage{Key: "B10"}, 40); !errors.Is(err, boom) {
		t.Errorf("read: %v", err)
	}
	f.rsErr, f.regErr = nil, boom
	if _, err := s.RoadSituations(ctx, k, catalogue.RoadPage{Key: "B10"}, 40); !errors.Is(err, boom) {
		t.Errorf("register: %v", err)
	}
}
