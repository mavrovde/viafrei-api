package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func (f *fakeFeatures) MotorwayConditions(_ context.Context, key access.Record, q roads.CorridorQuery) (features.Conditions, error) {
	f.record(func() { f.gotKey, f.gotRoad = key, q })
	return f.conditions, f.err
}

func (f *fakeFeatures) RoadConditions(ctx context.Context, key access.Record, q roads.AreaQuery) (features.Conditions, error) {
	l, _ := features.LanguageOf(ctx)
	ml, _ := features.MessageLanguageOf(ctx)
	f.record(func() { f.gotKey, f.gotArea, f.gotLang, f.gotMsgLang = key, q, l, ml })
	return f.conditions, f.err
}

func (f *fakeFeatures) RoadSituation(_ context.Context, key access.Record, id string) (features.Answer[roads.Situation], error) {
	f.record(func() { f.gotKey, f.gotSitID = key, id })
	return f.situation, f.err
}

var roadFamily = provenance.Family{
	Source:     access.Source{Family: "src-alpha-roads", Domain: "roads", Publisher: "P", AttributionText: "T", Licence: "L", LicenceURL: "https://licences.example/r"},
	StaleAfter: 10 * time.Minute, DataAsOf: tp(fixedNow.Add(-time.Minute)),
}

func closure() roads.Situation {
	return roads.Situation{
		ID: "ev-01-0001", Family: "src-alpha-roads", Kind: roads.KindClosure, Severity: roads.SeverityRoadClosed,
		Road: sp("A8"), Class: roads.ClassMotorway, Direction: roads.DirectionSouth, Towards: sp("Salzburg"),
		Location: &geo.Point{Lat: 48.1000004, Lon: 11.5999996}, From: fixedNow.Add(-time.Hour), Until: tp(fixedNow.Add(26 * time.Hour)),
		LanesClosed: ip(2), LanesTotal: ip(2), DelayMin: ip(25), LengthM: ip(1200),
		Headline: "Vollsperrung", Description: sp("Bergung"), TextLanguage: "de", UpdatedAt: fixedNow.Add(-2 * time.Minute), AtKm: fp(41.3),
		Subtitle: sp("Richtung Salzburg"), Blocked: true, ClosureScope: roads.ClosureCarriageway, AutobahnList: sp("closure"),
	}
}

func conditionsAnswer() features.Conditions {
	bare := roads.Situation{
		ID: "ev-01-0002", Family: "src-alpha-roads", Kind: roads.KindOther, Severity: roads.SeverityOther, Class: roads.ClassOther,
		Direction: roads.DirectionUnknown, From: fixedNow.Add(-time.Hour), Headline: "Hinweis", TextLanguage: "de",
		UpdatedAt: fixedNow.Add(-time.Hour), DistanceM: ip(800),
	}
	reason := roads.ReasonRoadClosed
	return features.Conditions{
		Answer: features.Answer[roads.Situation]{Items: []roads.Situation{closure(), bare}, HasMore: true, Families: []provenance.Family{roadFamily}, At: fixedNow},
		Road:   &roads.Road{Ref: "A8", Class: roads.ClassMotorway, States: []string{"DE-BW", "DE-BY"}},
		Lamp:   roads.LampRed, Reason: &reason,
		Reasons: []roads.ReasonCount{{Reason: roads.ReasonRoadClosed, Lamp: roads.LampRed, Count: 1}, {Reason: roads.ReasonLimitedSight, Lamp: roads.LampAmber, Count: 2}},
		Sight: []ampel.SightEntry{{Group: roads.GroupRoads, State: ampel.SightStale, Family: "src-alpha-roads"}, {Group: roads.GroupRoads, State: ampel.SightMissing},
			{Group: ampel.GroupWeather, State: ampel.SightFresh}, {Group: ampel.GroupMessages, State: ampel.SightFresh, Land: "08"}},
	}
}

// TestEveryConditionsAnswerAccountsForItsLamp: the three conditions answers
// list every reason of the lamp with its count and the sight of every group
// read; a green lamp lists no reason.
func TestEveryConditionsAnswerAccountsForItsLamp(t *testing.T) {
	req.Covers(t, "FR-ROAD-004", "ENV-040")
	f := everyAnswer()
	h := featureHandler(t, config.Defaults(), f, nil)
	reasons := `"lampReasons":[{"reason":"road_closed","lamp":"red","count":1},{"reason":"limited_sight","lamp":"amber","count":2}]`
	sight := `"sight":[{"group":"roads","state":"stale","family":"src-alpha-roads","land":null},{"group":"roads","state":"missing","family":null,"land":null},` +
		`{"group":"weather","state":"fresh","family":null,"land":null},{"group":"messages","state":"fresh","family":null,"land":"08"}]`
	urls := []string{"/v1/motorways/A8/conditions", "/v1/road-conditions?at=48.7,9.1", "/v1/states/08/road-conditions"}
	for _, u := range urls {
		w := do(t, h, http.MethodGet, u, bearer)
		if body := w.Body.String(); w.Code != http.StatusOK || !strings.Contains(body, reasons) || !strings.Contains(body, sight) {
			t.Errorf("%s: %d %s", u, w.Code, body)
		}
	}
	f.conditions = features.Conditions{Answer: features.Answer[roads.Situation]{At: fixedNow}, Road: &roads.Road{Ref: "A8", Class: roads.ClassMotorway}, Lamp: roads.LampGreen}
	for _, u := range urls {
		if body := do(t, h, http.MethodGet, u, bearer).Body.String(); !strings.Contains(body, `"lampReasons":[]`) || !strings.Contains(body, `"sight":[]`) {
			t.Errorf("%s green: %s", u, body)
		}
	}
}

