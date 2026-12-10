package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// mcService is a motorway charging service over f, its road A3 and the
// register of cpTerms with the junctions' register.
func mcService(f *cpFake) (*features.Service, *roadFake) {
	f.fake = &fake{}
	f.reg = append(slices.Clone(cpTerms), access.Terms{Family: features.CorridorFamily, Domain: "roads", UseClasses: all, Version: "v1"})
	r := &roadFake{road: roads.Road{Ref: "A3"}, fake: f.fake}
	return features.New(features.Repositories{Register: f, Roads: r, Charging: f, ChargingPlaces: f}, features.Settings{Language: "en"}, func() time.Time { return now }), r
}

func TestMotorwayChargingJudgesEachSiteAtItsJunction(t *testing.T) {
	f := &cpFake{}
	s, r := mcService(f)
	ctx := context.Background()
	observed := now.Add(-time.Minute)
	f.exits = []roads.Junction{{ID: "j1", Lat: 50.0, Lon: 8.0}, {ID: "j2", Lat: 50.1, Lon: 8.0}}
	f.recs = []energy.PlaceRecord{
		{Source: "op", SiteID: "far", Name: cpStr("Fern"), Location: geo.Point{Lat: 52.0, Lon: 8.0}},
		{Source: "op", SiteID: "b", Name: cpStr("Zapf"), Location: geo.Point{Lat: 50.1, Lon: 8.0}, AlsoFeeds: []string{"lsr", "op"},
			Points: []energy.PlacePoint{{PointKey: "p1", StatusSource: cpStr("st"), Status: cpStr("available"), ObservedAt: &observed}}},
		{Source: "lsr", SiteID: "a", Operator: cpStr("Ahorn"), Location: geo.Point{Lat: 50.1001, Lon: 8.0}},
		{Source: "op", SiteID: "c", Name: cpStr("Ulme"), Location: geo.Point{Lat: 50.0, Lon: 8.0}},
	}
	k := key("commercial", []access.Scope{"energy"}, "op", "lsr", "st", features.CorridorFamily)
	a, err := s.MotorwayCharging(ctx, k, "a3", energy.HeldFilter{})
	if err != nil || f.gotCorridor != "A3 1000 250" || !slices.Equal(f.gotFams, []string{"lsr", "op", "st"}) {
		t.Fatalf("asked %q %v: %v", f.gotCorridor, f.gotFams, err)
	}
	var got []string
	for _, v := range a.Sites {
		j := "-"
		if v.Junction != nil {
			j = v.Junction.ID
		}
		got = append(got, v.Record.SiteID+"@"+j)
	}
	// by junction, then name else operator; one placed at none last
	if want := []string{"c@j1", "a@j2", "b@j2", "far@-"}; a.Road != "A3" || !slices.Equal(got, want) {
		t.Fatalf("sites %v, want %v", got, want)
	}
	if b := a.Sites[2]; !slices.Equal(b.AlsoFamilies, []string{"lsr", "st"}) || energy.TallyOf(b.States).Available != 1 {
		t.Errorf("judged %+v", b)
	}
	if fams := famNames(a.Meta.Families); !slices.Equal(fams, []string{features.CorridorFamily, "lsr", "op", "st"}) || a.Meta.Partial {
		t.Errorf("families %v partial %v", fams, a.Meta.Partial)
	}
	// Without the junctions' register nothing is placed, and it is not credited.
	a, err = s.MotorwayCharging(ctx, key("commercial", []access.Scope{"energy"}, "op", "lsr", "st"), "A3", energy.HeldFilter{})
	if err != nil || a.Sites[0].Junction != nil || slices.Contains(famNames(a.Meta.Families), features.CorridorFamily) {
		t.Fatalf("no register: %+v %v", a, err)
	}
	// None read: none credited, no liveness read.
	f.recs, f.liveErr = nil, errStore
	if a, err = s.MotorwayCharging(ctx, k, "A3", energy.HeldFilter{}); err != nil || len(a.Sites) != 0 || a.Sites == nil || len(a.Meta.Families) != 0 {
		t.Fatalf("none: %+v %v", a, err)
	}
	f.recs = []energy.PlaceRecord{{Source: "op", SiteID: "x", Location: geo.Point{Lat: 50.0, Lon: 8.0}}}
	if _, err = s.MotorwayCharging(ctx, k, "A3", energy.HeldFilter{}); !errors.Is(err, errStore) {
		t.Fatalf("liveness: %v", err)
	}
	// A site of a family the key may not read is never answered; the
	// attributions failing fails it.
	f.liveErr = nil
	f.recs = []energy.PlaceRecord{{Source: "zz", SiteID: "x", Location: geo.Point{Lat: 50.0, Lon: 8.0}}}
	if _, err = s.MotorwayCharging(ctx, k, "A3", energy.HeldFilter{}); !errors.Is(err, access.ErrForbiddenItem) {
		t.Fatalf("forbidden: %v", err)
	}
	f.recs, f.provErr = []energy.PlaceRecord{{Source: "op", SiteID: "x", Location: geo.Point{Lat: 50.0, Lon: 8.0}}}, errStore
	if _, err = s.MotorwayCharging(ctx, k, "A3", energy.HeldFilter{}); !errors.Is(err, errStore) {
		t.Fatalf("provenance: %v", err)
	}
	f.provErr, f.corrErr = nil, errStore
	if _, err = s.MotorwayCharging(ctx, k, "A3", energy.HeldFilter{}); !errors.Is(err, errStore) {
		t.Fatalf("corridor: %v", err)
	}
	f.corrErr, f.regErr = nil, errStore
	if _, err = s.MotorwayCharging(ctx, k, "A3", energy.HeldFilter{}); !errors.Is(err, errStore) {
		t.Fatalf("charging register: %v", err)
	}
	f.regErr = nil
	if _, err = s.MotorwayCharging(ctx, key("commercial", []access.Scope{"energy"}, features.CorridorFamily), "A3", energy.HeldFilter{}); !errors.Is(err, access.ErrNonePermitted) {
		t.Fatalf("none permitted: %v", err)
	}
	f.fake.regErr = errStore
	if _, err = s.MotorwayCharging(ctx, k, "A3", energy.HeldFilter{}); !errors.Is(err, errStore) {
		t.Fatalf("register: %v", err)
	}
	f.fake.regErr, r.roadErr = nil, roads.ErrUnknownRoad
	if _, err = s.MotorwayCharging(ctx, k, "A999", energy.HeldFilter{}); !errors.Is(err, roads.ErrUnknownRoad) {
		t.Fatalf("unknown road: %v", err)
	}
}

