package httpapi_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

func TestListMotorwaysStatesARoadsJunctionsInNumberOrder(t *testing.T) {
	no, state, km, at, order := "12", "BY", 778.0, 412.3, 7
	f := &fakeFeatures{motorways: features.MotorwaysAnswer{Motorways: []roads.Motorway{{
		Road: "A3", Name: "A3", LengthKm: &km, States: []string{"BY"}, Junctions: 1, Family: "autobahn", Lamp: roads.Lamp("amber"),
		Exits: []roads.Junction{{ID: "j-1", Number: &no, Name: "Regensburg", Kind: "junction", State: &state, Lat: 49.0, Lon: 12.1, Km: &at, Order: &order}},
	}}}}
	body := decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/motorways?road=A3", bearer))
	rows, _ := body["data"].([]any)
	if len(rows) != 1 {
		t.Fatalf("rows %v", body)
	}
	row, _ := rows[0].(map[string]any)
	exits, _ := row["exits"].([]any)
	if row["lamp"] != "amber" || len(exits) != 1 || exits[0].(map[string]any)["number"] != "12" || exits[0].(map[string]any)["km"] != 412.3 ||
		exits[0].(map[string]any)["order"] != 7.0 {
		t.Errorf("row %v", row)
	}
	if f.gotCat.Road != "A3" || f.gotCat.Limit != 200 || f.gotCat.WithExits {
		t.Errorf("query %+v", f.gotCat)
	}
}

func TestListMotorwaysWithExitsAsksEveryRoadsJunctions(t *testing.T) {
	no := "1"
	f := &fakeFeatures{motorways: features.MotorwaysAnswer{Motorways: []roads.Motorway{
		{Road: "A1", Name: "A1", States: []string{}, Family: "autobahn", Lamp: roads.Lamp("green"),
			Exits: []roads.Junction{{ID: "j-1", Number: &no, Name: "Heiligenhafen-Ost", Kind: "junction", Lat: 54.3, Lon: 11.0}}},
		{Road: "A2", Name: "A2", States: []string{}, Family: "autobahn", Lamp: roads.Lamp("green"),
			Exits: []roads.Junction{{ID: "j-2", Name: "Oberhausen", Kind: "interchange", Lat: 51.5, Lon: 6.9}}},
	}}}
	body := decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/motorways?with_exits=true", bearer))
	rows, _ := body["data"].([]any)
	if len(rows) != 2 || !f.gotCat.WithExits || f.gotCat.Road != "" {
		t.Fatalf("rows %v, query %+v", body, f.gotCat)
	}
	for i, name := range []string{"Heiligenhafen-Ost", "Oberhausen"} {
		exits, _ := rows[i].(map[string]any)["exits"].([]any)
		if len(exits) != 1 || exits[0].(map[string]any)["name"] != name || exits[0].(map[string]any)["km"] != nil || exits[0].(map[string]any)["order"] != nil {
			t.Errorf("row %d: %v", i, rows[i])
		}
	}
	// false is the list without exits asked.
	decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/motorways?with_exits=false", bearer))
	if f.gotCat.WithExits {
		t.Errorf("query %+v", f.gotCat)
	}
}

func TestListMotorwaysCarriesItsCountsEndsAndWorstDelay(t *testing.T) {
	delay := 1080
	f := &fakeFeatures{motorways: features.MotorwaysAnswer{Motorways: []roads.Motorway{
		{Road: "A7", Name: "A7", States: []string{}, Family: "autobahn", Lamp: roads.Lamp("red"),
			Ends:   &roads.Ends{From: "Füssen", To: "Flensburg/Harrislee"},
			Counts: &roads.SituationCounts{Closures: 12, Jams: 1, Warnings: 0, Roadworks: 79}, WorstDelayS: &delay, Meets: []string{"A1", "A23"}},
		{Road: "A9", Name: "A9", States: []string{}, Family: "autobahn", Lamp: roads.Lamp("green")},
	}}}
	body := decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/motorways", bearer))
	rows, _ := body["data"].([]any)
	if len(rows) != 2 {
		t.Fatalf("rows %v", body)
	}
	a7, a9 := rows[0].(map[string]any), rows[1].(map[string]any)
	c, _ := a7["counts"].(map[string]any)
	e, _ := a7["ends"].(map[string]any)
	if c["closures"] != 12.0 || c["jams"] != 1.0 || c["warnings"] != 0.0 || c["roadworks"] != 79.0 || e["from"] != "Füssen" || e["to"] != "Flensburg/Harrislee" || a7["worstDelayS"] != 1080.0 {
		t.Errorf("A7 %v", a7)
	}
	// The motorways each meets; none is an empty list.
	if m, _ := a7["meets"].([]any); len(m) != 2 || m[0] != "A1" || m[1] != "A23" {
		t.Errorf("A7 meets %v", a7["meets"])
	}
	if m, ok := a9["meets"].([]any); !ok || len(m) != 0 {
		t.Errorf("A9 meets %v", a9["meets"])
	}
	// Not counted, no ends, no delay: each is null, never left out.
	for _, k := range []string{"counts", "ends", "worstDelayS"} {
		if v, ok := a9[k]; !ok || v != nil {
			t.Errorf("A9 %s: %v", k, a9)
		}
	}
}

