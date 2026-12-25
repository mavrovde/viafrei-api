package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// cityAnswers are what the city operations answer and were asked.
type cityAnswers struct {
	traffic    features.CityTrafficAnswer
	context    features.RoadContextAnswer
	coaches    features.CoachesAnswer
	gotTraffic roads.CityTrafficQuery
	gotContext roads.ContextQuery
	gotCoaches transit.CoachQuery
}

func (f *fakeFeatures) CityTraffic(_ context.Context, key access.Record, q roads.CityTrafficQuery) (features.CityTrafficAnswer, error) {
	f.record(func() { f.gotKey, f.city.gotTraffic = key, q })
	return f.city.traffic, f.err
}

func (f *fakeFeatures) RoadContext(_ context.Context, key access.Record, q roads.ContextQuery) (features.RoadContextAnswer, error) {
	f.record(func() { f.gotKey, f.city.gotContext = key, q })
	return f.city.context, f.err
}

func (f *fakeFeatures) CoachDepartures(_ context.Context, key access.Record, q transit.CoachQuery) (features.CoachesAnswer, error) {
	f.record(func() { f.gotKey, f.city.gotCoaches = key, q })
	return f.city.coaches, f.err
}

func cityMeta() features.Answer[struct{}] {
	return features.Answer[struct{}]{Families: []provenance.Family{transitFamily}, At: fixedNow}
}

func cityFixture() cityAnswers {
	measured, since := fixedNow.Add(-5*time.Minute), fixedNow.Add(-20*time.Minute)
	start, end := fixedNow.Add(-30*time.Minute), fixedNow.Add(-15*time.Minute)
	number := func(v int) *int { return &v }
	rail := 2
	planned := fixedNow.Add(20 * time.Minute)
	return cityAnswers{
		traffic: features.CityTrafficAnswer{Meta: cityMeta(), CityTraffic: roads.CityTraffic{SectionsTotal: 9, ChangesAt: fixedNow.Add(25 * time.Minute),
			States: []roads.CityState{{Family: "src-city", MeasuredAt: measured, NotFlowing: 9,
				Levels: []roads.CityLevelCount{{Level: "heavy", Word: "dicht", Count: 8}, {Level: "congested", Word: "zäh", Count: 1}},
				Items: []roads.CitySegment{{ID: 4589, Level: "heavy", Word: "dicht", Since: &since, RoadClass: sp("Hauptverkehrsstraße"), At: geo.Point{Lat: 53.55, Lon: 9.99}, DistanceM: 207},
					{ID: 4590, Level: "congested", Word: "zäh", Street: sp("Aachener Straße"), DistanceM: 300}}}},
			Counts: []roads.CountSection{
				{ID: "0274:2", Families: []string{"src-counts", "src-sites"}, Name: "Zählstelle", At: geo.Point{Lat: 53.55, Lon: 9.98}, DistanceM: 460, Start: &start, End: &end, Vehicles: number(64), Heavy: number(5),
					Directions: []roads.CountDirection{{Direction: sp("Nord nach Süd"), Vehicles: number(29), Usual: number(50)}}, Percent: number(64),
					Usual: &roads.UsualCount{Vehicles: number(100), Basis: "recorded_counts", DayKind: "workday", HolidaysKnown: true, From: "07:15", To: "07:30", Days: 6, FirstDay: sp("2026-03-20"), LastDay: sp("2026-03-27")}},
				{ID: "TE1", Families: []string{"src-sites"}, Street: sp("Grunerstraße"), Directions: []roads.CountDirection{}, Usual: &roads.UsualCount{Basis: "monthly_profile", DayKind: "workday", From: "07:00", To: "08:00", Days: 16, Month: sp("2025-06")}},
				{ID: "TE2", Families: []string{"src-sites"}, Directions: []roads.CountDirection{}, UsualWhy: "too_old"},
			}}},
		context: features.RoadContextAnswer{Meta: cityMeta(), CamerasTotal: 6, Cameras: []roads.TrafficCamera{{ID: "18", Family: "src-cams", Label: sp("Willy-Brandt-Straße"), DistanceM: 386, SeenAt: fixedNow}},
			Groups: []roads.ContextGroup{
				{Kind: "detour", RadiusM: 1500, Total: 3, Variants: map[string]int{"cars": 3}, Items: []roads.ContextEntry{{Kind: "detour", ID: "d1", Family: "src-ctx", Name: sp("B 5"), DistanceM: 10.6, SeenAt: fixedNow,
					Facts: map[string]any{"valid_from": "2026-03-01", "valid_to": "2026-04-30", "extra_km": 9.1}}}},
				{Kind: "motorway_detour", Total: 1, Items: []roads.ContextEntry{{Kind: "motorway_detour", ID: "u21", Ref: sp("U 21")}}},
				{Kind: "winter_service", Total: 1, Items: []roads.ContextEntry{{Kind: "winter_service", ID: "w1", Variant: sp("priority_1")}}},
			}},
		coaches: features.CoachesAnswer{Meta: cityMeta(), Departures: []transit.CoachDeparture{
			{Family: "src-coach", RealtimeFamily: "src-coach-rt", StopID: "s1", Stop: "ZOB", StopAt: geo.Point{Lat: 53.55, Lon: 10.01}, DistanceM: 356, Planned: planned, RouteName: sp("FlixBus N05"),
				Operator: sp("FlixBus-eu"), Destination: sp("Copenhagen Busterminal"), DelayS: number(300), SaidAt: &measured},
			{Family: "src-coach", StopID: "s2", Planned: planned.Add(time.Hour), RouteName: sp("FlixTrain FLX10"), RouteType: &rail, Cancelled: true},
		}},
	}
}

