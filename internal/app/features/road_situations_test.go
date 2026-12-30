package features_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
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
	heldWorks        []string
	// works are the city roadworks on the road and counts what they sum up
	// to; worksOf and messagesOf the families they were asked of.
	works               []catalogue.RoadSituationRow
	counts              []catalogue.RoadMessage
	worksErr            error
	worksOf, messagesOf []string
}

func (f *pagesFake) RoadHeld(_ context.Context, p catalogue.RoadPage, _, works []string) (held, loaded bool, err error) {
	f.heldAsked, f.heldWorks = append(f.heldAsked, p), works
	return !f.unheld, !f.unloaded, f.heldErr
}

func (f *pagesFake) RoadSituations(_ context.Context, p catalogue.RoadPage, families []string, at time.Time, limit int) ([]catalogue.RoadSituationRow, error) {
	f.rsRoad, f.rsFeeds, f.rsAt, f.rsLimit = p, families, at, limit
	f.rsReads++
	return slices.Clone(f.rsRows), f.rsErr
}

func (f *pagesFake) RoadWorks(_ context.Context, _ catalogue.RoadPage, families, messages []string, _ time.Time) ([]catalogue.RoadSituationRow, error) {
	f.worksOf, f.messagesOf = families, messages
	return slices.Clone(f.works), f.worksErr
}

func (f *pagesFake) RoadWorkCounts(_ context.Context, _ catalogue.RoadPage, families []string) ([]catalogue.RoadMessage, error) {
	f.worksOf = families
	return f.counts, f.worksErr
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

// worksRegister is rsRegister with two sources of city roadworks, one of them
// for consumers alone.
var worksRegister = append(slices.Clone(rsRegister),
	access.Terms{Family: "land_works", Domain: "roads", UseClasses: all, Version: "v1", Rows: []string{access.RowsCityWorks}},
	access.Terms{Family: "town_works", Domain: "roads", UseClasses: []access.UseClass{"consumer"}, Version: "v1", Rows: []string{access.RowsCityWorks}})

// A city roadwork on the road is among its readings, by its own kind and with
// its own credit, in the order of the starts, also in a Land none of whose
// messages the road pages read; the bound holds for both together. One a
// listed message tells already is not listed again, and stays credited.
func TestRoadSituationsListTheCityRoadworks(t *testing.T) {
	ctx := context.Background()
	s, f := rsService(worksRegister)
	works, detail := "constructionWorks", "Leitungsarbeiten"
	at := func(h int) *time.Time { v := now.Add(time.Duration(h) * time.Hour); return &v }
	f.rsRows = []catalogue.RoadSituationRow{{Family: "traffic_bw", PublicationID: "m1", EventType: &works, InForce: true, Fresh: true, Start: at(-1)}, {Family: "traffic_bw", PublicationID: "m2", EventType: &works, Start: at(-9)}}
	f.works = []catalogue.RoadSituationRow{
		{Family: "land_works", PublicationID: "w1", WorkKind: "roadworks", DetailText: &detail, Closes: true, InForce: true, Fresh: true, Start: at(-3)},
		{Family: "town_works", PublicationID: "w2", WorkKind: "roadworks", InForce: true, Fresh: true, Start: at(-2), Twin: &catalogue.RoadTwin{Family: "traffic_bw", PublicationID: "m1"}},
	}
	k := key("consumer", []access.Scope{"roads"}, "traffic_bw", "roadworks_bayern", "bkg_gvisys", "land_works", "town_works")
	a, err := s.RoadSituations(ctx, k, catalogue.RoadPage{Key: "B10"}, 5)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, i := range a.Items {
		got = append(got, i.PublicationID+" "+i.Kind)
	}
	if !slices.Equal(got, []string{"m1 roadworks", "w1 roadworks", "m2 roadworks"}) || a.More || a.Meta.Partial {
		t.Errorf("items %v more %v partial %v", got, a.More, a.Meta.Partial)
	}
	if i := a.Items[1]; i.Group != catalogue.RoadGroupNow || !i.Closes || i.EventType != nil || *i.DetailText != detail {
		t.Errorf("the roadwork %+v", i)
	}
	if !slices.Equal(names(a.Meta.Families), []string{"land_works", "town_works", "traffic_bw"}) {
		t.Errorf("credits %v", names(a.Meta.Families))
	}
	if !slices.Equal(f.worksOf, []string{"land_works", "town_works"}) || !slices.Equal(f.messagesOf, []string{"roadworks_bayern", "traffic_bw"}) {
		t.Errorf("asked of %v beside %v", f.worksOf, f.messagesOf)
	}
	if a, err := s.RoadSituations(ctx, k, catalogue.RoadPage{Key: "B10"}, 2); err != nil || !a.More || len(a.Items) != 2 || a.Items[1].PublicationID != "w1" {
		t.Errorf("bound: %v %+v", err, a)
	}
	// Schleswig-Holstein: no message family of this register.
	f.rsReads, f.works = 0, f.works[:1]
	a, err = s.RoadSituations(ctx, key("commercial", []access.Scope{"roads"}, "traffic_bw", "bkg_gvisys", "land_works", "town_works"), catalogue.RoadPage{Key: "L246", Land: "01"}, 5)
	if err != nil || f.rsReads != 0 || len(a.Items) != 1 || !a.Meta.Partial || !slices.Equal(f.worksOf, []string{"land_works"}) {
		t.Errorf("a Land without messages: %v %+v, asked of %v", err, a, f.worksOf)
	}
	f.worksErr = errStore
	if _, err := s.RoadSituations(ctx, k, catalogue.RoadPage{Key: "B10"}, 5); !errors.Is(err, errStore) {
		t.Errorf("a failed read: %v", err)
	}
}

// The city roadworks are among what is stored on a road, by their own kind and
// credited; a road only they name exists without another read, and one nothing
// names is asked for among them too.
func TestRoadFactsCountTheCityRoadworks(t *testing.T) {
	ctx := context.Background()
	reg := append(slices.Clone(lastingRegister), worksRegister[len(rsRegister):]...)
	s, f := lastingService(reg)
	f.noRoad, f.counts = true, []catalogue.RoadMessage{{Family: "land_works", WorkKind: "roadworks", Total: 2, First: now, Last: now}}
	k := key("consumer", []access.Scope{"roads"}, "bast_lcl", "bkg_gvisys", "land_works", "town_works")
	road := catalogue.RoadPage{Key: "L246", Land: "01"}
	a, err := s.RoadFacts(ctx, k, road)
	if err != nil || !reflect.DeepEqual(a.Kinds, []features.RoadMessageKind{{Kind: "roadworks", Total: 2, Families: []string{"land_works"}}}) || len(a.Facts.Messages) != 1 || len(f.heldAsked) != 0 {
		t.Fatalf("%v %+v, asked %v", err, a, f.heldAsked)
	}
	if !slices.Equal(names(a.Meta.Families), []string{"bast_lcl", "bkg_gvisys", "land_works"}) || !slices.Equal(f.worksOf, []string{"land_works", "town_works"}) {
		t.Errorf("credits %v, asked of %v", names(a.Meta.Families), f.worksOf)
	}
	f.counts, f.unheld = nil, true
	if _, err := s.RoadFacts(ctx, k, road); !errors.Is(err, roads.ErrUnknownRoad) || !slices.Equal(f.heldWorks, []string{"land_works", "town_works"}) {
		t.Errorf("nothing names it: %v, asked of %v", err, f.heldWorks)
	}
	f.worksErr = errStore
	if _, err := s.RoadFacts(ctx, k, road); !errors.Is(err, errStore) {
		t.Errorf("a failed read: %v", err)
	}
}
