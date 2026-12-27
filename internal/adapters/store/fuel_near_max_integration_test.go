//go:build integration

package store_test

import (
	"fmt"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// A search around a position reads the nearest stations, as many as
// fuel.near_max says, however many the circle holds.
func TestAFuelSearchReadsAsManyStationsAsTheSettingSays(t *testing.T) {
	_, cp := private(t, `insert into public.fuel_stations (id, name, geom, source, source_feed)
		select ('99800000-0000-4000-8000-' || lpad(i::text, 12, '0'))::uuid, 'Tank ' || i, st_setsrid(st_makepoint(-19.5, 74.5 + i * 0.0001), 4326)::geography, 'tankerkoenig', 'tankerkoenig'
		  from generate_series(1, 60) i`)
	q := energy.FuelQuery{At: geo.Point{Lat: 74.5, Lon: -19.5}, RadiusM: 5000}
	for setting, want := range map[string]int{"50": 50, "55": 55, "200": 60} {
		got, err := storeWith(t, cp.ReaderURL, "VFAPI_FUEL_NEAR_MAX="+setting).FuelNear(access.WithAudience(bounded(t), access.AudienceOwn), q, []string{"tankerkoenig"})
		if err != nil || len(got) != want || *got[want-1].Name != fmt.Sprintf("Tank %d", want) {
			t.Errorf("near_max %s: %d stations, want the nearest %d (%v)", setting, len(got), want, err)
		}
	}
}
