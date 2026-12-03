package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

func (f *statesFake) LandTowns(_ context.Context, land string, capitals, fams []string, reach float64, _ time.Time) (places.LandTownsRead, error) {
	f.gotLand, f.gotFams, f.gotCapitals, f.gotReach = land, fams, capitals, reach
	f.townReads++
	// A fresh copy each call: the answer clears the counts it may not state.
	r := f.towns
	r.Towns = slices.Clone(f.towns.Towns)
	return r, f.err
}

var landRegister = []access.Terms{
	{Family: places.KreisFamily, Domain: "places", UseClasses: all, Version: "v1"},
	{Family: places.AreaFamily, Domain: "places", UseClasses: all, Version: "v1"},
	{Family: roads.MotorwayFamily, Domain: "roads", UseClasses: all, Version: "v1"},
}

func TestALandsFactsNameItsTownsWithTheOperatorsSituations(t *testing.T) {
	fresh := now.Add(-time.Minute)
	slug := "duesseldorf"
	f := &statesFake{towns: places.LandTownsRead{
		Towns:    []places.LandTown{{ID: "1", AGS: "05315000", Name: "Köln", Counts: &places.TownCounts{Closures: 1}}, {ID: "2", AGS: "05111000", Name: "Düsseldorf", Counts: &places.TownCounts{}}},
		Capitals: map[string]places.LandCapital{"05111000": {Capital: places.Capital{AGS: "05111000"}, ID: "2", Slug: &slug}},
		Operator: &ampel.Confirmation{At: &fresh},
		Extent:   &places.LandExtent{Lat0: 50.3, Lon0: 5.9, Lat1: 52.5, Lon1: 9.4},
	}}
	s := statesService(f, "places")
	f.reg = landRegister
	ctx := context.Background()
	full := key("commercial", []access.Scope{"places", "roads"}, places.KreisFamily, places.AreaFamily, roads.MotorwayFamily)
	a, err := s.StateFacts(ctx, full, "05")
	if err != nil || f.gotLand != "05" || !slices.Equal(f.gotCapitals, []string{"05111000"}) || f.gotReach != features.LandTownReachM ||
		!slices.Equal(f.gotFams, []string{roads.MotorwayFamily}) {
		t.Fatalf("asked %+v: %v", f, err)
	}
	if a.State != "05" || a.AreaKm2 == nil || *a.AreaKm2 != 34112.65 || !slices.Equal(a.Neighbours, []string{"03", "06", "07"}) || a.Meta.Partial || !a.Meta.At.Equal(now) {
		t.Fatalf("answer %+v", a)
	}
	if a.Extent == nil || *a.Extent != *f.towns.Extent {
		t.Fatalf("extent %+v", a.Extent)
	}
	if len(a.Capitals) != 1 || a.Capitals[0].Name != "Düsseldorf" || a.Capitals[0].ID != "2" || *a.Capitals[0].Slug != slug {
		t.Fatalf("capitals %+v", a.Capitals)
	}
	if len(a.Towns) != 2 || a.Towns[0].Counts == nil || a.Towns[0].Counts.Lamp() != ampel.LampRed || a.Towns[1].Counts == nil || a.Situations != features.TownSituationsRead {
		t.Fatalf("towns %+v", a.Towns)
	}
	if !slices.Equal(names(a.Meta.Families), []string{roads.MotorwayFamily, places.KreisFamily, places.AreaFamily}) {
		t.Fatalf("families %v", names(a.Meta.Families))
	}
	// Bremen's two capitals, the one the gazetteer holds not without id.
	if a, err = s.StateFacts(ctx, full, "04"); err != nil || len(a.Capitals) != 2 || a.Capitals[1].Name != "Bremerhaven" || a.Capitals[1].AGS != "04012000" ||
		a.Capitals[1].ID != "" || !slices.Equal(f.gotCapitals, []string{"04011000", "04012000"}) {
		t.Fatalf("Bremen %+v %v", a.Capitals, err)
	}
	// A stale sweep, or none: the towns' situations are not read, nor credited.
	for name, c := range map[string]*ampel.Confirmation{"stale": {At: new(now.Add(-time.Hour))}, "none": nil} {
		f.towns.Operator = c
		if a, err = s.StateFacts(ctx, full, "05"); err != nil || a.Towns[0].Counts != nil || a.Towns[1].Counts != nil || a.Meta.Partial || a.Situations != features.TownSituationsNotFresh ||
			slices.Contains(names(a.Meta.Families), roads.MotorwayFamily) {
			t.Fatalf("%s: %+v %v", name, a, err)
		}
	}
	// No town listed: nothing withheld, though no sight was read.
	towns := f.towns.Towns
	f.towns.Towns = nil
	if a, err = s.StateFacts(ctx, full, "05"); err != nil || a.Situations != features.TownSituationsRead || a.Meta.Partial {
		t.Fatalf("no town: %+v %v", a, err)
	}
	// No town listed and a key that may not read the situations: not permitted.
	if a, err = s.StateFacts(ctx, key("commercial", []access.Scope{"places"}, places.KreisFamily, places.AreaFamily), "05"); err != nil ||
		a.Situations != features.TownSituationsNotPermitted || !a.Meta.Partial {
		t.Fatalf("no town, no operator: %+v %v", a, err)
	}
	f.towns.Towns, f.towns.Operator = towns, &ampel.Confirmation{At: &fresh}
	// A key without the operator's family reads none of it, and says so.
	if a, err = s.StateFacts(ctx, key("commercial", []access.Scope{"places"}, places.KreisFamily, places.AreaFamily), "05"); err != nil ||
		len(f.gotFams) != 0 || !a.Meta.Partial || a.AreaKm2 == nil || a.Situations != features.TownSituationsNotPermitted || a.Towns[0].Counts != nil {
		t.Fatalf("no operator: %+v %v", a.Meta, err)
	}
	// A key without the areas: no area, partial, not credited.
	if a, err = s.StateFacts(ctx, key("commercial", []access.Scope{"places", "roads"}, places.KreisFamily, roads.MotorwayFamily), "05"); err != nil ||
		a.AreaKm2 != nil || !a.Meta.Partial || slices.Contains(names(a.Meta.Families), places.AreaFamily) {
		t.Fatalf("no area: %+v %v", a, err)
	}
	// Without the gazetteer nothing is read.
	f.townReads = 0
	if _, err = s.StateFacts(ctx, key("commercial", []access.Scope{"places", "roads"}, places.AreaFamily, roads.MotorwayFamily), "05"); !errors.Is(err, access.ErrNonePermitted) || f.townReads != 0 {
		t.Fatalf("no gazetteer: %v, %d reads", err, f.townReads)
	}
	if _, err = s.StateFacts(ctx, full, "17"); !errors.Is(err, features.ErrUnknownLand) || f.townReads != 0 {
		t.Fatalf("17: %v", err)
	}
	f.err = errStore
	if _, err = s.StateFacts(ctx, full, "05"); !errors.Is(err, errStore) {
		t.Fatalf("store: %v", err)
	}
	f.err, f.provErr = nil, errStore
	if _, err = s.StateFacts(ctx, full, "05"); !errors.Is(err, errStore) {
		t.Fatalf("provenance: %v", err)
	}
	f.provErr, f.regErr = nil, errStore
	if _, err = s.StateFacts(ctx, full, "05"); !errors.Is(err, errStore) {
		t.Fatalf("register: %v", err)
	}
}
