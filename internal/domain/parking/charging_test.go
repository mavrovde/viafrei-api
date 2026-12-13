package parking_test

import (
	"reflect"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
)

// Each row goes to its own site; a row of no asked site is left; a site no
// row names has none.
func TestChargingOfPlacesEachRowAtItsSite(t *testing.T) {
	name, kw := "Ladepark", 150.0
	rows := []parking.ChargingRow{
		{Site: 2, Name: &name, Family: "afir_a", At: geo.Point{Lat: 50.9, Lon: 6.9}, Metres: 110, MaxPowerKw: &kw},
		{Site: 0, Family: "afir_a"},
		{Site: 4, Family: "afir_a"},
	}
	got := parking.ChargingOf(rows, 3)
	want := []*parking.NearestCharging{nil, {Name: &name, Family: "afir_a", At: geo.Point{Lat: 50.9, Lon: 6.9}, Metres: 110, MaxPowerKw: &kw}, nil}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
}