// TestListMotorwaysAroundAPositionAsksTheCellAndRadius: at asks the
// catalogue around a position on the cell grid, eight at most by default,
// 25 km unless radius_m says; a finer position or a radius off the whole
// kilometres is refused.
func TestListMotorwaysAroundAPositionAsksTheCellAndRadius(t *testing.T) {
	d := 3000
	f := &fakeFeatures{motorways: features.MotorwaysAnswer{Motorways: []roads.Motorway{
		{Road: "A44", Name: "A44", States: []string{}, Family: "autobahn", Lamp: roads.Lamp("green"), DistanceM: &d}}}}
	h := featureHandler(t, config.Defaults(), f, nil)
	body := decode(t, do(t, h, http.MethodGet, "/v1/motorways?at=51.005,9.0075", bearer))
	rows, _ := body["data"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["distanceM"] != float64(3000) || f.gotCat.Limit != roads.NearListMax ||
		*f.gotCat.Near != (roads.NearQuery{At: roads.LatLon{Lat: 51.005, Lon: 9.0075}, RadiusKm: 25}) {
		t.Fatalf("rows %v, query %+v", body, f.gotCat)
	}
	decode(t, do(t, h, http.MethodGet, "/v1/motorways?at=51.005,9.0075&radius_m=50000&limit=3", bearer))
	if f.gotCat.Near.RadiusKm != 50 || f.gotCat.Limit != 3 {
		t.Fatalf("query %+v", f.gotCat)
	}
	// A chosen Gemeinde by its AGS.
	decode(t, do(t, h, http.MethodGet, "/v1/motorways?at=ags:09162000&radius_m=10000", bearer))
	if *f.gotCat.Near != (roads.NearQuery{AGS: "09162000", RadiusKm: 10}) {
		t.Fatalf("by key %+v", f.gotCat.Near)
	}
	decode(t, do(t, h, http.MethodGet, "/v1/motorways", bearer))
	if f.gotCat.Near != nil || f.gotCat.Limit != roads.CatalogueDefaultLimit {
		t.Fatalf("no position: %+v", f.gotCat)
	}
	f.motorways.Motorways[0].DistanceM = nil
	if strings.Contains(do(t, h, http.MethodGet, "/v1/motorways", bearer).Body.String(), "distanceM") {
		t.Error("a row with no position states a distance")
	}
	f.err = places.ErrOutsideGermany
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways?at=47.005,9.0075", bearer), 404, "not-found")
	f.err = nil
	for _, q := range []string{"at=51.001,9.0075", "at=51.005,9.0075&radius_m=1500", "at=51.005,9.0075&radius_m=101000", "at=51.005,9.0075&radius_m=0", "at=north", "at=ags:0916200", "at=ags:091620000"} {
		assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways?"+q, bearer), 400, "invalid-parameter")
	}
}

func TestListMotorwaysSearchesAsTheIndexSearches(t *testing.T) {
	order := 2
	f := &fakeFeatures{motorways: features.MotorwaysAnswer{Motorways: []roads.Motorway{
		{Road: "A7", Name: "A7", States: []string{}, Family: "autobahn", Lamp: roads.Lamp("green"),
			Hits: []roads.Junction{{ID: "j-33", Name: "Kassel-Nord", Kind: "junction", Lat: 51.3, Lon: 9.5, Order: &order}}},
		{Road: "A70", Name: "A70", States: []string{}, Family: "autobahn", Lamp: roads.Lamp("green"), Hits: []roads.Junction{}},
		{Road: "A9", Name: "A9", States: []string{}, Family: "autobahn", Lamp: roads.Lamp("green")},
	}}}
	h := featureHandler(t, config.Defaults(), f, nil)
	body := decode(t, do(t, h, http.MethodGet, "/v1/motorways?q=Kassel%20Nord&state=09", bearer))
	rows, _ := body["data"].([]any)
	if len(rows) != 3 || f.gotCat.Search != "Kassel Nord" || f.gotCat.State != "09" || f.gotCat.Limit != roads.CatalogueDefaultLimit {
		t.Fatalf("rows %v, query %+v", body, f.gotCat)
	}
	a7, a70, a9 := rows[0].(map[string]any), rows[1].(map[string]any), rows[2].(map[string]any)
	if hits, _ := a7["hits"].([]any); len(hits) != 1 || hits[0].(map[string]any)["name"] != "Kassel-Nord" || hits[0].(map[string]any)["order"] != 2.0 {
		t.Errorf("A7 %v", a7)
	}
	if hits, ok := a70["hits"].([]any); !ok || len(hits) != 0 {
		t.Errorf("a number search's row: %v", a70)
	}
	if _, ok := a9["hits"]; ok {
		t.Errorf("a row without a search: %v", a9)
	}
	if _, ok := body["suggestions"]; ok {
		t.Errorf("suggested with hits: %v", body)
	}
	f.motorways = features.MotorwaysAnswer{Motorways: []roads.Motorway{}, Suggestions: []string{"Kassel-Nord"}}
	body = decode(t, do(t, h, http.MethodGet, "/v1/motorways?q=Kasel-Nord", bearer))
	if s, _ := body["suggestions"].([]any); len(s) != 1 || s[0] != "Kassel-Nord" {
		t.Errorf("suggestions %v", body)
	}
	// With the other filters, the search keeps of what they list.
	decode(t, do(t, h, http.MethodGet, "/v1/motorways?q=Kassel&road=A7&at=51.005,9.0075", bearer))
	if f.gotCat.Search != "Kassel" || f.gotCat.Road != "A7" || f.gotCat.Near == nil {
		t.Errorf("with the filters: %+v", f.gotCat)
	}
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways?q="+strings.Repeat("a", 201), bearer), 400, "invalid-parameter")
}
