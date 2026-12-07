package httpapi_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

func (f *fakeFeatures) MotorwayExit(_ context.Context, key access.Record, road, exitID string) (features.MotorwayExitAnswer, error) {
	f.record(func() { f.gotKey, f.gotCarRoad, f.gotExitID = key, road, exitID })
	return f.mexit, f.err
}

// exitAnswer is the junction Köln-Ost of the A3 between Nord and Süd: a
// closure ahead northbound, a jam behind it southbound, a Rastanlage next
// northbound and nothing next southbound.
func exitAnswer() features.MotorwayExitAnswer {
	no := "12"
	reg := roads.Register{Junctions: []roads.RegisterJunction{
		{Code: 100, Name: "Nord", Type: "AK"}, {Code: 101, No: &no, Name: "Köln-Ost", Type: "AS"}, {Code: 102, Name: "Süd", Type: "AD"}}}
	title, name := "A3 | Köln-Ost - Nord", "Rasthof"
	closure := roads.ExitWayEvent{ExitEvent: roads.ExitEvent{Kind: "roadworks", ID: "c1", IDs: []string{"c1", "c2"}, Title: &title, Blocked: true},
		ExitPlaced: roads.ExitPlaced{AlongM: 1234.4, DistanceM: 1234.4, By: roads.LatLon{Lat: 50.96, Lon: 7.05}, Junction: 0}}
	jam := roads.ExitWayEvent{ExitEvent: roads.ExitEvent{Kind: "jam", ID: "j1", IDs: []string{"j1"}},
		ExitPlaced: roads.ExitPlaced{AlongM: 800.6, DistanceM: 800.6, By: roads.LatLon{Lat: 50.955, Lon: 7.05}, Junction: -1}}
	next := roads.ExitWayStop{ExitStop: roads.ExitStop{Kind: roads.StopService, ID: "58:1:150", Name: &name, Family: roads.TMCRegisterFamily, At: roads.LatLon{Lat: 50.97, Lon: 7.05}},
		ExitPlaced: roads.ExitPlaced{AlongM: 2500, DistanceM: 2500, Junction: 0}}
	return features.MotorwayExitAnswer{Road: "A3", Register: reg, Exit: 1, Ways: roads.ExitWays{Live: roads.ExitLiveRead,
		Pos: roads.ExitWay{Sense: roads.SensePos, Towards: 2, Events: []roads.ExitWayEvent{closure}, Next: &next},
		Neg: roads.ExitWay{Sense: roads.SenseNeg, Towards: -1, Events: []roads.ExitWayEvent{jam}}},
		Meta: features.Answer[struct{}]{Families: []provenance.Family{transitFamily}, At: fixedNow}}
}

func TestMotorwayExitAnswersBothCarriageways(t *testing.T) {
	f := everyAnswer()
	var log bytes.Buffer
	h := featureHandler(t, config.Defaults(), f, &log)
	w := do(t, h, http.MethodGet, "/v1/motorways/a%203/exits/58:1:101", bearer)
	body := w.Body.String()
	if w.Code != http.StatusOK || f.gotCarRoad != "A3" || f.gotExitID != "58:1:101" {
		t.Fatalf("status %d asked %q %q: %s", w.Code, f.gotCarRoad, f.gotExitID, body)
	}
	for _, want := range []string{`"exit":{"id":"58:1:101","number":"12","name":"Köln-Ost","kind":"junction"}`, `"live":"live"`, `"aroundM":10000`, `"nextWithinM":100000`,
		`"direction":"pos","towards":{"id":"58:1:102","number":null,"name":"Süd","kind":"triangle"}`,
		`"id":"c1","copies":["c1","c2"],"kind":"roadworks","title":"A3 | Köln-Ost - Nord","blocked":true,"aheadM":1234,"distanceM":1234`, `"nearExitId":"58:1:100"`,
		`"next":{"kind":"service","id":"58:1:150","name":"Rasthof","sourceFamily":"bast_lcl","maxPowerKw":null,"aheadM":2500,"distanceM":2500,"at":{"lat":50.97,"lon":7.05}}`,
		`"direction":"neg","towards":null`, `"id":"j1","copies":["j1"],"kind":"jam","title":null,"blocked":false,"aheadM":-801,"distanceM":801`, `"nearExitId":null`, `"next":null`} {
		if !strings.Contains(body, want) {
			t.Errorf("answer lacks %s: %s", want, body)
		}
	}
	if strings.Contains(log.String(), "did not answer") || !strings.Contains(body, `"interchange":null`) {
		t.Errorf("logged %s: %s", log.String(), body)
	}
	// An interchange: its kind, name and every motorway's point, canonical first.
	twenty := "20"
	f.mexit.Interchange = &roads.Interchange{Kind: "AD", Name: "Dreieck Heumar", Points: []roads.InterchangePoint{
		{Road: "A3", Code: 101, Name: "Heumar"}, {Road: "A4", Code: 401, No: &twenty, Name: "Heumar"}}}
	if w = do(t, h, http.MethodGet, "/v1/motorways/A3/exits/58:1:101", bearer); !strings.Contains(w.Body.String(),
		`"interchange":{"kind":"triangle","name":"Dreieck Heumar","roads":[{"road":"A3","exitId":"58:1:101","number":null,"name":"Heumar"},{"road":"A4","exitId":"58:1:401","number":"20","name":"Heumar"}]}`) {
		t.Errorf("interchange: %s", w.Body)
	}
	f.mexit.Interchange = nil
	// A failed read of the road operator answers unread and is logged.
	f.mexit.Ways.Live, f.mexit.LiveFailed = roads.ExitLiveUnread, errors.New("boom")
	if w = do(t, h, http.MethodGet, "/v1/motorways/A3/exits/58:1:101", bearer); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"live":"unread"`) ||
		!strings.Contains(log.String(), "did not answer") || !strings.Contains(log.String(), "boom") {
		t.Errorf("failed read: %d %s; log %s", w.Code, w.Body, log.String())
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/motorways/A3/exits/58:1:101", bearer), 404, "feature-disabled")
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A3/exits/1:101", bearer), 400, "invalid-parameter")
	f.err = roads.ErrUnknownExit
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A3/exits/58:1:999", bearer), 404, "not-found")
	f.err = roads.ErrUnknownRoad
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A999/exits/58:1:101", bearer), 404, "not-found")
	f.err = access.ErrNonePermitted
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A3/exits/58:1:101", bearer), 403, "source-not-permitted")
}
