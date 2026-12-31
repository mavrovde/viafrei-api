package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

func (f *fakeFeatures) CarParksAlong(_ context.Context, key access.Record, road string) (features.CarParksAlongAnswer, error) {
	f.record(func() { f.gotKey, f.gotCarRoad = key, road })
	return f.carParks, f.err
}

func (f *fakeFeatures) CarParkPage(_ context.Context, list []roads.PlacedCarPark, from, to int) ([]roads.PlacedCarPark, error) {
	return list[from:to], f.pageErr
}

func TestMotorwayCarParksListEachAtItsJunction(t *testing.T) {
	f := everyAnswer()
	no := "12"
	j := roads.Junction{ID: "58:1:100", Name: "Köln-Ost", Kind: "junction", Number: &no, Lat: 50.95, Lon: 7.05}
	f.carParks = features.CarParksAlongAnswer{Road: "A3", Junctions: true,
		CarParks: []roads.PlacedCarPark{{JunctionCarPark: roads.JunctionCarPark{ID: "node/7", Name: sp("P+R Ost"), Street: sp("Ring"), At: geo.Point{Lat: 50.951, Lon: 7.05}, Metres: 120, ExtractDate: sp("2026-03-01"),
			Rule: parking.Rule{Vehicles: []string{"lorry"}, StatedBy: []string{"name"}}}, Exit: j}},
		NotListed: 4,
		Meta:      features.Answer[struct{}]{Families: []provenance.Family{transitFamily}, At: fixedNow}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/motorways/a%203/car-parks", bearer)
	body := w.Body.String()
	if w.Code != http.StatusOK || f.gotCarRoad != "A3" {
		t.Fatalf("status %d asked %q: %s", w.Code, f.gotCarRoad, body)
	}
	for _, want := range []string{`"road":"A3"`, `"id":"node/7"`, `"name":"P+R Ost"`, `"street":"Ring"`, `"houseNumber":null`, `"distanceM":120`, `"extractDate":"2026-03-01"`, `"junction":{"id":"58:1:100"`,
		`"whoMayPark":null,"forVehicles":["lorry"],"ruleStatedBy":["name"]`, `"notListed":4`} {
		if !strings.Contains(body, want) {
			t.Errorf("answer lacks %s: %s", want, body)
		}
	}
	// Without the junctions' register no junction is named.
	f.carParks.Junctions = false
	if body = do(t, h, http.MethodGet, "/v1/motorways/A3/car-parks", bearer).Body.String(); !strings.Contains(body, `"junction":null`) {
		t.Errorf("no register: %s", body)
	}
	f.carParks = features.CarParksAlongAnswer{Road: "A3"}
	if body = do(t, h, http.MethodGet, "/v1/motorways/A3/car-parks", bearer).Body.String(); !strings.Contains(body, `"carParks":[]`) {
		t.Errorf("none: %s", body)
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/motorways/A3/car-parks", bearer), 404, "feature-disabled")
	f.err = roads.ErrUnknownRoad
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A999/car-parks", bearer), 404, "not-found")
	f.err = access.ErrNonePermitted
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A3/car-parks", bearer), 403, "source-not-permitted")
}