func situationAnswer() features.Answer[roads.Situation] {
	return features.Answer[roads.Situation]{Items: []roads.Situation{closure()}, Families: []provenance.Family{roadFamily}, At: fixedNow}
}

func TestMotorwayConditionsAnswer(t *testing.T) {
	req.Covers(t, "FR-ROAD-001", "FR-ROAD-002", "FR-ROAD-003", "FR-ROAD-004", "ENV-040", "CONV-004")
	f := everyAnswer()
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/motorways/a%208/conditions?direction=south&kinds=closure,other&min_severity=minor&limit=5", bearer)
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	want := roads.CorridorQuery{Road: "A8", Direction: roads.DirectionSouth, Filter: roads.Filter{Kinds: []roads.Kind{roads.KindClosure, roads.KindOther}, MinSeverity: roads.SeverityMinor}, Limit: 5}
	if f.gotRoad.Road != want.Road || f.gotRoad.Direction != want.Direction || !slices.Equal(f.gotRoad.Kinds, want.Kinds) || f.gotRoad.MinSeverity != want.MinSeverity || f.gotRoad.Limit != 5 {
		t.Errorf("asked %+v", f.gotRoad)
	}
	body := decode(t, w)
	data, _ := body["data"].(map[string]any)
	corridor, _ := data["corridor"].(map[string]any)
	if corridor["road"] != "A8" || corridor["roadType"] != "motorway" || corridor["direction"] != "south" || data["lamp"] != "red" || data["lampReason"] != "road_closed" {
		t.Errorf("data %v", data)
	}
	sits, _ := data["situations"].([]any)
	s0, _ := sits[0].(map[string]any)
	s1, _ := sits[1].(map[string]any)
	val, _ := s0["validity"].(map[string]any)
	lanes, _ := s0["lanes"].(map[string]any)
	loc, _ := s0["location"].(map[string]any)
	if s0["kind"] != "closure" || s0["severity"] != "road_closed" || s0["road"] != "A8" || s0["directionText"] != "Salzburg" ||
		val["fromLocal"] != "2026-03-29T01:30:00+01:00" || val["untilLocal"] != "2026-03-30T05:30:00+02:00" ||
		lanes["closed"] != 2.0 || loc["lat"] != 48.1 || s0["updatedAtLocal"] != "2026-03-29T03:28:00+02:00" || s0["sourceFamily"] != "src-alpha-roads" {
		t.Errorf("first situation %v", s0)
	}
	if s0["subtitle"] != "Richtung Salzburg" || s0["blocked"] != true {
		t.Errorf("first situation's subtitle and block: %v %v", s0["subtitle"], s0["blocked"])
	}
	if v, has := s1["subtitle"]; !has || v != nil || s1["blocked"] != false {
		t.Errorf("bare situation's subtitle and block: %v %v", s1["subtitle"], s1["blocked"])
	}
	if _, has := s0["distanceM"]; has {
		t.Error("a corridor situation carries a distance")
	}
	pos, _ := s0["position"].(map[string]any)
	if v, has := pos["junctionTo"]; pos["fromKm"] != 41.3 || pos["toKm"] != nil || pos["junctionFrom"] != nil || !has || v != nil {
		t.Errorf("position %v", s0["position"])
	}
	v1, _ := s1["validity"].(map[string]any)
	if p, has := s1["position"]; !has || p != nil || s1["kind"] != "other" || s1["road"] != nil || s1["location"] != nil || s1["lanes"] != nil || v1["until"] != nil || v1["untilLocal"] != nil {
		t.Errorf("bare situation %v", s1)
	}
	m := meta(t, body)
	page, _ := m["page"].(map[string]any)
	q, _ := m["query"].(map[string]any)
	if page["hasMore"] != true || page["limit"] != 5.0 || q["road"] != "A8" || q["minSeverity"] != "minor" {
		t.Errorf("meta %v", m)
	}
	if attr, _ := m["attribution"].([]any); len(attr) != 1 {
		t.Errorf("attribution %v", m["attribution"])
	}
}

func TestMotorwayConditionsGreenWithoutSituations(t *testing.T) {
	req.Covers(t, "FR-ROAD-004")
	f := everyAnswer()
	f.conditions = features.Conditions{Answer: features.Answer[roads.Situation]{At: fixedNow}, Road: &roads.Road{Ref: "B27", Class: roads.ClassFederal}, Lamp: roads.LampGreen}
	body := decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/motorways/B27/conditions", bearer))
	data, _ := body["data"].(map[string]any)
	corridor, _ := data["corridor"].(map[string]any)
	if data["lamp"] != "green" || data["lampReason"] != nil || corridor["direction"] != "both" || corridor["states"] == nil {
		t.Errorf("data %v", data)
	}
	if sits, _ := data["situations"].([]any); len(sits) != 0 {
		t.Errorf("situations %v", sits)
	}
	if cs, ok := data["counts"].([]any); !ok || len(cs) != 0 {
		t.Errorf("counts of an empty answer %v", data["counts"])
	}
	if f.gotRoad.MinSeverity != roads.SeverityInfo || f.gotRoad.Kinds != nil {
		t.Errorf("defaults %+v", f.gotRoad)
	}
}

