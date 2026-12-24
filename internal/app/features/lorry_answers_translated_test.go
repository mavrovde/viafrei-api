package features_test

import (
	"context"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

// TestEveryLorryAnswerTranslatesItsTexts: the rules of a road, those around
// a place and those along a motorway.
func TestEveryLorryAnswerTranslatesItsTexts(t *testing.T) {
	before := answers.Use(answerseed.Set(answers.Registered{Source: "rd", MayTranslate: true}))
	t.Cleanup(func() { answers.Use(before) })
	ctx := features.WithMessageLanguage(context.Background(), "tr")
	days, sign := "Mo-Fr", []string{`zz:„Anlieger frei“`}
	at := func() time.Time { return now }
	l := &lorryRepo{fake: &fake{reg: []access.Terms{{Family: "rd", Domain: "roads", UseClasses: all, Version: "v1"}, {Family: "forbids", Domain: "roads", UseClasses: all, Version: "v1"}}}, rules: []roads.LorryRule{{ID: "1", Family: "rd", Days: &days, Exceptions: sign}},
		place: roads.PlaceLorryFacts{Networks: []roads.PlaceLorry{{Network: "city", Restrictions: []roads.PlaceLorryRestriction{{ID: 1, Family: "rd", Families: []string{"rd"}, Days: &days, Exceptions: sign}}}}}}
	s := features.New(features.Repositories{Register: l, Lorry: l, Translations: echoCache{}, TranslationFill: noFill{}}, features.Settings{Language: "en"}, at)
	k := key("commercial", []access.Scope{"roads"}, "rd", "forbids")
	said := func(what string, x roads.LorryTexts) {
		t.Helper()
		if x.DaysTranslation == nil || x.DaysTranslation.Text != "Pzt-Cum" || len(x.Signs) != 1 || x.Signs[0].Translation == nil {
			t.Errorf("%s: %+v", what, x)
		}
	}
	rules, err := s.LorryRules(ctx, k, roads.LorryQuery{Vehicle: "lorry"})
	if err != nil || len(rules.Rules) != 1 {
		t.Fatalf("%+v %v", rules, err)
	}
	said("the rules", rules.Rules[0].LorryTexts)
	place, err := s.PlaceLorry(ctx, k, geo.Point{Lat: 51, Lon: 7})
	if err != nil || len(place.Facts.Networks) != 1 {
		t.Fatalf("%+v %v", place, err)
	}
	said("around a place", place.Facts.Networks[0].Restrictions[0].LorryTexts)
	l.place.Networks[0].Restrictions = []roads.PlaceLorryRestriction{{ID: 1, Family: "rd", Families: []string{"rd", "forbids"}, Days: &days, Exceptions: sign}}
	if place, err = s.PlaceLorry(ctx, k, geo.Point{Lat: 51, Lon: 7}); err != nil || place.Facts.Networks[0].Restrictions[0].DaysTranslation != nil {
		t.Errorf("carried by one that forbids it: %+v %v", place.Facts.Networks[0].Restrictions[0], err)
	}
	const along = "lorry_sevas_nrw"
	for _, r := range answerseed.Registered() {
		if r.Source == along {
			r.MayTranslate = true
			answers.Use(answerseed.Set(r))
		}
	}
	lat, lon := 52.0, 7.03
	reg := roads.Register{Junctions: []roads.RegisterJunction{{Code: 11, Name: "Ahausen", Lat: 52, Lon: 7}, {Code: 12, Name: "Behausen", Lat: 52, Lon: 7.1}},
		Line: [][]roads.RegisterPoint{{{Code: 11, Lat: 52, Lon: 7, Junction: 0}, {Code: 12, Lat: 52, Lon: 7.1, Junction: 1}}}}
	row := roads.LorryAlongRow{Families: []string{along}, Kinds: []roads.LorryKindCount{{Kind: "ban", N: 1}}, ItemsTotal: 1,
		Items: []roads.LorryAlongItem{{ID: 1, Family: along, Kind: "ban", Days: &days, Exceptions: sign, Lat: &lat, Lon: &lon}}}
	r := &roadFake{fake: &fake{reg: []access.Terms{{Family: along, Domain: "roads", UseClasses: all, Version: "v1"}, {Family: roads.TMCRegisterFamily, Domain: "roads", UseClasses: all, Version: "v1"}}}, road: roads.Road{Ref: "A5"}}
	s = features.New(features.Repositories{Register: r, Roads: r, Motorways: &motorwaysFake{lorry: roads.LorryRead{Networks: []roads.LorryNetworkRead{{Row: &row}, {Err: errStore}}, Register: reg}}, Translations: echoCache{}, TranslationFill: noFill{}},
		features.Settings{Language: "en", AlongPartDeadline: time.Second}, at)
	way, err := s.MotorwayAlong(ctx, key("commercial", []access.Scope{"roads"}, along, roads.TMCRegisterFamily), "A5", features.AlongQuery{Needs: []string{roads.AlongLorry}})
	if err != nil || way.Lorry == nil || len(way.Lorry.Blocks) != 1 || len(way.Lorry.Blocks[0].Items) != 1 {
		t.Fatalf("%+v %+v %v", way, way.Lorry, err)
	}
	said("along a motorway", way.Lorry.Blocks[0].Items[0].LorryTexts)
}
