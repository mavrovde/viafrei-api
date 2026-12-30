package httpapi_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

func (f *fakeFeatures) MotorwayCharging(_ context.Context, key access.Record, road string, hf energy.HeldFilter) (features.MotorwayChargingAnswer, error) {
	f.record(func() { f.gotKey, f.gotCarRoad, f.gotHeld = key, road, hf })
	return f.mcharging, f.err
}

func TestMotorwayChargingListsEachSiteAtItsJunction(t *testing.T) {
	f := everyAnswer()
	no := "12"
	j := roads.Junction{ID: "58:1:100", Name: "Köln-Ost", Kind: "junction", Number: &no, Lat: 50.95, Lon: 7.05}
	kw := 300.0
	observed := fixedNow.Add(-time.Minute)
	last := fixedNow.Add(-48 * time.Hour)
	f.mcharging = features.MotorwayChargingAnswer{Road: "A3", Sites: []features.MotorwayChargingSite{
		{Judged: energy.Judged{Record: energy.PlaceRecord{Source: "src-alpha-energy", SiteID: "s1", Slug: sp("rastanlage-koeln"), Name: sp("Rastanlage"), City: sp("Köln"),
			Location: geo.Point{Lat: 50.951, Lon: 7.05}, DistanceM: 120.4, Points: []energy.PlacePoint{{PointKey: "p1", ConnectorTypes: []string{"type2"}}, {PointKey: "p2", ConnectorTypes: []string{"ccs"}}}},
			JudgedPoints: energy.JudgedPoints{States: []energy.Verdict{energy.VerdictAvailable, energy.VerdictOccupied}, StatusAsOf: &observed}, MaxPowerKw: &kw},
			AlsoFamilies: []string{"st"}, Junction: &j},
		{Judged: energy.Judged{Record: energy.PlaceRecord{Source: "src-alpha-energy", SiteID: "s2", Slug: sp("ended"), Location: geo.Point{Lat: 52, Lon: 7}}, Ended: true}, LastBodyAt: &last},
	}, Meta: features.Answer[struct{}]{Families: []provenance.Family{transitFamily}, At: fixedNow}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/motorways/a%203/charging", bearer)
	body := w.Body.String()
	if w.Code != http.StatusOK || f.gotCarRoad != "A3" {
		t.Fatalf("status %d asked %q: %s", w.Code, f.gotCarRoad, body)
	}
	for _, want := range []string{`"slug":"rastanlage-koeln"`, `"slug":null`, `"road":"A3"`, `"siteId":"s1"`, `"name":"Rastanlage"`, `"city":"Köln"`, `"distanceM":120`, `"points":2`, `"maxPowerKw":300`,
		`"free":1`, `"occupied":1`, `"alsoFamilies":["st"]`, `"junction":{"id":"58:1:100"`, `"junction":null`, `"points":null`, `"status":null`,
		`"plugs":["ccs2","type2"]`, `"plugs":[]`, `"sourceEnded":true`, `"lastPublishedAt":"` + last.UTC().Format(time.RFC3339) + `"`, `"alsoFamilies":[]`, `"lastPublishedAt":null`} {
		if !strings.Contains(body, want) {
			t.Errorf("answer lacks %s: %s", want, body)
		}
	}
	f.mcharging = features.MotorwayChargingAnswer{Road: "A3", Sites: []features.MotorwayChargingSite{}}
	if body = do(t, h, http.MethodGet, "/v1/motorways/A3/charging", bearer).Body.String(); !strings.Contains(body, `"sites":[]`) {
		t.Errorf("none: %s", body)
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/motorways/A3/charging", bearer), 404, "feature-disabled")
	f.err = roads.ErrUnknownRoad
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A999/charging", bearer), 404, "not-found")
	f.err = access.ErrNonePermitted
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A3/charging", bearer), 403, "source-not-permitted")
}

func TestMotorwayChargingTakesThePagesChargingFilter(t *testing.T) {
	f := everyAnswer()
	f.mcharging = features.MotorwayChargingAnswer{Road: "A3", Sites: []features.MotorwayChargingSite{}}
	h := featureHandler(t, config.Defaults(), f, nil)
	if w := do(t, h, http.MethodGet, "/v1/motorways/A3/charging", bearer); w.Code != http.StatusOK || f.gotHeld.Asked() {
		t.Fatalf("none: %d %+v", w.Code, f.gotHeld)
	}
	w := do(t, h, http.MethodGet, "/v1/motorways/A3/charging?operator=IONITY+GmbH&power_bands=hpc,fast&connector=ccs2,mcs&only_available=true&conditions=open247,card", bearer)
	g := f.gotHeld
	if w.Code != http.StatusOK || f.gotCarRoad != "A3" || !slices.Equal(g.Operators, []string{"ionity"}) || !slices.Equal(g.Bands, []string{"hpc", "fast"}) ||
		!slices.Equal(g.Plugs, []string{"ccs2", "mcs"}) || !slices.Equal(g.Terms, []string{"open247", "card"}) || !g.FreeNow {
		t.Fatalf("%d %+v: %s", w.Code, g, w.Body.String())
	}
	if w = do(t, h, http.MethodGet, "/v1/motorways/A3/charging?operator=-", bearer); w.Code != http.StatusOK || !slices.Equal(f.gotHeld.Operators, []string{energy.NoOperatorKey}) {
		t.Fatalf("no operator: %d %+v", w.Code, f.gotHeld)
	}
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A3/charging?operator=GmbH", bearer), 400, "invalid-parameter")
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A3/charging?operator=", bearer), 400, "invalid-parameter")
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A3/charging?power_bands=dc", bearer), 400, "invalid-parameter")
}
