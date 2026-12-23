package httpapi_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/mapframe"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/streets"
	"github.com/mavrovde/viafrei-api/internal/domain/vg250"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

func (f *fakeFeatures) MotorwayAround(_ context.Context, key access.Record, q features.AroundQuery) (features.MotorwayAroundAnswer, error) {
	f.record(func() { f.gotKey, f.gotAround = key, q })
	return f.maround, f.err
}

// aroundAnswer is an answer holding every part of the block: a register of
// three junctions, a jam with its facts, a parking row, a crossing judged
// and one not, the line, the context and a border.
func aroundAnswer() features.MotorwayAroundAnswer {
	reg := roads.Register{Junctions: []roads.RegisterJunction{{Code: 100, Name: "Alpha"}, {Code: 110, Name: "Charlie"}, {Code: 120, Name: "Echo"}}}
	delay, length, toEnd, toEndMin := 600, 1234.4, 2500.6, 2
	rest := "Rasthof"
	jam := roads.AroundItem{Row: roads.AroundRow{Kind: roads.AroundJam, ID: aroundRef("j1"), Jam: &roads.AroundJamFacts{DelayS: &delay, LengthM: &length}},
		Along: 1500.4, Metres: 1500.6, Side: roads.SensePos, Junction: 1, At: roads.LatLon{Lat: 50.11, Lon: 9},
		Jam: &roads.JamAhead{Sense: roads.SensePos, Where: "ahead", ToEndM: &toEnd, ToEndMin: &toEndMin, LastExit: 1, LastRest: &rest,
			Weather: &roads.JamWeather{Hazard: "ice", Source: "dwd"}, Dark: true}}
	plain := roads.AroundItem{Row: roads.AroundRow{Kind: roads.AroundJam, ID: aroundRef("j2")}, Junction: -1, Jam: &roads.JamAhead{LastExit: -1}}
	park := roads.AroundItem{Row: roads.AroundRow{Kind: roads.AroundParking, ID: aroundRef("p1"), Name: aroundRef("Halt"), NameBy: roads.HeadlineByViaFrei}, Junction: -1}
	lamp := roads.LampAmber
	d := "M0 0L1 1"
	no := "12"
	return features.MotorwayAroundAnswer{
		Road: "A3", Register: reg, Place: features.AroundPlace{Name: "Foxtown"}, At: roads.LatLon{Lat: 50.1, Lon: 9}, RadiusM: 5000, Dir: "north",
		Around: roads.Around{OnRoad: true, Nearest: roads.LineSpot{At: roads.LatLon{Lat: 50.1, Lon: 9}, OffM: 12.4}, Anchor: roads.LineSpot{At: roads.LatLon{Lat: 50.1, Lon: 9}},
			Next: &roads.AroundReach{J: 2, Metres: 999.5}, Near: 1, Stretch: &roads.Span{Lo: 0, Hi: 2}, Piece: &roads.Span{Lo: 0, Hi: 1},
			Trip: &roads.AroundTrip{Dir: roads.SensePos, End: 2, Jams: 1, DelayS: 600}, Items: []roads.AroundItem{jam, plain, park}},
		Account: roads.Account{Lamp: roads.LampAmber, Reasons: []roads.ReasonCount{{Reason: roads.ReasonJam, Lamp: roads.LampAmber, Count: 1}}},
		Other:   &roads.NearRoad{Road: "A7", Metres: 3000.2},
		Crossings: []roads.Crossing{{Junction: roads.Junction{ID: "58:1:110", Lat: 50.1, Lon: 9}, Roads: []roads.CrossingRoad{
			{Road: "A3"}, {Road: "A7", Lamp: &lamp, At: roads.Junction{ID: "58:1:700", Name: "Kreuz"}}, {Road: "A9"},
			{Road: "A8", Lamp: &lamp, Stale: true, At: roads.Junction{ID: "58:1:800", Name: "Dreieck"}}}}},
		Related: []roads.Related{
			{Kind: roads.RelatedSpur, Road: "A980", Here: &roads.RelatedJunction{Code: 110, Lat: 50.1, Lon: 9}, There: &roads.RelatedJunction{Code: 980, No: &no, Name: "Ende"}, Lamp: &lamp},
			{Kind: roads.RelatedBridge, Road: "A66", Here: &roads.RelatedJunction{Code: 120, Lat: 50.11, Lon: 9}, There: &roads.RelatedJunction{Code: 660, Name: "Brücke"}, Lamp: &lamp, Stale: true,
				Gap: &[2]roads.RelatedJunction{{Code: 120, No: &no, Name: "Nord"}, {Code: 130, Name: "Süd"}}},
			{Kind: roads.RelatedJoins, Road: "A5", Here: &roads.RelatedJunction{Code: 100, Lat: 50.09, Lon: 9}}},
		Situations: map[string]roads.Situation{"j1": {ID: "j1", Kind: roads.KindJam, Severity: roads.SeverityMinor, Direction: roads.DirectionBoth, Class: roads.ClassMotorway, Family: roads.MotorwayFamily, Headline: "Stau", TextLanguage: "de"}},
		Frame:      streets.Frame{X: 1, Y: 2, W: 3, H: 4},
		Line:       [][]roads.AroundLinePoint{{{Lat: 50.1, Lon: 9, Junction: true}, {Lat: 50.11, Lon: 9}}},
		Context: &features.AroundContext{Towns: []features.AroundTown{{Name: "Big", At: mapframe.Pt{X: 1.5, Y: 2.5}, Rank: 1}},
			Network: []roads.NetworkRoad{{Road: "A7", Chains: [][]mapframe.Pt{{{X: 1, Y: 2}, {X: 2, Y: 3}}}}},
			Streets: []streets.Class{{Class: 1, D: &d}, {Class: 2}}},
		VG250:   []vg250.KindRuns{{Kind: "land", Runs: [][]mapframe.Pt{{{X: 1, Y: 1}, {X: 2, Y: 2}}}}},
		ListMax: 30,
		Meta:    features.Answer[struct{}]{At: time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)},
	}
}

