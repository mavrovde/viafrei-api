package httpapi_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

func (f *fakeFeatures) MotorwayFuel(_ context.Context, key access.Record, road string, q *roads.StretchQuery, window time.Duration) (features.MotorwayFuelAnswer, error) {
	f.record(func() { f.gotKey, f.gotCarRoad, f.gotStretch, f.gotWindow = key, road, q, window })
	return f.mwFuel, f.mwFuelErr
}

// fuelAlongAnswer holds a service-area station with a current and a dated
// price, a junction station with none, and two placed at no named point.
func fuelAlongAnswer() features.MotorwayFuelAnswer {
	s := func(v string) *string { return &v }
	open, shut := true, false
	no := "12"
	at := fixedNow
	return features.MotorwayFuelAnswer{Road: "A3", Window: 30 * time.Minute,
		Along: roads.FuelAlong{Junctions: []roads.RegisterJunction{{Code: 100, Name: "Nord"}, {Code: 101, No: &no, Name: "Mitte"}},
			ServiceNames: map[int]string{200: "Rasthof Muster"}},
		Stations: []energy.MotorwayFuelStation{
			{MotorwayFuelRow: energy.MotorwayFuelRow{FuelStationPage: energy.FuelStationPage{
				FuelStation: energy.FuelStation{ID: "tk-1", Name: s("Muster Tank"), Brand: s("Musterbrand"), Location: geo.Point{Lat: 50.1, Lon: 8.6}, Family: "tankerkoenig", Slug: s("musterbrand-musterstadt"),
					Prices: []energy.FuelPrice{{Product: "diesel", Price: 1.659, ObservedAt: at.Add(-5 * time.Minute), Open: &open}, {Product: "e5", Price: 1.799, ObservedAt: at.Add(-2 * time.Hour), Open: &shut}}},
				Address: energy.Address{Street: s("Musterstraße"), City: s("Musterstadt")}}, Metres: 123.6, Ord: 3, Code: 200, Service: true},
				Closed: true, Current: true},
			{MotorwayFuelRow: energy.MotorwayFuelRow{FuelStationPage: energy.FuelStationPage{FuelStation: energy.FuelStation{ID: "tk-2", Family: "tankerkoenig"}}, Metres: 900, Ord: 5, Code: 101}},
			{MotorwayFuelRow: energy.MotorwayFuelRow{FuelStationPage: energy.FuelStationPage{FuelStation: energy.FuelStation{ID: "tk-3", Family: "tankerkoenig"}}, Ord: 7, Code: 201, Service: true}},
			{MotorwayFuelRow: energy.MotorwayFuelRow{FuelStationPage: energy.FuelStationPage{FuelStation: energy.FuelStation{ID: "tk-4", Family: "tankerkoenig"}}, Ord: 9, Code: 999}},
		},
		Meta: features.Answer[struct{}]{At: at}}
}

// The stations are listed in the read's order, each placed at its service
// area or junction, with its prices and whether one is current; private,
// no-store; the window is fuel.price_fresh.
func TestMotorwayFuelListsTheStationsAlongTheRoad(t *testing.T) {
	f := everyAnswer()
	f.mwFuel = fuelAlongAnswer()
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/motorways/a3/fuel-options", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if cc := w.Header().Get("Cache-Control"); cc != "private, no-store" {
		t.Errorf("Cache-Control %q", cc)
	}
	if f.gotCarRoad != "A3" || f.gotStretch != nil || f.gotWindow != 30*time.Minute {
		t.Errorf("asked %q %v %v", f.gotCarRoad, f.gotStretch, f.gotWindow)
	}
	data, _ := decode(t, w)["data"].(map[string]any)
	st, _ := data["stations"].([]any)
	if data["road"] != "A3" || data["windowSeconds"] != 1800.0 || len(st) != 4 {
		t.Fatalf("data %v", data)
	}
	a, _ := st[0].(map[string]any)
	addr, _ := a["address"].(map[string]any)
	prices, _ := a["prices"].([]any)
	if a["id"] != "tk-1" || a["slug"] != "musterbrand-musterstadt" || a["serviceArea"] != "Rasthof Muster" || a["junction"] != nil ||
		a["distanceM"] != 124.0 || a["reportedClosed"] != true || a["current"] != true || a["sourceFamily"] != "tankerkoenig" ||
		addr["street"] != "Musterstraße" || addr["place"] != "Musterstadt" || addr["number"] != nil || len(prices) != 2 {
		t.Fatalf("service station %v", a)
	}
	if p0, p1 := prices[0].(map[string]any), prices[1].(map[string]any); p0["fuel"] != "diesel" || p0["current"] != true || p1["current"] != false || p1["priceEur"] != 1.799 {
		t.Errorf("prices %v", prices)
	}
	b, _ := st[1].(map[string]any)
	j, _ := b["junction"].(map[string]any)
	if b["serviceArea"] != nil || j["id"] != "58:1:101" || j["number"] != "12" || j["name"] != "Mitte" || j["order"] != 2.0 || b["openingState"] != "unknown" {
		t.Errorf("junction station %v", b)
	}
	for _, v := range st[2:] {
		if c := v.(map[string]any); c["serviceArea"] != nil || c["junction"] != nil {
			t.Errorf("unplaced station %v", c)
		}
	}
}

// A stretch is passed on as asked; an unknown exit is a 400, a road the
// register lacks a 404, a key not the site's a 403, a malformed exit a 400.
func TestMotorwayFuelTakesAStretch(t *testing.T) {
	f := everyAnswer()
	f.mwFuel = features.MotorwayFuelAnswer{Road: "A3", Stations: []energy.MotorwayFuelStation{}, Meta: features.Answer[struct{}]{At: fixedNow}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/motorways/A3/fuel-options?from_exit=58:1:100&to_exit=58:1:101", bearer)
	if w.Code != http.StatusOK || f.gotStretch == nil || *f.gotStretch != (roads.StretchQuery{From: "58:1:100", To: "58:1:101"}) {
		t.Fatalf("%d %v", w.Code, f.gotStretch)
	}
	if st, _ := decode(t, w)["data"].(map[string]any)["stations"].([]any); st == nil || len(st) != 0 {
		t.Errorf("stations %v", st)
	}
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A3/fuel-options?to_exit=10", bearer), 400, "invalid-parameter")
	f.mwFuelErr = roads.ErrUnknownExit
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A3/fuel-options?to_exit=58:1:1", bearer), 400, "invalid-parameter")
	f.mwFuelErr = roads.ErrUnknownRoad
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A999/fuel-options", bearer), 404, "not-found")
	f.mwFuelErr = access.ErrNonePermitted
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A3/fuel-options", bearer), 403, "source-not-permitted")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/motorways/A3/fuel-options", bearer), 404, "feature-disabled")
}