// An ended source's site is judged against no window and says when its
// source last published.
func TestMotorwayChargingSaysWhenAnEndedSourceLastPublished(t *testing.T) {
	f := &cpFake{}
	s, _ := mcService(f)
	until := now.Add(24 * time.Hour)
	reg := cpReg
	reg.Sites = []energy.SiteSource{{Key: "op", Rank: 1, AnswersUntil: &until}}
	f.register = &reg
	last := now.Add(-48 * time.Hour)
	f.lastBodies = map[string]time.Time{"op": last}
	f.recs = []energy.PlaceRecord{{Source: "op", SiteID: "a", Location: geo.Point{Lat: 50.0, Lon: 8.0}}, {Source: "lsr", SiteID: "b", Location: geo.Point{Lat: 50.0, Lon: 8.0}}}
	k := key("commercial", []access.Scope{"energy"}, "op", "lsr", "st")
	a, err := s.MotorwayCharging(context.Background(), k, "A3", energy.HeldFilter{})
	if err != nil || len(a.Sites) != 2 || !slices.Equal(f.gotLast[0], []string{"op"}) {
		t.Fatalf("%+v %v %v", a, err, f.gotLast)
	}
	for _, v := range a.Sites {
		if (v.Record.Source == "op") != (v.LastBodyAt != nil && v.LastBodyAt.Equal(last) && v.Ended) {
			t.Errorf("site %s ended %v last %v", v.Record.SiteID, v.Ended, v.LastBodyAt)
		}
	}
	f.lastErr = errStore
	if _, err = s.MotorwayCharging(context.Background(), k, "A3", energy.HeldFilter{}); !errors.Is(err, errStore) {
		t.Fatalf("last bodies: %v", err)
	}
}

