package httpapi_test

import (
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// A site and a place name every other source that states something of them,
// each once: a client credits an item by its families, and a status or a bay
// may be another source's than the site's.
func TestAChargingItemNamesTheSourcesOfItsStatusAndItsBays(t *testing.T) {
	f := everyAnswer()
	own := f.charging.Items[0].Family
	report := func(id, family string, state energy.State) energy.ChargePoint {
		return energy.ChargePoint{ID: id, Availability: &energy.Availability{State: state, ObservedAt: fixedNow.Add(-time.Minute), Family: family}}
	}
	f.charging.Items[0].Points = []energy.ChargePoint{report("a", "st", energy.StateAvailable), report("b", "st", energy.StateOccupied),
		report("c", own, energy.StateAvailable), report("d", "says-nothing", energy.StateUnknown)}
	f.charging.Items[0].Bay = &energy.Bay{Sensors: 1, Families: []string{"bays"}}
	f.chargePlaces = placesAnswer()
	f.chargePlaces.Items[0].Members[0].StatusSources = []string{"st"}
	h := featureHandler(t, config.Defaults(), f, nil)
	also := func(query string, i int) any {
		data, _ := decode(t, do(t, h, http.MethodGet, "/v1/charging-options?at=52.52,13.405"+query, bearer))["data"].([]any)
		item, _ := data[i].(map[string]any)
		return item["alsoFamilies"]
	}
	if got := also("", 0); !reflect.DeepEqual(got, []any{"st", "bays"}) {
		t.Errorf("a site: %v", got)
	}
	if got := also("&group=place", 0); !reflect.DeepEqual(got, []any{"st", "src-lsr-energy"}) {
		t.Errorf("a place: %v", got)
	}
	// The last place's asked terms are another source's word: it is named.
	if got := also("&group=place", 2); !reflect.DeepEqual(got, []any{"src-lsr-energy"}) {
		t.Errorf("a place whose terms another source states: %v", got)
	}
	if got := also("&group=place", 1); !reflect.DeepEqual(got, []any{}) {
		t.Errorf("a place of one source: %v", got)
	}
}

// A car park's report names its own source, which may not be the site's.
func TestAnOccupancyReportNamesItsSource(t *testing.T) {
	f := everyAnswer()
	i := slices.IndexFunc(f.parking.Items, func(s parking.Site) bool { return s.Occupancy != nil })
	f.parking.Items[i].Occupancy.Family = "counts"
	data, _ := decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/parking-options?at=52.52,13.405", bearer))["data"].([]any)
	item, _ := data[i].(map[string]any)
	if occ, _ := item["occupancy"].(map[string]any); occ["sourceFamily"] != "counts" || item["sourceFamily"] == "counts" {
		t.Errorf("site %v, report %v", item["sourceFamily"], occ["sourceFamily"])
	}
}