// A stretch between two exits is asked of the feature and echoed in
// meta.query; an exit the road lacks is a 400.
func TestMotorwayConditionsAsksAStretch(t *testing.T) {
	req.Covers(t, "FR-ROAD-003")
	f := everyAnswer()
	f.conditions = features.Conditions{Answer: features.Answer[roads.Situation]{At: fixedNow}, Road: &roads.Road{Ref: "A8", Class: roads.ClassMotorway}, Lamp: roads.LampGreen}
	h := featureHandler(t, config.Defaults(), f, nil)
	body := decode(t, do(t, h, http.MethodGet, "/v1/motorways/A8/conditions?from_exit=58:1:10520&to_exit=58:1:10531", bearer))
	if *f.gotRoad.Stretch != (roads.StretchQuery{From: "58:1:10520", To: "58:1:10531"}) {
		t.Fatalf("asked %+v", f.gotRoad.Stretch)
	}
	meta, _ := body["meta"].(map[string]any)
	q, _ := meta["query"].(map[string]any)
	if q["fromExit"] != "58:1:10520" || q["toExit"] != "58:1:10531" {
		t.Errorf("query %v", q)
	}
	decode(t, do(t, h, http.MethodGet, "/v1/motorways/A8/conditions?to_exit=58:1:10531", bearer))
	if *f.gotRoad.Stretch != (roads.StretchQuery{To: "58:1:10531"}) {
		t.Fatalf("to alone %+v", f.gotRoad.Stretch)
	}
	body = decode(t, do(t, h, http.MethodGet, "/v1/motorways/A8/conditions", bearer))
	meta, _ = body["meta"].(map[string]any)
	q, _ = meta["query"].(map[string]any)
	if _, ok := q["fromExit"]; ok || f.gotRoad.Stretch != nil {
		t.Errorf("no stretch: %v %+v", q, f.gotRoad.Stretch)
	}
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A8/conditions?from_exit=10520", bearer), 400, "invalid-parameter")
	f.err = roads.ErrUnknownExit
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A8/conditions?from_exit=58:1:1", bearer), 400, "invalid-parameter")
}