func TestMotorwayAroundAnswersTheBlock(t *testing.T) {
	f := everyAnswer()
	f.maround = aroundAnswer()
	var log bytes.Buffer
	h := featureHandler(t, config.Defaults(), f, &log)
	w := do(t, h, http.MethodGet, "/v1/motorways/A3/around?at=50.1,9&radius_m=5000&direction=north&from_exit=58:1:100&how=ip", bearer)
	body := w.Body.String()
	if w.Code != http.StatusOK || f.gotAround.Road != "A3" || f.gotAround.At == nil || f.gotAround.RadiusM != 5000 || f.gotAround.Direction != "north" || f.gotAround.FromExit != "58:1:100" || !f.gotAround.IP {
		t.Fatalf("status %d asked %+v: %s", w.Code, f.gotAround, body)
	}
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Errorf("cache %q", cc)
	}
	for _, want := range []string{`"name":"Halt","nameBy":"viafrei"`, `"place":{"name":"Foxtown","picked":false,"outside":false}`, `"onRoad":true`, `"offM":12`, `"entry":null`,
		`"near":{"exitId":"58:1:110"}`, `"next":{"exitId":"58:1:120","metres":1000}`, `"piece":{"fromExit":"58:1:100","toExit":"58:1:110"}`,
		`"other":{"road":"A7","distanceM":3000}`, `"trip":{"direction":"north","endExit":"58:1:120","jams":1,"delayS":600}`,
		`"reasons":[{"reason":"jam","lamp":"amber","count":1}]`,
		`"related":[{"kind":"spur","road":"A980","exitId":"58:1:110","lamp":"amber","location":{"lat":50.1,"lon":9},"otherExit":{"exitId":"58:1:980","number":"12","name":"Ende"},"lampStale":false,"gap":null}`,
		`{"kind":"bridge","road":"A66","exitId":"58:1:120","lamp":null,"location":{"lat":50.11,"lon":9},"otherExit":{"exitId":"58:1:660","number":null,"name":"Brücke"},"lampStale":true,"gap":[{"exitId":"58:1:120","number":"12","name":"Nord"},{"exitId":"58:1:130","number":null,"name":"Süd"}]}`,
		`{"kind":"joins","road":"A5","exitId":"58:1:100","lamp":null,"location":{"lat":50.09,"lon":9},"otherExit":null,"lampStale":false,"gap":null}]`, `"situation":null`, `"situation":{"id":"j1"`, `"road":"A8","exitId":"58:1:110","lamp":null`, `"lampStale":true`, `"lamp":"amber","location"`,
		`"lengthM":1234`, `"toEndM":2501`, `"lastExit":"58:1:110"`, `"lastRest":"Rasthof"`, `"weather":{"hazard":"ice","source":"dwd"}`, `"dark":true`,
		`"road":"A7","exitId":"58:1:110"`, `"otherExit":{"exitId":"58:1:700"`, `"road":"A9","exitId":"58:1:110"`,
		`"towns":[{"name":"Big"`, `"classes":[{"cls":1,"d":"M0 0L1 1"}]`, `"kind":"land"`} {
		if !strings.Contains(body, want) {
			t.Errorf("answer lacks %s: %s", want, body)
		}
	}
	if strings.Contains(body, `"road":"A3","exitId"`) || strings.Contains(body, "50.1,9") || strings.Contains(clockTimes.ReplaceAllString(log.String(), ""), "50.1") {
		t.Errorf("own road as a crossing, or the position echoed/logged: %s / %s", body, log.String())
	}
	// The list is cut at the setting; no context, a failed live read logged.
	f.maround.ListMax, f.maround.Context, f.maround.LiveFailed, f.maround.Related = 1, nil, errors.New("boom"), nil
	f.maround.Around.Trip, f.maround.Around.Near, f.maround.Other, f.maround.Around.Piece = nil, -1, nil, nil
	f.maround.Around.Entry, f.maround.Around.OnRoad = &roads.AroundReach{J: 0, Metres: 800}, false
	w = do(t, h, http.MethodGet, "/v1/motorways/A3/around?at=ags:06412000", bearer)
	body = w.Body.String()
	if w.Code != http.StatusOK || f.gotAround.AGS != "06412000" || f.gotAround.At != nil || f.gotAround.RadiusM != 25000 || strings.Count(body, `{"kind":"jam","id"`) != 1 ||
		!strings.Contains(body, `"context":null`) || !strings.Contains(body, `"related":[]`) || !strings.Contains(body, `"entry":{"exitId":"58:1:100","metres":800}`) || !strings.Contains(log.String(), "boom") {
		t.Errorf("cut %d %+v: %s; log %s", w.Code, f.gotAround, body, log.String())
	}
	f.maround.LiveFailed = nil
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/motorways/A3/around?at=50.1,9", bearer), 404, "feature-disabled")
	for _, q := range []string{"", "?at=50.1234,9", "?at=x", "?at=50.1,9&radius_m=1500", "?at=50.1,9&radius_m=200000", "?at=50.1,9&direction=up", "?at=50.1,9&from_exit=1:2", "?at=ags:123"} {
		assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A3/around"+q, bearer), 400, "invalid-parameter")
	}
	f.err = places.ErrOutsideGermany
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A3/around?at=ags:01001000", bearer), 404, "not-found")
	f.err = roads.ErrUnknownRoad
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A999/around?at=50.1,9", bearer), 404, "not-found")
	f.err = access.ErrNonePermitted
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A3/around?at=50.1,9", bearer), 403, "source-not-permitted")

	// The settings bound the radius tighter than the schema: outside
	// roads.around_radius_min_m and _max_m a 400 naming it, the default theirs.
	f.err = nil
	cfg := config.Defaults()
	cfg.Roads.AroundRadiusMinM, cfg.Roads.AroundRadiusDefaultM, cfg.Roads.AroundRadiusMaxM = 5000, 10000, 40000
	h = featureHandler(t, cfg, f, nil)
	for _, q := range []string{"&radius_m=4000", "&radius_m=41000"} {
		w := do(t, h, http.MethodGet, "/v1/motorways/A3/around?at=50.1,9"+q, bearer)
		assertProblem(t, w, 400, "invalid-parameter")
		if !strings.Contains(w.Body.String(), `"parameter":"query.radius_m"`) || !strings.Contains(w.Body.String(), "within 5000 and 40000") {
			t.Errorf("%s: %s", q, w.Body.String())
		}
	}
	if w := do(t, h, http.MethodGet, "/v1/motorways/A3/around?at=50.1,9", bearer); w.Code != http.StatusOK || f.gotAround.RadiusM != 10000 {
		t.Errorf("default %d %d", w.Code, f.gotAround.RadiusM)
	}
}

func aroundRef(s string) *string { return &s }

// clockTimes are the log's clock times (hh:mm:ss.fff), taken out before the position check: a line written at
// second 50 carries "50.1…" in its time, which is no position.
var clockTimes = regexp.MustCompile(`\d{2}:\d{2}:\d{2}(\.\d+)?`)