// The charging card answered from a kept read is as of that read.
func TestTheMotorwayChargingCardIsAsOfItsKeptRead(t *testing.T) {
	f := &cpFake{keptAt: now.Add(-3 * time.Minute)}
	s, _ := mcService(f)
	a, err := s.MotorwayCharging(context.Background(), key("commercial", []access.Scope{"energy"}, "op", "lsr", "st", features.CorridorFamily), "A3", energy.HeldFilter{})
	if err != nil || !a.Meta.At.Equal(f.keptAt) {
		t.Fatalf("as of %v, want %v (%v)", a.Meta.At, f.keptAt, err)
	}
}

// The motorway page's charging filter narrows the sites read: a value no
// site holds is not applied, a site kept by a point answers that point,
// free now keeps the sites with a free point among those kept, and a
// corridor with no live status lists every site.
func TestMotorwayChargingFiltersTheSitesItRead(t *testing.T) {
	f := &cpFake{}
	s, _ := mcService(f)
	observed := now.Add(-time.Minute)
	hpc, ac := 300.0, 11.0
	f.recs = []energy.PlaceRecord{
		{Source: "op", SiteID: "fast", Operator: cpStr("IONITY"), Location: geo.Point{Lat: 50.0, Lon: 8.0}, Points: []energy.PlacePoint{
			{PointKey: "f1", MaxPowerKw: &hpc, StatusSource: cpStr("st"), Status: cpStr("occupied"), ObservedAt: &observed},
			{PointKey: "f2", MaxPowerKw: &ac, StatusSource: cpStr("st"), Status: cpStr("available"), ObservedAt: &observed},
		}},
		{Source: "op", SiteID: "slow", Operator: cpStr("Aral"), Location: geo.Point{Lat: 50.0, Lon: 8.0}, Points: []energy.PlacePoint{
			{PointKey: "s1", MaxPowerKw: &ac, StatusSource: cpStr("st"), Status: cpStr("available"), ObservedAt: &observed},
		}},
		{Source: "lsr", SiteID: "quiet", Operator: cpStr("Aral"), Location: geo.Point{Lat: 50.0, Lon: 8.0}, Points: []energy.PlacePoint{{PointKey: "q1", MaxPowerKw: &hpc}}},
	}
	k := key("commercial", []access.Scope{"energy"}, "op", "lsr", "st")
	ids := func(hf energy.HeldFilter) ([]string, features.MotorwayChargingAnswer) {
		t.Helper()
		a, err := s.MotorwayCharging(context.Background(), k, "A3", hf)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, v := range a.Sites {
			out = append(out, v.Record.SiteID)
		}
		slices.Sort(out)
		return out, a
	}
	if got, a := ids(energy.HeldFilter{Bands: []string{"hpc"}}); !slices.Equal(got, []string{"fast", "quiet"}) || len(a.Sites[0].Record.Points) != 1 {
		t.Fatalf("hpc: %v", got)
	}
	// "free now" over the points kept: the fast site is free only on its 11 kW point
	if got, a := ids(energy.HeldFilter{Bands: []string{"hpc"}, FreeNow: true}); len(got) != 0 || len(a.Meta.Families) != 0 {
		t.Fatalf("hpc free: %v %v", got, a.Meta.Families)
	}
	if got, _ := ids(energy.HeldFilter{FreeNow: true}); !slices.Equal(got, []string{"fast", "slow"}) {
		t.Fatalf("free: %v", got)
	}
	// a brand no site has is not applied
	if got, _ := ids(energy.HeldFilter{Operators: []string{"tesla"}}); len(got) != 3 {
		t.Fatalf("tesla: %v", got)
	}
	if got, a := ids(energy.HeldFilter{Operators: []string{"aral"}, Bands: []string{"ac"}}); !slices.Equal(got, []string{"slow"}) ||
		!slices.Equal(famNames(a.Meta.Families), []string{"op", "st"}) {
		t.Fatalf("aral ac: %v %v", got, famNames(a.Meta.Families))
	}
	// no site with a live status: free now lists every site
	f.recs = f.recs[2:]
	if got, _ := ids(energy.HeldFilter{FreeNow: true}); !slices.Equal(got, []string{"quiet"}) {
		t.Fatalf("no live status: %v", got)
	}
}