func TestRoadConditionsAnswer(t *testing.T) {
	req.Covers(t, "FR-ROAD-006", "FR-ROAD-002")
	f := everyAnswer()
	f.conditions.Road = nil
	f.conditions.Items[0].EventKey, f.conditions.Items[0].State = sp("autobahn:autobahn#ev-01"), sp("09")
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/road-conditions?at=48.1,11.6&radius_m=5000&road_class=motorway,other&kinds=jam&place=K%C3%B6ln", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if f.gotArea.At != (geo.Point{Lat: 48.1, Lon: 11.6}) || f.gotArea.RadiusM != 5000 || !slices.Equal(f.gotArea.Classes, []roads.Class{roads.ClassMotorway, roads.ClassOther}) || !slices.Equal(f.gotArea.Kinds, []roads.Kind{roads.KindJam}) || f.gotArea.Place != "Köln" {
		t.Errorf("asked %+v", f.gotArea)
	}
	body := decode(t, w)
	data, _ := body["data"].(map[string]any)
	area, _ := data["area"].(map[string]any)
	sits, _ := data["situations"].([]any)
	s1, _ := sits[1].(map[string]any)
	if area["radiusM"] != 5000.0 || s1["distanceM"] != 800.0 {
		t.Errorf("data %v", data)
	}
	// A situation names its event key and Land; one of neither, null.
	s0, _ := sits[0].(map[string]any)
	if s0["eventKey"] != "autobahn:autobahn#ev-01" || s0["state"] != "09" {
		t.Errorf("event key and Land: %v", s0)
	}
	for _, k := range []string{"eventKey", "state"} {
		if v, ok := s1[k]; !ok || v != nil {
			t.Errorf("%s of a bare situation: %v %v", k, v, ok)
		}
	}
	f.conditions.Items[0].EventKey, f.conditions.Items[0].State = nil, nil
	// A Land's answer counts its motorways in the order read; none is [].
	f.conditions.Motorways = []roads.MotorwayCount{{Road: "A1", Counts: roads.SituationCounts{Closures: 1, Jams: 2, Warnings: 3, Roadworks: 4}}, {Road: "A3"}}
	d, _ := decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/states/05/road-conditions", bearer))["data"].(map[string]any)
	rs, _ := d["roads"].([]any)
	if len(rs) != 2 {
		t.Fatalf("roads %v", d["roads"])
	}
	if r0, _ := rs[0].(map[string]any); r0["road"] != "A1" || r0["closures"] != 1.0 || r0["jams"] != 2.0 || r0["warnings"] != 3.0 || r0["roadworks"] != 4.0 {
		t.Errorf("roads[0] %v", r0)
	}
	if r1, _ := rs[1].(map[string]any); r1["road"] != "A3" || r1["closures"] != 0.0 {
		t.Errorf("roads[1] %v", r1)
	}
	f.conditions.Motorways = nil
	if w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/states/05/road-conditions", bearer); !strings.Contains(w.Body.String(), `"roads":[]`) {
		t.Errorf("no motorway: %s", w.Body)
	}
	// The counts per family, in family order, past the limit too.
	f.conditions.Counts = map[string]int{"src-b": 7, "src-a": 2}
	for _, path := range []string{"/v1/road-conditions?at=48.1,11.6", "/v1/states/09/road-conditions", "/v1/motorways/A8/conditions"} {
		if path == "/v1/motorways/A8/conditions" {
			f.conditions.Road = &roads.Road{Ref: "A8", Class: roads.ClassMotorway}
		}
		d, _ := decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, path, bearer))["data"].(map[string]any)
		cs, _ := d["counts"].([]any)
		if len(cs) != 2 {
			t.Errorf("%s: counts %v, data %v", path, d["counts"], d)
			continue
		}
		c0, _ := cs[0].(map[string]any)
		c1, _ := cs[1].(map[string]any)
		if c0["sourceFamily"] != "src-a" || c0["situations"] != 2.0 || c1["sourceFamily"] != "src-b" || c1["situations"] != 7.0 {
			t.Errorf("%s: counts %v", path, d["counts"])
		}
	}
	f.conditions.Counts, f.conditions.Road = nil, nil
	q, _ := meta(t, body)["query"].(map[string]any)
	if types, _ := q["roadClasses"].([]any); len(types) != 2 {
		t.Errorf("query %v", q)
	}
	// A page with more continues by its cursor, an area's and a Land's alike.
	f.conditions.HasMore = true
	for _, path := range []string{"/v1/road-conditions?at=48.1,11.6&limit=2&cursor=4", "/v1/states/09/road-conditions?limit=2&cursor=4"} {
		page, _ := meta(t, decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, path, bearer)))["page"].(map[string]any)
		if f.gotArea.Offset != 4 || f.gotArea.Limit != 2 || page["hasMore"] != true || page["nextCursor"] != fmt.Sprint(4+len(f.conditions.Items)) {
			t.Errorf("%s: asked %+v, page %v", path, f.gotArea, page)
		}
	}
	f.conditions.HasMore = false
	// A Land's least duration is passed in hours and echoed; none is zero.
	h := featureHandler(t, config.Defaults(), f, nil)
	b := decode(t, do(t, h, http.MethodGet, "/v1/states/de/road-conditions?kinds=closure&min_duration_h=24", bearer))
	if q, _ := meta(t, b)["query"].(map[string]any); f.gotArea.MinDuration != 24*time.Hour || q["minDurationH"] != 24.0 {
		t.Errorf("asked %v, query %v", f.gotArea.MinDuration, q)
	}
	b = decode(t, do(t, h, http.MethodGet, "/v1/states/de/road-conditions", bearer))
	if q, _ := meta(t, b)["query"].(map[string]any); f.gotArea.MinDuration != 0 || q["minDurationH"] != nil {
		t.Errorf("unasked %v, query %v", f.gotArea.MinDuration, q)
	}
	// A Land's least age likewise.
	b = decode(t, do(t, h, http.MethodGet, "/v1/states/05/road-conditions?kinds=closure&road_class=motorway&min_age_h=24", bearer))
	if q, _ := meta(t, b)["query"].(map[string]any); f.gotArea.MinAge != 24*time.Hour || q["minAgeH"] != 24.0 {
		t.Errorf("age asked %v, query %v", f.gotArea.MinAge, q)
	}
	b = decode(t, do(t, h, http.MethodGet, "/v1/states/05/road-conditions", bearer))
	if q, _ := meta(t, b)["query"].(map[string]any); f.gotArea.MinAge != 0 || q["minAgeH"] != nil {
		t.Errorf("age unasked %v, query %v", f.gotArea.MinAge, q)
	}
	// viafrei-web#100: the works starting in a window, asked with one.
	b = decode(t, do(t, h, http.MethodGet, "/v1/states/03/road-conditions?kinds=roadworks&road_class=motorway&horizon_days=7&starting=true", bearer))
	if q, _ := meta(t, b)["query"].(map[string]any); !f.gotArea.Starting || q["starting"] != true || q["windowUntil"] == nil {
		t.Errorf("starting asked %v, query %v", f.gotArea.Starting, q)
	}
	b = decode(t, do(t, h, http.MethodGet, "/v1/states/03/road-conditions?horizon_days=7", bearer))
	if q, _ := meta(t, b)["query"].(map[string]any); f.gotArea.Starting || q["starting"] != nil {
		t.Errorf("starting unasked %v, query %v", f.gotArea.Starting, q)
	}
	if w := do(t, h, http.MethodGet, "/v1/states/03/road-conditions?starting=true", bearer); w.Code != http.StatusBadRequest ||
		!strings.Contains(w.Body.String(), "query.starting") {
		t.Errorf("starting without a window: %d %s", w.Code, w.Body)
	}
	for _, path := range []string{"/v1/states/de/road-conditions?min_duration_h=0", "/v1/states/de/road-conditions?min_duration_h=8761",
		"/v1/states/de/road-conditions?min_age_h=0", "/v1/states/de/road-conditions?min_age_h=8761"} {
		if w := do(t, h, http.MethodGet, path, bearer); w.Code != http.StatusBadRequest && w.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
	do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/road-conditions?at=48.1,11.6", bearer)
	if f.gotArea.Classes != nil || f.gotArea.RadiusM != 2000 || f.gotArea.Limit != 20 || f.gotArea.Offset != 0 {
		t.Errorf("defaults %+v", f.gotArea)
	}
}

