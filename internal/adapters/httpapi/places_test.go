package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func (f *fakeFeatures) Places(_ context.Context, key access.Record, q places.Query) (features.Answer[places.Place], error) {
	f.gotKey, f.gotPlaces = key, q
	return f.places, f.err
}

func TestPlacesAnswer(t *testing.T) {
	req.Covers(t, "FR-PLACE-001", "ENV-040")
	f := everyAnswer()
	fam := provenance.Family{Source: access.Source{Family: "src-zeta-places", Domain: "places", Publisher: "P", AttributionText: "T", Licence: "L", LicenceURL: "https://licences.example/p"}, StaleAfter: time.Hour}
	f.places = features.Answer[places.Place]{Items: []places.Place{
		{ID: "p1", Name: "Neustadt", Kind: "municipality", Location: geo.Point{Lat: 53.5, Lon: 10.1}, RegionCode: sp("01055"), DistanceM: ip(1200), OfficialKey: sp("01055033"), NameEn: sp("Newtown"), Kreis: sp("Kreis Neuland"), Slug: sp("neustadt-neuland"), Family: "src-zeta-places"},
		{ID: "p2", Name: "Neustadt-Mitte", Kind: "locality", Location: geo.Point{Lat: 53.5, Lon: 10.1}, GeonameID: ip(2950001), Family: "src-zeta-places"},
	}, HasMore: true, Families: []provenance.Family{fam}, At: fixedNow}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/places?q=neustadt&kind=municipality&at=53.55,10&radius_m=50000&limit=1", bearer)
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if g := f.gotPlaces; g.Text != "neustadt" || g.Kind != "municipality" || g.At == nil || *g.At != (geo.Point{Lat: 53.55, Lon: 10}) || g.RadiusM != 50000 || g.Limit != 1 {
		t.Errorf("asked %+v", g)
	}
	body := decode(t, w)
	data, _ := body["data"].([]any)
	if len(data) != 2 {
		t.Fatalf("data %v", body["data"])
	}
	p0, _ := data[0].(map[string]any)
	q, _ := meta(t, body)["query"].(map[string]any)
	if p0["id"] != "p1" || p0["districtCode"] != "01055" || p0["distanceM"] != 1200.0 || p0["ags"] != "01055033" || p0["nameEn"] != "Newtown" || p0["kreis"] != "Kreis Neuland" || q["kind"] != "municipality" || q["radiusM"] != 50000.0 {
		t.Errorf("place %v, query %v", p0, q)
	}
	// A municipality names its page's slug; any other place none.
	if p1, _ := data[1].(map[string]any); p0["slug"] != "neustadt-neuland" || p1["slug"] != nil {
		t.Errorf("slugs %v %v", p0["slug"], p1)
	}
	if _, ok := data[1].(map[string]any)["slug"]; ok {
		t.Errorf("a place without a page carries a slug: %v", data[1])
	}
	// A city district carries its GeoNames id (#363); any other place none.
	if _, ok := p0["geonameId"]; ok || data[1].(map[string]any)["geonameId"] != 2950001.0 {
		t.Errorf("geonameIds %v %v", p0, data[1])
	}
	// A name alone: no position, no radius, the default limit.
	f.places = features.Answer[places.Place]{}
	w = do(t, h, http.MethodGet, "/v1/places?q=neustadt&radius_m=5000", bearer)
	q, _ = meta(t, decode(t, w))["query"].(map[string]any)
	if g := f.gotPlaces; w.Code != http.StatusOK || g.At != nil || g.RadiusM != 0 || g.Limit != 5 || q["kind"] != nil || q["at"] != nil {
		t.Errorf("a name alone: %d %+v %v", w.Code, g, q)
	}
	// A Land or a Kreis narrows the search (mcp #291); the Kreis is the
	// finer and must lie in the Land.
	w = do(t, h, http.MethodGet, "/v1/places?q=halle&state=15", bearer)
	q, _ = meta(t, decode(t, w))["query"].(map[string]any)
	if g := f.gotPlaces; w.Code != http.StatusOK || g.Region != "15" || q["state"] != "15" || q["kreis"] != nil {
		t.Errorf("a Land: %d %+v %v", w.Code, g, q)
	}
	w = do(t, h, http.MethodGet, "/v1/places?q=halle&state=15&kreis=15002", bearer)
	q, _ = meta(t, decode(t, w))["query"].(map[string]any)
	if g := f.gotPlaces; w.Code != http.StatusOK || g.Region != "15002" || q["state"] != "15" || q["kreis"] != "15002" {
		t.Errorf("a Kreis: %d %+v %v", w.Code, g, q)
	}
	for _, target := range []string{"/v1/places", "/v1/places?q=n", "/v1/places?q=nn&at=91,1", "/v1/places?q=nn&kind=city",
		"/v1/places?q=nn&state=17", "/v1/places?q=nn&kreis=150", "/v1/places?q=nn&state=05&kreis=15002"} {
		assertProblem(t, do(t, h, http.MethodGet, target, bearer), 400, "invalid-parameter")
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/places?q=nn", bearer), 404, "feature-disabled")
	f.err = access.ErrNonePermitted
	assertProblem(t, do(t, h, http.MethodGet, "/v1/places?q=nn", bearer), 403, "source-not-permitted")
}

// TestPlaceItemDeclaresTheGeonameID: the served document declares
// PlaceItem.geonameId as an optional integer of at least 1 (#363).
func TestPlaceItemDeclaresTheGeonameID(t *testing.T) {
	req.Covers(t, "FR-PLACE-001")
	w := do(t, newHandler(t, config.Defaults(), nil), http.MethodGet, "/v1/openapi.json", nil)
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Required   []string `json:"required"`
				Properties map[string]struct {
					Type    any      `json:"type"`
					Minimum *float64 `json:"minimum"`
				} `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	item := doc.Components.Schemas["PlaceItem"]
	g, ok := item.Properties["geonameId"]
	if !ok || g.Type != "integer" || g.Minimum == nil || *g.Minimum != 1 {
		t.Fatalf("PlaceItem.geonameId: declared %v, %+v", ok, g)
	}
	for _, r := range item.Required {
		if r == "geonameId" {
			t.Error("PlaceItem.geonameId is required; it is absent for every place but a city district")
		}
	}
}

// TestPlacesOfKindPostcode (#364): kind postcode hands the text and the
// position on, asks one row by default, and answers the postcode with its
// five digits, its town as its name and its distance, never more to page;
// it takes no radius, Land or Kreis, and no limit above 1 (data-steward
// ruling 2026-12-04: one whole postcode).
func TestPlacesOfKindPostcode(t *testing.T) {
	req.Covers(t, "FR-PLACE-001")
	f := everyAnswer()
	fam := provenance.Family{Source: access.Source{Family: "osm", Domain: "places", Publisher: "OpenStreetMap contributors", AttributionText: "© OpenStreetMap contributors", Licence: "ODbL-1.0", LicenceURL: "https://opendatacommons.org/licenses/odbl/1-0/"}, StaleAfter: time.Hour}
	f.places = features.Answer[places.Place]{Items: []places.Place{
		{ID: "postcode:10115", Name: "Berlin", Kind: places.KindPostcode, Location: geo.Point{Lat: 52.53, Lon: 13.38}, DistanceM: ip(676), Postcode: sp("10115"), Family: "osm"},
	}, Families: []provenance.Family{fam}, At: fixedNow}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/places?q=10115&kind=postcode&at=52.53,13.39", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if g := f.gotPlaces; g.Text != "10115" || g.Kind != places.KindPostcode || g.At == nil || g.Limit != 1 {
		t.Errorf("asked %+v", g)
	}
	body := decode(t, w)
	data, _ := body["data"].([]any)
	if len(data) != 1 {
		t.Fatalf("data %v", body["data"])
	}
	if p, _ := data[0].(map[string]any); p["id"] != "postcode:10115" || p["name"] != "Berlin" || p["kind"] != "postcode" || p["postcode"] != "10115" || p["distanceM"] != 676.0 {
		t.Errorf("postcode %v", p)
	}
	for _, target := range []string{"/v1/places?q=101&kind=postcode&radius_m=5000&at=52.5,13.4", "/v1/places?q=101&kind=postcode&state=11", "/v1/places?q=101&kind=postcode&kreis=11000",
		"/v1/places?q=10115&kind=postcode&limit=2"} {
		assertProblem(t, do(t, h, http.MethodGet, target, bearer), 400, "invalid-parameter")
	}
	if page, _ := body["meta"].(map[string]any)["page"].(map[string]any); page["limit"] != 1.0 || page["hasMore"] != false {
		t.Errorf("page %v", page)
	}
	if w := do(t, h, http.MethodGet, "/v1/places?q=10115&kind=postcode&limit=1", bearer); w.Code != http.StatusOK || f.gotPlaces.Limit != 1 {
		t.Errorf("limit=1: %d, asked %+v", w.Code, f.gotPlaces)
	}
	// Any other kind carries no postcode, and still defaults to five.
	f.places = features.Answer[places.Place]{Items: []places.Place{{ID: "p1", Name: "Berlin", Kind: "municipality", Location: geo.Point{Lat: 52.5, Lon: 13.4}, Family: "osm"}}, Families: []provenance.Family{fam}, At: fixedNow}
	data, _ = decode(t, do(t, h, http.MethodGet, "/v1/places?q=berlin", bearer))["data"].([]any)
	if f.gotPlaces.Limit != 5 {
		t.Errorf("another kind asked %+v", f.gotPlaces)
	}
	if _, ok := data[0].(map[string]any)["postcode"]; ok {
		t.Errorf("a municipality carries a postcode: %v", data[0])
	}
}

// TestPlaceItemDeclaresThePostcode: the served document declares
// PlaceItem.postcode as an optional string of five digits and postcode as a
// kind of a place (#364).
func TestPlaceItemDeclaresThePostcode(t *testing.T) {
	req.Covers(t, "FR-PLACE-001")
	w := do(t, newHandler(t, config.Defaults(), nil), http.MethodGet, "/v1/openapi.json", nil)
	type prop struct {
		Type    any    `json:"type"`
		Pattern string `json:"pattern"`
		Enum    []any  `json:"enum"`
	}
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Required   []string        `json:"required"`
				Properties map[string]prop `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	item := doc.Components.Schemas["PlaceItem"]
	if p, ok := item.Properties["postcode"]; !ok || p.Type != "string" || p.Pattern != "^[0-9]{5}$" || slices.Contains(item.Required, "postcode") {
		t.Errorf("PlaceItem.postcode: declared %v, %+v, required %v", ok, p, item.Required)
	}
	if !slices.Contains(item.Properties["kind"].Enum, any("postcode")) {
		t.Errorf("PlaceItem.kind %v", item.Properties["kind"].Enum)
	}
}