// answerOf decodes data and meta of a 200.
func answerOf(t *testing.T, h http.Handler, target string, data any) map[string]any {
	t.Helper()
	w := do(t, h, http.MethodGet, target, bearer)
	var body struct {
		Data json.RawMessage
		Meta map[string]any
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", target, w.Code, w.Body)
	}
	if err := json.Unmarshal(body.Data, data); err != nil {
		t.Fatal(err)
	}
	return body.Meta
}

func TestCityTrafficAnswer(t *testing.T) {
	req.Covers(t, "FR-ROAD-006")
	f := everyAnswer()
	f.city = cityFixture()
	h := featureHandler(t, config.Defaults(), f, nil)
	var d map[string]any
	meta := answerOf(t, h, "/v1/city-traffic?at=53.551,9.993", &d)
	q := f.city.gotTraffic
	if q.RadiusM != 2000 || q.Limit != 10 || q.At != (geo.Point{Lat: 53.551, Lon: 9.993}) || q.Set != (roads.CityTrafficSettings{StateMaxAge: 30 * time.Minute, FutureSlack: 10 * time.Minute, CountRadiusM: 1000,
		Sections: 5, CountMaxAge: 45 * time.Minute, HistoryDays: 28, MinDays: 5, ProfileMonths: 24}) {
		t.Errorf("asked %+v", q)
	}
	st := d["states"].([]any)[0].(map[string]any)
	seg := st["segments"].([]any)[0].(map[string]any)
	if d["radiusM"] != 2000.0 || d["countsTotal"] != 9.0 || st["notFlowing"] != 9.0 || st["listsAll"] != false || st["measuredLocal"] == nil || len(st["counts"].([]any)) != 2 ||
		seg["id"] != "4589" || seg["level"] != "heavy" || seg["street"] != nil || seg["speed"] != nil || seg["streetClass"] != "Hauptverkehrsstraße" || seg["since"] == nil {
		t.Errorf("state %v", st)
	}
	if named := st["segments"].([]any)[1].(map[string]any); named["street"] != "Aachener Straße" {
		t.Errorf("the street the source names: %v", named)
	}
	counts := d["counts"].([]any)
	c0, c1, c2 := counts[0].(map[string]any), counts[1].(map[string]any), counts[2].(map[string]any)
	u0, u1 := c0["usual"].(map[string]any), c1["usual"].(map[string]any)
	dir := c0["directions"].([]any)[0].(map[string]any)
	if c0["vehicles"] != 64.0 || c0["heavyVehicles"] != 5.0 || c0["percentOfUsual"] != 64.0 || c0["usualMissing"] != nil || u0["vehicles"] != 100.0 || u0["holidays"] != "land" || u0["month"] != nil ||
		u0["firstDay"] != "2026-03-20" || dir["usualVehicles"] != 50.0 || dir["towards"] != nil {
		t.Errorf("counted %v", c0)
	}
	if u1["holidays"] != "nationwide" || u1["month"] != "2025-06" || u1["vehicles"] != nil || c1["vehicles"] != nil || c1["street"] != "Grunerstraße" || c2["usual"] != nil || c2["usualMissing"] != "too_old" {
		t.Errorf("profiled %v %v", c1, c2)
	}
	if len(meta["attribution"].([]any)) != 1 {
		t.Errorf("meta %v", meta)
	}
	if do(t, h, http.MethodGet, "/v1/city-traffic?at=1,2&radius_m=100&limit=50", bearer); f.city.gotTraffic.RadiusM != 100 || f.city.gotTraffic.Limit != 50 {
		t.Errorf("asked %+v", f.city.gotTraffic)
	}
	for _, bad := range []string{"radius_m=99", "radius_m=3001", "limit=51"} {
		if w := do(t, h, http.MethodGet, "/v1/city-traffic?at=1,2&"+bad, bearer); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
}

func TestRoadContextAnswer(t *testing.T) {
	req.Covers(t, "FR-ROAD-006")
	f := everyAnswer()
	f.city = cityFixture()
	h := featureHandler(t, config.Defaults(), f, nil)
	var d map[string]any
	answerOf(t, h, "/v1/road-context?at=53.551,9.993", &d)
	if q := f.city.gotContext; len(q.Rules) != 8 || q.Limit != 5 || q.CameraM != 5000 || q.Rules[0].RadiusM != 1500 {
		t.Errorf("asked %+v", q)
	}
	kinds := d["kinds"].([]any)
	item := func(i int) map[string]any { return kinds[i].(map[string]any)["items"].([]any)[0].(map[string]any) }
	if k := kinds[0].(map[string]any); len(kinds) != 3 || k["kind"] != "detour" || k["radiusM"] != 1500.0 || k["total"] != 3.0 || k["variants"].(map[string]any)["cars"] != 3.0 {
		t.Errorf("kinds %v", kinds)
	}
	// a planned detour is dated, a motorway's standby: neither in force
	if v := item(0); v["detourState"] != "dated" || v["validFrom"] != "2026-03-01" || v["validTo"] != "2026-04-30" || v["distanceM"] != 11.0 || v["facts"].(map[string]any)["extra_km"] != 9.1 {
		t.Errorf("detour %v", v)
	}
	if v := item(1); v["detourState"] != "standby" || v["validFrom"] != nil || v["ref"] != "U 21" {
		t.Errorf("standby %v", v)
	}
	if v := item(2); v["detourState"] != nil || v["variant"] != "priority_1" {
		t.Errorf("winter %v", v)
	}
	cams := d["cameras"].(map[string]any)
	if c := cams["items"].([]any)[0].(map[string]any); cams["total"] != 6.0 || cams["radiusM"] != 5000.0 || c["label"] != "Willy-Brandt-Straße" || c["sourceFamily"] != "src-cams" {
		t.Errorf("cameras %v", cams)
	}
	do(t, h, http.MethodGet, "/v1/road-context?at=1,2&kinds=detour,loading_zone&limit=2&street=Am%20Markt", bearer)
	if q := f.city.gotContext; q.Limit != 2 || q.Street != "Am Markt" || !slices.EqualFunc(q.Rules, []string{"detour", "loading_zone"}, func(r roads.ContextNearRule, k string) bool { return r.Kind == k }) {
		t.Errorf("asked %+v", q)
	}
}

// A kind is an open word: one no source answers is said in a warning, not
// refused, whatever it is; the question is bounded in length and count.
func TestRoadContextTakesAnyKind(t *testing.T) {
	req.Covers(t, "FR-ROAD-006")
	f := everyAnswer()
	f.city = cityFixture()
	f.city.context.Groups = []roads.ContextGroup{{Kind: "invented_rank", RadiusM: 700, Name: sp("Erfundener Stand"), Language: sp("de"), Total: 1,
		Items: []roads.ContextEntry{{Kind: "invented_rank", ID: "r1", Family: "src-ctx", Name: sp("Bahnhof"), Detail: sp("4 Plätze"), Variant: sp("covered")}}}}
	h := featureHandler(t, config.Defaults(), f, nil)
	var d map[string]any
	meta := answerOf(t, h, "/v1/road-context?at=1,2&kinds=invented_rank,detour&lang=uk", &d)
	k := d["kinds"].([]any)[0].(map[string]any)
	v := k["items"].([]any)[0].(map[string]any)
	if k["kind"] != "invented_rank" || k["name"] != "Erfundener Stand" || k["nameLanguage"] != "de" || k["radiusM"] != 700.0 || v["detail"] != "4 Plätze" || v["variant"] != "covered" || v["detourState"] != nil {
		t.Errorf("kind %v", k)
	}
	if q := f.city.gotContext; !slices.Equal(q.Kinds, []string{"invented_rank", "detour"}) || len(q.Rules) != 1 || !reflect.DeepEqual(q.Others, roads.ContextOthers{RadiusM: 500, Limit: 5, Max: 32, Radii: map[string]int{"motorhome_parking": 10000}}) || len(meta["warnings"].([]any)) != 0 {
		t.Errorf("asked %+v, warned %v", q, meta["warnings"])
	}
	f.city.context.Groups, f.city.context.Unknown = nil, []string{"no such", "thing"}
	meta = answerOf(t, h, "/v1/road-context?at=1,2&kinds=no%20such,thing&limit=2", &d)
	if w := meta["warnings"].([]any); len(w) != 1 || w[0].(map[string]any)["code"] != "unknown_kind" || !strings.Contains(w[0].(map[string]any)["detail"].(string), "kind no such, thing:") || len(d["kinds"].([]any)) != 0 {
		t.Errorf("unknown kinds: %v %v", w, d)
	}
	if q := f.city.gotContext; len(q.Rules) != 0 || q.Others.Limit != 2 {
		t.Errorf("asked %+v", q)
	}
	f.city.context.Unknown, f.city.context.LeftOut = nil, []string{"a_kind", "b_kind"}
	if w := answerOf(t, h, "/v1/road-context?at=1,2", &d)["warnings"].([]any); len(w) != 1 || w[0].(map[string]any)["code"] != "kinds_left_out" || !strings.Contains(w[0].(map[string]any)["detail"].(string), "a_kind, b_kind.") {
		t.Errorf("left out: %v", w)
	}
	words := func(n int) string {
		return strings.Join(strings.Split("abcdefghijklmnopqrstuvwxyzABCDEFG", "")[:n], ",")
	}
	for kinds, want := range map[string]int{strings.Repeat("a", 64): http.StatusBadRequest, strings.Repeat("a", 63): http.StatusOK, words(33): http.StatusBadRequest, words(32): http.StatusOK, "a,a": http.StatusBadRequest} {
		if w := do(t, h, http.MethodGet, "/v1/road-context?at=1,2&kinds="+kinds, bearer); w.Code != want {
			t.Errorf("%s: %d, want %d", kinds, w.Code, want)
		}
	}
}

func TestCoachDeparturesAnswer(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-004")
	f := everyAnswer()
	f.city = cityFixture()
	h := featureHandler(t, config.Defaults(), f, nil)
	var d struct {
		RadiusM    int
		Window     struct{ From, Until time.Time }
		Departures []map[string]any
	}
	answerOf(t, h, "/v1/coach-departures?at=53.551,9.993", &d)
	if q := f.city.gotCoaches; q.RadiusM != 5000 || q.Limit != 5 || q.Window != 6*time.Hour || q.Late != 3*time.Hour || q.RealtimeFloor != 5*time.Minute {
		t.Errorf("asked %+v", q)
	}
	if d.RadiusM != 5000 || !d.Window.From.Equal(fixedNow) || !d.Window.Until.Equal(fixedNow.Add(6*time.Hour)) || len(d.Departures) != 2 {
		t.Fatalf("%+v", d)
	}
	if v := d.Departures[0]; v["line"] != "N05" || v["vehicle"] != "coach" || v["delayMinutes"] != 5.0 || v["expected"] == nil || v["predictedAt"] == nil || v["destination"] != "Copenhagen Busterminal" ||
		v["stop"].(map[string]any)["distanceM"] != 356.0 {
		t.Errorf("coach %v", v)
	}
	if v := d.Departures[1]; v["line"] != "FLX10" || v["vehicle"] != "train" || v["cancelled"] != true || v["expected"] != nil || v["delayMinutes"] != nil {
		t.Errorf("train %v", v)
	}
	if do(t, h, http.MethodGet, "/v1/coach-departures?at=1,2&radius_m=300&limit=2", bearer); f.city.gotCoaches.RadiusM != 300 || f.city.gotCoaches.Limit != 2 {
		t.Errorf("asked %+v", f.city.gotCoaches)
	}
}

func TestTheCityOperationsFailAndSwitchOffAsTheOthers(t *testing.T) {
	req.Covers(t, "FR-ROAD-006")
	f := everyAnswer()
	f.err = errors.New("storage down")
	failing, off := featureHandler(t, config.Defaults(), f, nil), featureHandler(t, config.Defaults(), nil, nil)
	for _, path := range []string{"/v1/city-traffic", "/v1/road-context", "/v1/coach-departures"} {
		if w := do(t, failing, http.MethodGet, path+"?at=1,2", bearer); w.Code < 500 {
			t.Errorf("%s with storage down: %d", path, w.Code)
		}
		if w := do(t, off, http.MethodGet, path+"?at=1,2", bearer); w.Code != http.StatusNotFound {
			t.Errorf("%s switched off: %d", path, w.Code)
		}
	}
}

func TestParkingForecastStandsAtItsSite(t *testing.T) {
	req.Covers(t, "FR-PARK-001")
	f := everyAnswer()
	n := len(f.parking.Items)
	forecasts := make([]*parking.Forecast, n)
	forecasts[0] = &parking.Forecast{Family: "src-forecast", DayType: "sunday", ValidFrom: "2024-12-01", Bands: []parking.ForecastBand{{Class: "yellow", FromHour: 9, ToHour: 10}, {Class: "green", FromHour: 20, ToHour: 6}}}
	f.parking.Around = &parking.Around{Forecasts: forecasts}
	h := featureHandler(t, config.Defaults(), f, nil)
	var d []map[string]any
	answerOf(t, h, "/v1/parking-options?at=52.52,13.405&include=forecast", &d)
	if !f.gotPark.Forecast || f.gotPark.NearestCharging {
		t.Errorf("asked %+v", f.gotPark)
	}
	v, _ := d[0]["forecast"].(map[string]any)
	bands, _ := v["bands"].([]any)
	if v["class"] != "yellow" || v["dayType"] != "sunday" || v["validFrom"] != "2024-12-01" || v["sourceFamily"] != "src-forecast" || len(bands) != 2 {
		t.Fatalf("forecast %v", d[0])
	}
	if b := bands[1].(map[string]any); b["fromTime"] != "20:00" || b["toTime"] != "06:00" || b["class"] != "green" {
		t.Errorf("band %v", b)
	}
	for _, s := range d[1:] {
		if _, ok := s["forecast"]; ok {
			t.Errorf("a site without one: %v", s)
		}
	}
	w := do(t, h, http.MethodGet, "/v1/parking-options?at=52.52,13.405", bearer)
	if f.gotPark.Forecast || strings.Contains(w.Header().Get("Cache-Control"), "stale") {
		t.Errorf("not asked: %+v %v", f.gotPark.Forecast, w.Header())
	}
}

// A loading zone states its length and whether it is for vehicles without
// emissions alone, null when its publisher does not; no other kind does.
func TestALoadingZoneStatesItsCommonFacts(t *testing.T) {
	req.Covers(t, "FR-ROAD-006")
	f := everyAnswer()
	f.city = cityFixture()
	f.city.context.Groups = []roads.ContextGroup{
		{Kind: "loading_zone", RadiusM: 300, Total: 2, Items: []roads.ContextEntry{
			{Kind: "loading_zone", Family: "src-a", ID: "1", Facts: map[string]any{"length_m": 15.0, "emission_free_only": false, "remark": "x"}},
			{Kind: "loading_zone", Family: "src-b", ID: "2"}}},
		{Kind: "winter_service", RadiusM: 300, Total: 1, Items: []roads.ContextEntry{{Kind: "winter_service", Family: "src-a", ID: "3"}}},
	}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/road-context?at=1,2", bearer)
	for _, want := range []string{`"facts":{"emission_free_only":false,"length_m":15,"remark":"x"}`, `"facts":{"emission_free_only":null,"length_m":null}`, `"facts":null`} {
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%d, no %s in %s", w.Code, want, w.Body)
		}
	}
}
