package httpapi_test

import (
	"bytes"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// What lies along a motorway: each part asked with its own outcome, the
// webcams with their location, distance and junction; a part not asked is
// null, a failed part is logged, a withheld one is named a partial answer.
func TestTheMotorwayAlongAnswersEachPart(t *testing.T) {
	checked := time.Date(2026, 12, 6, 9, 0, 0, 0, time.FixedZone("CET", 3600))
	j := roads.Junction{ID: "58:1:1", Name: "Moorfleet", Kind: "junction", Lat: 53.5, Lon: 10.1}
	f := &fakeFeatures{mwAlong: features.AlongAnswer{Road: "A1", Webcams: &roads.Webcams{Outcome: roads.OutcomeOK, CheckedAt: &checked, Items: []roads.Webcam{
		{WebcamRow: roads.WebcamRow{ID: "c1", Label: "A1 Moorfleet", Location: geo.Point{Lat: 53.5000012, Lon: 10.1}, DistanceM: 12.5}, Junction: &j},
		{WebcamRow: roads.WebcamRow{ID: "c2", Label: "A1 Elbbrücken", Location: geo.Point{Lat: 53.53, Lon: 10.03}, DistanceM: 401.2}},
	}}}}
	var log bytes.Buffer
	h := featureHandler(t, config.Defaults(), f, &log)
	w := do(t, h, http.MethodGet, "/v1/motorways/a1/along?needs=webcams", bearer)
	if w.Code != http.StatusOK || f.gotMotorway != "A1" || len(f.gotNeeds.Needs) != 1 || f.gotNeeds.Needs[0] != "webcams" {
		t.Fatalf("status %d, asked %q %v: %s", w.Code, f.gotMotorway, f.gotNeeds, w.Body)
	}
	body := decode(t, w)
	d := body["data"].(map[string]any)
	wc := d["webcams"].(map[string]any)
	items := wc["items"].([]any)
	c1, c2 := items[0].(map[string]any), items[1].(map[string]any)
	if d["road"] != "A1" || wc["outcome"] != "ok" || wc["lastChecked"] != "2026-12-06T08:00:00Z" || wc["viewOn"] != roads.WebcamsViewOn {
		t.Errorf("webcams %v", wc)
	}
	if c1["id"] != "c1" || c1["label"] != "A1 Moorfleet" || c1["distanceM"] != 13.0 || c1["junction"].(map[string]any)["name"] != "Moorfleet" ||
		c1["location"].(map[string]any)["lon"] != 10.1 || c2["junction"] != nil || c2["distanceM"] != 401.0 {
		t.Errorf("items %v", items)
	}
	if strings.Contains(log.String(), "did not answer") {
		t.Errorf("logged %s", log.String())
	}
	// not asked; a failed part is logged; a withheld part is partial
	f.mwAlong = features.AlongAnswer{Road: "A1", Failed: []features.AlongFailure{{Part: "webcams", Err: errors.New("boom")}}}
	if d = decode(t, do(t, h, http.MethodGet, "/v1/motorways/A1/along", bearer))["data"].(map[string]any); d["webcams"] != nil {
		t.Errorf("not asked %v", d)
	}
	if !strings.Contains(log.String(), "a part along a motorway did not answer") || !strings.Contains(log.String(), "boom") {
		t.Errorf("not logged: %s", log.String())
	}
	f.mwAlong = features.AlongAnswer{Road: "A1", Webcams: &roads.Webcams{Outcome: roads.OutcomeWithheld, Items: []roads.Webcam{}}, Meta: features.Answer[struct{}]{Partial: true}}
	body = decode(t, do(t, h, http.MethodGet, "/v1/motorways/A1/along", bearer))
	wc = body["data"].(map[string]any)["webcams"].(map[string]any)
	warn := body["meta"].(map[string]any)["warnings"].([]any)
	if wc["outcome"] != "withheld" || wc["lastChecked"] != nil || len(wc["items"].([]any)) != 0 || len(warn) != 1 || warn[0].(map[string]any)["code"] != "partial" {
		t.Errorf("withheld %v %v", wc, warn)
	}
	unknown := featureHandler(t, config.Defaults(), &fakeFeatures{err: roads.ErrUnknownRoad}, nil)
	assertProblem(t, do(t, unknown, http.MethodGet, "/v1/motorways/A999/along", bearer), 404, "not-found")
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A1/along?needs=weather", bearer), 400, "invalid-parameter")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/motorways/A1/along", bearer), 404, "feature-disabled")
}
