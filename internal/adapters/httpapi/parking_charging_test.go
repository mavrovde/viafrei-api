package httpapi_test

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// With include=nearest_charging the search asks each site's nearest
// charging site within the configured radius, and a site with one names
// it; a site with none, and every site of a search that did not ask, has
// no member.
func TestParkingOptionsNameTheNearestCharging(t *testing.T) {
	req.Covers(t, "FR-PARK-002")
	f := everyAnswer()
	name, op, kw := "Ladepark", "RheinEnergie", 150.0
	f.parking.Around = &parking.Around{Charging: []*parking.NearestCharging{{Name: &name, Operator: &op, Family: "src-alpha-parking", At: geo.Point{Lat: 50.94, Lon: 6.96}, Metres: 110, MaxPowerKw: &kw}, nil}}
	cfg := config.Defaults()
	cfg.Charging.ParkingNearestM = 300
	w := do(t, featureHandler(t, cfg, f, nil), http.MethodGet, "/v1/parking-options?at=52.52,13.405&include=nearest_charging", bearer)
	if w.Code != http.StatusOK || !f.gotPark.NearestCharging || f.gotPark.ChargingRadiusM != 300 {
		t.Fatalf("%d asked %+v: %s", w.Code, f.gotPark, w.Body)
	}
	data, _ := decode(t, w)["data"].([]any)
	first, _ := data[0].(map[string]any)
	second, _ := data[1].(map[string]any)
	c, _ := first["nearestCharging"].(map[string]any)
	if c["name"] != name || c["operator"] != op || c["maxPowerKw"] != kw || c["distanceM"] != 110.0 || c["sourceFamily"] != "src-alpha-parking" ||
		!reflect.DeepEqual(c["location"], map[string]any{"lat": 50.94, "lon": 6.96}) {
		t.Errorf("nearest %v", first["nearestCharging"])
	}
	if _, ok := second["nearestCharging"]; ok {
		t.Errorf("a site with none: %v", second)
	}
	f = everyAnswer()
	w = do(t, featureHandler(t, cfg, f, nil), http.MethodGet, "/v1/parking-options?at=52.52,13.405", bearer)
	data, _ = decode(t, w)["data"].([]any)
	first, _ = data[0].(map[string]any)
	if _, ok := first["nearestCharging"]; ok || f.gotPark.NearestCharging {
		t.Errorf("not asked: %v", first)
	}
}
