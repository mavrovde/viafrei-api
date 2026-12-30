package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func (f *fakeFeatures) Pois(_ context.Context, key access.Record, q places.PoiQuery) (features.PoiAnswer, error) {
	f.record(func() { f.gotKey, f.gotPoi = key, q })
	return f.pois, f.err
}

func TestPoiAnswer(t *testing.T) {
	req.Covers(t, "ENV-040")
	f := everyAnswer()
	f.pois = features.PoiAnswer{Pois: []places.Poi{{Key: 330001, ID: "osm:node1", Name: sp("Adler Apotheke"), Category: "amenity", DistanceM: ip(120), Family: "src-alpha-places"}},
		Total: 12, Meta: features.Answer[struct{}]{Families: []provenance.Family{transitFamily}, At: fixedNow}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/pois?name=apotheke&at=50.94,6.96&category=amenity&limit=1&cursor=10", bearer)
	body := w.Body.String()
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, body)
	}
	if f.gotPoi.At == nil || f.gotPoi.RadiusM != 10000 || f.gotPoi.Offset != 10 || f.gotPoi.Category != "amenity" {
		t.Errorf("asked %+v", f.gotPoi)
	}
	for _, want := range []string{`"id":330001`, `"name":"Adler Apotheke"`, `"distanceM":120`, `"nextCursor":"11"`, `"total":12`} {
		if !strings.Contains(body, want) {
			t.Errorf("answer lacks %s: %s", want, body)
		}
	}
	if !strings.Contains(body, `"whoMayPark":null,"forVehicles":null,"ruleStatedBy":null`) {
		t.Errorf("a pharmacy has a car park's rule: %s", body)
	}
	f.pois.Total, f.pois.Pois[0].Rule = 1, &parking.Rule{Who: []string{"private"}, StatedBy: []string{"access"}, Closed: true}
	if w = do(t, h, http.MethodGet, "/v1/pois?name=apotheke", bearer); !strings.Contains(w.Body.String(), `"whoMayPark":["private"],"forVehicles":null,"ruleStatedBy":["access"]`) {
		t.Errorf("a car park without its rule: %s", w.Body.String())
	}
	if w = do(t, h, http.MethodGet, "/v1/pois?name=apotheke&in=Fulda", bearer); w.Code != http.StatusOK || f.gotPoi.At != nil || f.gotPoi.Limit != 10 || !strings.Contains(w.Body.String(), `"nextCursor":null`) {
		t.Errorf("in a town: %d %s %+v", w.Code, w.Body.String(), f.gotPoi)
	}
	// sort=distance states the order around a position (the store's, nearest
	// first across pages); without a position it is refused.
	if w = do(t, h, http.MethodGet, "/v1/pois?name=apotheke&at=50.94,6.96&sort=distance", bearer); w.Code != http.StatusOK || f.gotPoi.At == nil {
		t.Errorf("sort=distance: %d %s", w.Code, w.Body.String())
	}
	for _, bad := range []string{"name=x&in=Fulda", "name=apotheke&in=Fulda&at=50.9,6.9", "name=apotheke&cursor=50", "name=apotheke&at=99.5,6.9",
		"name=apotheke&sort=distance", "name=apotheke&in=Fulda&sort=distance", "name=apotheke&at=50.9,6.9&sort=name"} {
		assertProblem(t, do(t, h, http.MethodGet, "/v1/pois?"+bad, bearer), 400, "invalid-parameter")
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/pois?name=apotheke", bearer), 404, "feature-disabled")
	f.err = access.ErrNonePermitted
	assertProblem(t, do(t, h, http.MethodGet, "/v1/pois?name=apotheke", bearer), 403, "source-not-permitted")
}

func (f *fakeFeatures) Poi(_ context.Context, key access.Record, poiKey int64) (features.PoiPickAnswer, error) {
	f.record(func() { f.gotKey, f.gotPoiKey = key, poiKey })
	return f.poiPick, f.err
}

// A place of interest is answered by its id with its words, position and
// town; an id out of the key's range is refused, one not found 404.
func TestPoiPickAnswer(t *testing.T) {
	req.Covers(t, "ENV-040")
	f := everyAnswer()
	f.poiPick = features.PoiPickAnswer{Poi: places.PoiPick{Poi: places.Poi{Key: 418230, ID: "osm:node1", Name: sp("Adler Apotheke"), Category: "amenity",
		Family: "src-alpha-places"}, Town: sp("Musterstadt"), TownFamily: "bkg_gvisys"},
		Meta: features.Answer[struct{}]{Families: []provenance.Family{transitFamily}, At: fixedNow}}
	f.poiPick.Poi.Location.Lat, f.poiPick.Poi.Location.Lon = 50.94, 6.96
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/pois/418230", bearer)
	body := w.Body.String()
	if w.Code != http.StatusOK || f.gotPoiKey != 418230 {
		t.Fatalf("status %d (asked %d): %s", w.Code, f.gotPoiKey, body)
	}
	for _, want := range []string{`"id":418230`, `"name":"Adler Apotheke"`, `"town":"Musterstadt"`, `"place":null`, `"lat":50.94`, `"distanceM":null`, `"sourceFamily":"src-alpha-places"`} {
		if !strings.Contains(body, want) {
			t.Errorf("answer lacks %s: %s", want, body)
		}
	}
	for _, bad := range []string{"0", "-1", "x", "10000000000000"} {
		assertProblem(t, do(t, h, http.MethodGet, "/v1/pois/"+bad, bearer), 400, "invalid-parameter")
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/pois/1", bearer), 404, "feature-disabled")
	f.err = places.ErrNotFound
	assertProblem(t, do(t, h, http.MethodGet, "/v1/pois/1", bearer), 404, "not-found")
	f.err = access.ErrNonePermitted
	assertProblem(t, do(t, h, http.MethodGet, "/v1/pois/1", bearer), 403, "source-not-permitted")
}