func TestRoadSituationAnswer(t *testing.T) {
	req.Covers(t, "FR-ROAD-002")
	f := everyAnswer()
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/road-situations/ev-01-0001", bearer)
	if w.Code != http.StatusOK || f.gotSitID != "ev-01-0001" {
		t.Fatalf("status %d, asked %q: %s", w.Code, f.gotSitID, w.Body)
	}
	data, _ := decode(t, w)["data"].(map[string]any)
	if data["id"] != "ev-01-0001" || data["delayMin"] != 25.0 || data["lengthM"] != 1200.0 || data["jamEnd"] != nil {
		t.Errorf("data %v", data)
	}
	km, side, place := 2.5, "past", "AS Nord"
	f.situation.Items[0].JamEnd = &roads.JamEnd{Text: "2,5 km hinter AS Nord", Km: &km, Side: &side, Place: &place}
	w = do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/road-situations/ev-01-0001", bearer)
	data, _ = decode(t, w)["data"].(map[string]any)
	if e, _ := data["jamEnd"].(map[string]any); e["text"] != "2,5 km hinter AS Nord" || e["km"] != 2.5 || e["side"] != "past" || e["place"] != "AS Nord" {
		t.Errorf("jamEnd %v", data["jamEnd"])
	}
	if pos, _ := data["position"].(map[string]any); pos["fromKm"] != 41.3 || pos["junctionFrom"] != nil || pos["junctionTo"] != nil || data["town"] != nil {
		t.Errorf("unplaced: %v %v", pos, data["town"])
	}
	if data["nearMunicipality"] != nil {
		t.Errorf("near %v", data["nearMunicipality"])
	}
	district := "Musterkreis"
	f.situation.Items[0].Near = &roads.NearMunicipality{Town: roads.Town{ID: "7", Name: "Musterstadt"}, District: &district, Inside: true, DistanceM: 900}
	w = do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/road-situations/ev-01-0001", bearer)
	data, _ = decode(t, w)["data"].(map[string]any)
	if n, _ := data["nearMunicipality"].(map[string]any); n["id"] != "7" || n["name"] != "Musterstadt" || n["slug"] != nil || n["district"] != district || n["distanceM"] != 900.0 || n["inside"] != true {
		t.Errorf("near %v", data["nearMunicipality"])
	}
	// Placed with no chainage (an answer not about one road): a position all
	// the same.
	f.situation.Items[0].AtKm = nil
	// Placed between an AK with its number and an AD with none, with a town;
	// then an AS and a point of no type, with no town.
	no, slug := "85", "koeln-05315000"
	f.situation.Items[0].Place = roads.Placement{
		From: &roads.RegisterJunction{Name: "Köln-Ost", No: &no, Type: "AK"},
		To:   &roads.RegisterJunction{Name: "Heumar", Type: "AD"},
		Town: &roads.Town{ID: "7", AGS: "05315000", Name: "Köln", Slug: &slug},
	}
	w = do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/road-situations/ev-01-0001", bearer)
	data, _ = decode(t, w)["data"].(map[string]any)
	pos, _ := data["position"].(map[string]any)
	if pos["fromKm"] != nil || pos["junctionFrom"] != "Köln-Ost" || pos["junctionFromNumber"] != "85" || pos["junctionFromKind"] != "interchange" ||
		pos["junctionTo"] != "Heumar" || pos["junctionToNumber"] != nil || pos["junctionToKind"] != "triangle" {
		t.Errorf("position %v", pos)
	}
	if town, _ := data["town"].(map[string]any); town["id"] != "7" || town["name"] != "Köln" || town["slug"] != slug {
		t.Errorf("town %v", data["town"])
	}
	f.situation.Items[0].Place = roads.Placement{From: &roads.RegisterJunction{Name: "Nord", Type: "AS"}, To: &roads.RegisterJunction{Name: "Ende"}}
	w = do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/road-situations/ev-01-0001", bearer)
	data, _ = decode(t, w)["data"].(map[string]any)
	if pos, _ := data["position"].(map[string]any); pos["junctionFromKind"] != "junction" || pos["junctionToKind"] != "junction" || data["town"] != nil {
		t.Errorf("an AS and a point: %v %v", pos, data["town"])
	}
}

// Every id a list operation hands out can be asked for again: a city's
// id with a space and slashes, and a long id, arrive intact;
// an id over 256 characters or with a control character is refused.
func TestRoadSituationTakesTheIdsTheListsGive(t *testing.T) {
	req.Covers(t, "FR-ROAD-002", "NFR-SEC-002")
	long := "src:2026-059078--vi-fbm.2026-12-02_20-00-00-000.devi-bs.2026-12-02_20-00-00-000.de0"
	for _, id := range []string{"src:Ops Centre/area:280/2026", long, strings.Repeat("x", 256)} {
		f := everyAnswer()
		w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/road-situations/"+url.PathEscape(id), bearer)
		if w.Code != http.StatusOK || f.gotSitID != id {
			t.Errorf("%q: status %d, asked %q: %s", id, w.Code, f.gotSitID, w.Body)
		}
	}
	for _, id := range []string{strings.Repeat("x", 257), "ev\x01one"} {
		assertProblem(t, do(t, featureHandler(t, config.Defaults(), everyAnswer(), nil), http.MethodGet, "/v1/road-situations/"+url.PathEscape(id), bearer), 400, "invalid-parameter")
	}
}

func TestRoadOperationsNotFound(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: roads.ErrUnknownRoad}, nil), http.MethodGet, "/v1/motorways/A999/parking-options", bearer), 404, "not-found")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: roads.ErrUnknownSituation}, nil), http.MethodGet, "/v1/road-situations/ev-x", bearer), 404, "not-found")
}

func TestRoadInputsAreChecked(t *testing.T) {
	req.Covers(t, "FR-ROAD-001", "NFR-SEC-002")
	h := featureHandler(t, config.Defaults(), everyAnswer(), nil)
	for _, target := range []string{
		"/v1/motorways/C8/conditions", "/v1/motorways/K7864/conditions", "/v1/motorways/L12345/conditions", "/v1/motorways/A%20%208/conditions", "/v1/motorways/A8/conditions?direction=up",
		"/v1/motorways/A8/conditions?kinds=flood", "/v1/motorways/A8/conditions?min_severity=other", "/v1/motorways/A8/conditions?limit=0",
		"/v1/road-conditions", "/v1/road-conditions?at=48,11&road_class=lane", "/v1/road-situations/ev%01one",
	} {
		assertProblem(t, do(t, h, http.MethodGet, target, bearer), 400, "invalid-parameter")
	}
}

