package httpapi_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// neighboursFake is what the fake answers for the towns around a place.
type neighboursFake struct {
	answer features.NeighboursAnswer
	gotID  string
	gotQ   roads.NeighboursQuery
	gotAt  geo.Point
}

func (f *fakeFeatures) PlaceNeighboursAt(_ context.Context, _ access.Record, at geo.Point, q roads.NeighboursQuery) (features.NeighboursAnswer, error) {
	f.record(func() { f.neighbours.gotAt, f.neighbours.gotQ = at, q })
	return f.neighbours.answer, f.err
}

func (f *fakeFeatures) PlaceNeighbours(_ context.Context, _ access.Record, id string, q roads.NeighboursQuery) (features.NeighboursAnswer, error) {
	f.record(func() { f.neighbours.gotID, f.neighbours.gotQ = id, q })
	return f.neighbours.answer, f.err
}

func TestTheTownsAroundAPlaceCarryTheirMotorwaysAndTheWorstLamp(t *testing.T) {
	red, green := roads.LampRed, roads.LampGreen
	ags, kreis, slug, region, pop, dist := "05315000", "kreisfreie Stadt", "koeln", "05315", 1084000, 21000
	f := everyAnswer()
	f.neighbours.answer = features.NeighboursAnswer{
		Neighbours: []roads.Neighbour{
			{Place: places.Place{ID: "1", Name: "Köln", Kind: places.Kind("municipality"), Location: geo.Point{Lat: 50.9, Lon: 6.9}, Family: places.KreisFamily,
				OfficialKey: &ags, Kreis: &kreis, Slug: &slug, RegionCode: &region, Population: &pop, DistanceM: &dist},
				Roads: []roads.NeighbourRoad{{Road: "A3", Lamp: &green}, {Road: "A4", Lamp: &red}, {Road: "A1"}}},
			{Place: places.Place{ID: "2", Name: "Hürth", Kind: places.Kind("municipality")}, Roads: []roads.NeighbourRoad{}},
			{Place: places.Place{ID: "3", Name: "Brühl", Kind: places.Kind("municipality")}},
		},
		Meta: features.Answer[struct{}]{HasMore: true, At: fixedNow},
	}
	body := decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/places/koeln/neighbours?limit=3", bearer))
	if q := f.neighbours.gotQ; f.neighbours.gotID != "koeln" || q != (roads.NeighboursQuery{MinPopulation: 20000, RadiusM: 60000, Limit: 3}) {
		t.Fatalf("asked %q %+v", f.neighbours.gotID, q)
	}
	data, _ := body["data"].([]any)
	page, _ := body["meta"].(map[string]any)["page"].(map[string]any)
	if len(data) != 3 || page["limit"] != 3.0 || page["hasMore"] != true {
		t.Fatalf("body %v", body)
	}
	koeln, huerth, bruehl := data[0].(map[string]any), data[1].(map[string]any), data[2].(map[string]any)
	ways, _ := koeln["motorways"].([]any)
	if koeln["id"] != "1" || koeln["name"] != "Köln" || koeln["kind"] != "municipality" || koeln["ags"] != ags || koeln["slug"] != slug ||
		koeln["kreis"] != kreis || koeln["districtCode"] != region || koeln["population"] != 1084000.0 || koeln["distanceM"] != 21000.0 ||
		koeln["lamp"] != "red" || len(ways) != 3 {
		t.Fatalf("Köln %v", koeln)
	}
	a3, a4, a1 := ways[0].(map[string]any), ways[1].(map[string]any), ways[2].(map[string]any)
	if a3["road"] != "A3" || a3["lamp"] != "green" || a4["lamp"] != "red" || a1["road"] != "A1" {
		t.Errorf("motorways %v", ways)
	}
	if v, ok := a1["lamp"]; !ok || v != nil {
		t.Errorf("an unjudged lamp is null: %v", a1)
	}
	// along none: an empty list and no lamp; not read: null
	if w, ok := huerth["motorways"].([]any); !ok || len(w) != 0 || huerth["lamp"] != nil {
		t.Errorf("Hürth %v", huerth)
	}
	if v, ok := bruehl["motorways"]; !ok || v != nil {
		t.Errorf("Brühl %v", bruehl)
	}
	_ = decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/places/100001/neighbours?min_population=0&radius_m=100000&limit=20", bearer))
	if q := f.neighbours.gotQ; q != (roads.NeighboursQuery{MinPopulation: 0, RadiusM: 100000, Limit: 20}) {
		t.Fatalf("asked %+v", q)
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/places/koeln/neighbours?limit=21", bearer), 400, "invalid-parameter")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/places/koeln/neighbours?radius_m=100001", bearer), 400, "invalid-parameter")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/places/koeln/neighbours", bearer), 404, "feature-disabled")
	f.err = places.ErrNotFound
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/places/nowhere/neighbours", bearer), 404, "not-found")
	f.err = access.ErrNonePermitted
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/places/koeln/neighbours", bearer), 403, "source-not-permitted")
}

// Around a position: the same answer, asked at a position on the cell
// grid; one off it is refused, one abroad is no place.
func TestTheTownsAroundAPositionAreAskedOnTheCellGrid(t *testing.T) {
	dist := 4000
	f := everyAnswer()
	f.neighbours.answer = features.NeighboursAnswer{Neighbours: []roads.Neighbour{
		{Place: places.Place{ID: "1", Name: "Leipzig", Kind: places.Kind("municipality"), DistanceM: &dist}, Roads: []roads.NeighbourRoad{}}},
		Meta: features.Answer[struct{}]{At: fixedNow}}
	h := featureHandler(t, config.Defaults(), f, nil)
	body := decode(t, do(t, h, http.MethodGet, "/v1/neighbours?at=51.31,12.3525&limit=3", bearer))
	if f.neighbours.gotAt != (geo.Point{Lat: 51.31, Lon: 12.3525}) || f.neighbours.gotQ != (roads.NeighboursQuery{MinPopulation: 20000, RadiusM: 60000, Limit: 3}) {
		t.Fatalf("asked %+v %+v", f.neighbours.gotAt, f.neighbours.gotQ)
	}
	if data, _ := body["data"].([]any); len(data) != 1 || data[0].(map[string]any)["distanceM"] != 4000.0 {
		t.Fatalf("body %v", body)
	}
	for _, q := range []string{"", "?at=51.311,12.3525", "?at=north", "?at=51.31,12.3525&limit=21"} {
		assertProblem(t, do(t, h, http.MethodGet, "/v1/neighbours"+q, bearer), 400, "invalid-parameter")
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/neighbours?at=51.31,12.3525", bearer), 404, "feature-disabled")
	f.err = places.ErrOutsideGermany
	assertProblem(t, do(t, h, http.MethodGet, "/v1/neighbours?at=48.85,2.355", bearer), 404, "not-found")
}