func TestMotorwayReferencesAreNormalised(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	f := everyAnswer()
	h := featureHandler(t, config.Defaults(), f, nil)
	for _, target := range []string{"/v1/motorways/A08/conditions", "/v1/motorways/a%20008/conditions", "/v1/motorways/A8/conditions"} {
		f.gotRoad = roads.CorridorQuery{}
		if w := do(t, h, http.MethodGet, target, bearer); w.Code != http.StatusOK || f.gotRoad.Road != "A8" {
			t.Errorf("%s: status %d, asked %q", target, w.Code, f.gotRoad.Road)
		}
	}
	// G6: a Land road is read too.
	for target, want := range map[string]string{"/v1/motorways/l%201025/conditions": "L1025", "/v1/motorways/S296/conditions": "S296", "/v1/motorways/b6/conditions": "B6"} {
		f.gotRoad = roads.CorridorQuery{}
		if w := do(t, h, http.MethodGet, target, bearer); w.Code != http.StatusOK || f.gotRoad.Road != want {
			t.Errorf("%s: status %d, asked %q", target, w.Code, f.gotRoad.Road)
		}
	}
	// The path pattern admits only what ParseAnyRoad reads; Resolve refuses
	// the rest on its own all the same.
	in := &httpapi.MotorwayInput{Road: "C8"}
	if errs := in.Resolve(nil); len(errs) != 1 {
		t.Errorf("C8 resolved: %v", errs)
	}
}

// TestTheLampEnumerationsAreTheDomains: the served document's lamp and
// lampReason enumerations of both conditions answers are the domain's lists,
// in the domain's order, which is the platform's order of the reasons.
func TestTheLampEnumerationsAreTheDomains(t *testing.T) {
	req.Covers(t, "FR-ROAD-004", "FR-SVC-005")
	w := defaultDocument(t)
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]struct {
					Enum []any `json:"enum"`
				} `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	reasons := []any{}
	for _, r := range roads.Reasons {
		reasons = append(reasons, string(r))
	}
	lamps := []any{}
	for _, l := range roads.Lamps {
		lamps = append(lamps, string(l))
	}
	for _, name := range []string{"MotorwayData", "RoadConditionsData"} {
		p := doc.Components.Schemas[name].Properties
		if got := slices.DeleteFunc(slices.Clone(p["lampReason"].Enum), func(v any) bool { return v == nil }); !slices.Equal(got, reasons) {
			t.Errorf("%s.lampReason %v, want %v", name, got, reasons)
		}
		if !slices.Equal(p["lamp"].Enum, lamps) {
			t.Errorf("%s.lamp %v, want %v", name, p["lamp"].Enum, lamps)
		}
	}
}

func TestConditionsWindow(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	f := everyAnswer()
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/motorways/A8/conditions?horizon_days=3", bearer)
	if w.Code != http.StatusOK || !f.gotRoad.From.Equal(fixedNow) || !f.gotRoad.Until.Equal(fixedNow.Add(72*time.Hour+time.Minute)) { // three days after the step's end
		t.Fatalf("horizon: %d %+v", w.Code, f.gotRoad.Filter)
	}
	q, _ := meta(t, decode(t, w))["query"].(map[string]any)
	if q["windowFrom"] != "2026-03-29T01:30:00Z" || q["windowUntil"] != "2026-04-01T01:31:00Z" {
		t.Errorf("query %v", q)
	}
	w = do(t, h, http.MethodGet, "/v1/road-conditions?at=52.52,13.405&from=2026-04-01&to=2026-04-02", bearer)
	if w.Code != http.StatusOK || !f.gotArea.From.Equal(time.Date(2026, 3, 31, 22, 0, 0, 0, time.UTC)) || !f.gotArea.Until.Equal(time.Date(2026, 4, 2, 22, 0, 0, 0, time.UTC)) {
		t.Fatalf("days: %d %+v", w.Code, f.gotArea.Filter)
	}
	if w = do(t, h, http.MethodGet, "/v1/road-conditions?at=52.52,13.405", bearer); w.Code != http.StatusOK || !f.gotArea.Until.IsZero() {
		t.Errorf("no window: %d %+v", w.Code, f.gotArea.Filter)
	}
	for _, target := range []string{"/v1/motorways/A8/conditions?horizon_days=2&from=2026-04-01", "/v1/road-conditions?at=52.52,13.405&from=2026-04-02&to=2026-04-01"} {
		if w := do(t, h, http.MethodGet, target, bearer); w.Code != http.StatusUnprocessableEntity && w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", target, w.Code)
		}
	}
}

func TestMotorwayConditionsCursor(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	f := everyAnswer()
	f.conditions.HasMore = true
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/motorways/A8/conditions?limit=1&cursor=4", bearer)
	page, _ := meta(t, decode(t, w))["page"].(map[string]any)
	if w.Code != http.StatusOK || f.gotRoad.Offset != 4 || page["nextCursor"] != "6" || page["hasMore"] != true {
		t.Fatalf("%d, offset %d, page %v", w.Code, f.gotRoad.Offset, page)
	}
	f.conditions.HasMore = false
	page, _ = meta(t, decode(t, do(t, h, http.MethodGet, "/v1/motorways/A8/conditions", bearer)))["page"].(map[string]any)
	if f.gotRoad.Offset != 0 || page["nextCursor"] != nil {
		t.Errorf("the last page: offset %d, page %v", f.gotRoad.Offset, page)
	}
}

// TestAnUnregisteredRoadAnswersItsCoverage (G6): a road the register does
// not hold answers 200 with data.coverage (its class and the families read
// that hold a situation on a road of that class), never 404; a registered
// road's coverage is null.
func TestAnUnregisteredRoadAnswersItsCoverage(t *testing.T) {
	req.Covers(t, "FR-ROAD-001", "FR-ROAD-003")
	f := everyAnswer()
	f.conditions.Road = &roads.Road{Ref: "L1025", Class: roads.ClassState, States: []string{}}
	f.conditions.Covering = []string{"roadworks_ni"}
	f.conditions.Items = nil
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/motorways/L1025/conditions?from=2026-07-01&to=2026-07-08", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	data, _ := decode(t, w)["data"].(map[string]any)
	cov, _ := data["coverage"].(map[string]any)
	if cov == nil || cov["registered"] != false || cov["roadType"] != "state" || !reflect.DeepEqual(cov["families"], []any{"roadworks_ni"}) {
		t.Errorf("coverage %v", data["coverage"])
	}
	if sits, ok := data["situations"].([]any); !ok || len(sits) != 0 {
		t.Errorf("situations %v", data["situations"])
	}
	f.conditions.Covering = nil
	f.conditions.Road = &roads.Road{Ref: "A8", Class: roads.ClassMotorway}
	w = do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/motorways/A8/conditions", bearer)
	if data, _ := decode(t, w)["data"].(map[string]any); w.Code != http.StatusOK || data["coverage"] != nil {
		t.Errorf("registered road: status %d, coverage %v", w.Code, data["coverage"])
	}
}

// Every road status form states each attributed source's Stand, judged at
// the answer's instant.
func TestRoadAnswersStateTheSourcesStand(t *testing.T) {
	req.Covers(t, "FR-ROAD-002")
	f := everyAnswer()
	iv := 60.0
	changed := fixedNow.Add(-time.Hour)
	f.conditions.Stamps = []roads.Stamp{
		{Family: "src-a", CheckedAt: fixedNow.Add(-time.Minute), UnchangedSince: &changed, IntervalS: &iv},
		{Family: "src-b", CheckedAt: fixedNow.Add(-10 * time.Minute), IntervalS: &iv},
	}
	for _, path := range []string{"/v1/motorways/A8/conditions", "/v1/road-conditions?at=48.1,11.6", "/v1/states/09/road-conditions"} {
		if path != "/v1/motorways/A8/conditions" {
			f.conditions.Road = nil
		}
		w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, path, bearer)
		d, _ := decode(t, w)["data"].(map[string]any)
		st, _ := d["sourceStamps"].([]any)
		if len(st) != 2 {
			t.Fatalf("%s: %d %v", path, w.Code, d["sourceStamps"])
		}
		a, _ := st[0].(map[string]any)
		b, _ := st[1].(map[string]any)
		if a["family"] != "src-a" || a["lastCheckedAt"] != "2026-03-29T01:29:00Z" || a["unchangedSince"] != "2026-03-29T00:30:00Z" || a["possiblyStale"] != false ||
			b["unchangedSince"] != nil || b["possiblyStale"] != true {
			t.Errorf("%s: %v", path, st)
		}
	}
}

// A situation two publishers state names the other beside its own family;
// one that a single family states says nothing of another.
func TestASituationNamesTheOtherPublishers(t *testing.T) {
	req.Covers(t, "FR-ROAD-001", "SEC-030")
	f := everyAnswer()
	f.conditions.Items = []roads.Situation{closure(), closure()}
	f.conditions.Items[0].AlsoFrom = []string{"src-beta-roads"}
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/motorways/A8/conditions", bearer)
	data, _ := decode(t, w)["data"].(map[string]any)
	sits, _ := data["situations"].([]any)
	if len(sits) != 2 {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	s0, _ := sits[0].(map[string]any)
	s1, _ := sits[1].(map[string]any)
	if also, _ := s0["alsoFrom"].([]any); len(also) != 1 || also[0] != "src-beta-roads" || s0["sourceFamily"] != "src-alpha-roads" {
		t.Errorf("two publishers: %v beside %v", s0["alsoFrom"], s0["sourceFamily"])
	}
	if v, has := s1["alsoFrom"]; has {
		t.Errorf("one publisher: %v", v)
	}
}

// A city roadwork answers its place and the parties whose names are
// reviewed, near a position and in the place's cards; a situation without
// them has neither field, and a name left out leaves no trace.
func TestACityRoadworkNamesItsPlaceAndParties(t *testing.T) {
	req.Covers(t, "FR-ROAD-006", "SEC-030")
	f := everyAnswer()
	f.conditions.Road = nil
	f.conditions.Items = []roads.Situation{closure(), closure()}
	v := &f.conditions.Items[0]
	v.PlaceText, v.WorksUnlisted = new("Musterstraße 1-5"), 1
	v.Works = []roads.WorksParty{{Role: roads.WorksClient, Name: "Stadt Musterstadt", Kind: roads.WorksPublic}, {Role: roads.WorksContractor, Name: "Muster Bau GmbH", Kind: roads.WorksCompany}}
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/road-conditions?at=48.1,11.6", bearer)
	data, _ := decode(t, w)["data"].(map[string]any)
	sits, _ := data["situations"].([]any)
	if len(sits) != 2 {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	s0, _ := sits[0].(map[string]any)
	s1, _ := sits[1].(map[string]any)
	want := []any{
		map[string]any{"role": "client", "name": "Stadt Musterstadt", "kind": "public"},
		map[string]any{"role": "contractor", "name": "Muster Bau GmbH", "kind": "company"},
	}
	if s0["place"] != "Musterstraße 1-5" || !reflect.DeepEqual(s0["works"], want) {
		t.Errorf("place %v, works %v", s0["place"], s0["works"])
	}
	_, place := s1["place"]
	_, works := s1["works"]
	if place || works || strings.Contains(strings.ToLower(w.Body.String()), "unlisted") {
		t.Errorf("a situation without them: %v", s1)
	}
}

// A roadwork answers what its publisher states of the road, null for what it
// does not; a situation without any has no such object.
func TestARoadworkAnswersItsPublishersFacts(t *testing.T) {
	req.Covers(t, "FR-ROAD-006")
	f := everyAnswer()
	f.conditions.Road = nil
	f.conditions.Items = []roads.Situation{closure(), closure(), closure()}
	f.conditions.Items[0].WorkFacts = &roads.WorkFacts{RemainingWidthM: new(3.0), MaxWeightT: new(3.5), SpeedLimitKmh: new(30), Hours: new("Mo-Fr 6:00-18:00"), HoursTranslation: &translation.Result{State: translation.Done, Lang: "en", Text: "Mon-Fri 6:00-18:00"},
		From: new("Ahornweg"), To: new("Birkenweg"), Closed: []roads.ClosedPath{roads.PathFootway}, Explanation: new("Neue Rohre."), ExplanationTranslation: &translation.Result{State: translation.Pending, Lang: "en"}, Page: new("https://example.org/7")}
	f.conditions.Items[1].WorkFacts = &roads.WorkFacts{MaxWeightT: new(30.0)}
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/road-conditions?at=48.1,11.6", bearer)
	data, _ := decode(t, w)["data"].(map[string]any)
	sits, _ := data["situations"].([]any)
	if len(sits) != 3 {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	of := func(i int) map[string]any {
		s, _ := sits[i].(map[string]any)
		v, _ := s["workFacts"].(map[string]any)
		return v
	}
	all := of(0)
	hours, _ := all["hoursTextTranslation"].(map[string]any)
	why, _ := all["explanationTranslation"].(map[string]any)
	if hours["text"] != "Mon-Fri 6:00-18:00" || why["state"] != "pending" {
		t.Errorf("translated %v, %v", hours, why)
	}
	delete(all, "hoursTextTranslation")
	delete(all, "explanationTranslation")
	if want := map[string]any{"remainingWidthM": 3.0, "maxWeightT": 3.5, "speedLimitKmh": 30.0, "hoursText": "Mo-Fr 6:00-18:00", "from": "Ahornweg", "to": "Birkenweg",
		"closedPaths": []any{"footway"}, "explanation": "Neue Rohre.", "publisherPage": "https://example.org/7"}; !reflect.DeepEqual(all, want) {
		t.Errorf("%v, want %v", all, want)
	}
	if want := map[string]any{"remainingWidthM": nil, "maxWeightT": 30.0, "speedLimitKmh": nil, "hoursText": nil, "from": nil, "to": nil, "closedPaths": nil, "explanation": nil, "publisherPage": nil}; !reflect.DeepEqual(of(1), want) {
		t.Errorf("%v, want %v", of(1), want)
	}
	if of(2) != nil {
		t.Errorf("a situation without them: %v", of(2))
	}
}

// A work told once answers each of its sections with what differs between
// them, and the read is asked for sections as far apart as the settings say
// (#546).
func TestAWorkAnswersItsSections(t *testing.T) {
	req.Covers(t, "FR-ROAD-006")
	f := everyAnswer()
	f.conditions.Road = nil
	work := closure()
	section := func(id string, shut, total, length *int) roads.Situation {
		v := closure()
		v.ID, v.LanesClosed, v.LanesTotal, v.LengthM, v.PlaceText, v.WorkFacts = "roadworks:a:"+id, shut, total, length, new("L 1"), nil
		v.DistanceM = new(40)
		return v
	}
	work.Sections = []roads.Situation{section("1", new(1), new(1), new(761)), section("2", nil, nil, nil)}
	work.Sections[1].WorkFacts = &roads.WorkFacts{MaxWeightT: new(7.5)}
	work.Sections[1].Works = []roads.WorksParty{{Role: roads.WorksClient, Name: "Stadtwerke", Kind: roads.WorksCompany}}
	alone := closure()
	f.conditions.Items = []roads.Situation{work, alone}
	cfg := config.Defaults()
	cfg.Roads.WorkSectionsM = 250
	w := do(t, featureHandler(t, cfg, f, nil), http.MethodGet, "/v1/road-conditions?at=48.1,11.6", bearer)
	data, _ := decode(t, w)["data"].(map[string]any)
	sits, _ := data["situations"].([]any)
	if len(sits) != 2 || f.gotArea.SectionsM != 250 {
		t.Fatalf("status %d, asked %d m: %s", w.Code, f.gotArea.SectionsM, w.Body)
	}
	one, _ := sits[0].(map[string]any)
	sections, _ := one["sections"].([]any)
	if len(sections) != 2 {
		t.Fatalf("sections %v", one["sections"])
	}
	a, _ := sections[0].(map[string]any)
	b, _ := sections[1].(map[string]any)
	if a["id"] != "roadworks:a:1" || a["lengthM"] != 761.0 || a["distanceM"] != 40.0 || a["place"] != "L 1" || !reflect.DeepEqual(a["lanes"], map[string]any{"closed": 1.0, "total": 1.0}) || a["location"] == nil || a["validity"] == nil {
		t.Errorf("the first section: %v", a)
	}
	facts, _ := b["workFacts"].(map[string]any)
	if lanes, ok := b["lanes"]; !ok || lanes != nil || b["lengthM"] != nil || facts["maxWeightT"] != 7.5 || a["works"] != nil ||
		!reflect.DeepEqual(b["works"], []any{map[string]any{"role": "client", "name": "Stadtwerke", "kind": "company"}}) {
		t.Errorf("the second section: %v", b)
	}
	other, _ := sits[1].(map[string]any)
	if _, ok := other["sections"]; ok {
		t.Errorf("a work of one row: %v", other)
	}
}
