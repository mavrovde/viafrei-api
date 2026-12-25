package httpapi_test

import (
	"bytes"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

// What lies along a motorway: each part asked with its own outcome, the
// webcams with their location, distance and junction; a part not asked is
// null, a failed part is logged, a withheld one is named a partial answer.
func TestTheMotorwayAlongAnswersEachPart(t *testing.T) {
	checked := time.Date(2026, 12, 6, 9, 0, 0, 0, time.FixedZone("CET", 3600))
	j := roads.Junction{ID: "58:1:1", Name: "Moorfleet", Kind: "junction", Lat: 53.5, Lon: 10.1}
	f := &fakeFeatures{mwAlong: features.AlongAnswer{Road: "A1", Webcams: &roads.Webcams{Outcome: roads.OutcomeOK, CheckedAt: &checked, Items: []roads.Webcam{
		{WebcamRow: roads.WebcamRow{Family: "hh_verkehrskameras", ID: "c1", Label: "A1 Moorfleet", Location: geo.Point{Lat: 53.5000012, Lon: 10.1}, DistanceM: 12.5}, Junction: &j},
		{WebcamRow: roads.WebcamRow{Family: "hh_verkehrskameras", ID: "c2", Label: "A1 Elbbrücken", Location: geo.Point{Lat: 53.53, Lon: 10.03}, DistanceM: 401.2}},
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
	if d["road"] != "A1" || wc["outcome"] != "ok" || wc["lastChecked"] != "2026-12-06T08:00:00Z" || wc["viewOn"] != "https://geoportal-hamburg.de/verkehrsportal/" {
		t.Errorf("webcams %v", wc)
	}
	if c1["id"] != "c1" || c1["label"] != "A1 Moorfleet" || c1["distanceM"] != 13.0 || c1["junction"].(map[string]any)["name"] != "Moorfleet" ||
		c1["location"].(map[string]any)["lon"] != 10.1 || c1["viewOn"] != wc["viewOn"] || c2["junction"] != nil || c2["distanceM"] != 401.0 {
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
	if wc["outcome"] != "withheld" || wc["lastChecked"] != nil || len(wc["items"].([]any)) != 0 || len(warn) != 1 || warn[0].(map[string]any)["code"] != "withheld" {
		t.Errorf("withheld %v %v", wc, warn)
	}
	unknown := featureHandler(t, config.Defaults(), &fakeFeatures{err: roads.ErrUnknownRoad}, nil)
	assertProblem(t, do(t, unknown, http.MethodGet, "/v1/motorways/A999/along", bearer), 404, "not-found")
	assertProblem(t, do(t, h, http.MethodGet, "/v1/motorways/A1/along?needs=weather", bearer), 400, "invalid-parameter")
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/motorways/A1/along", bearer), 404, "feature-disabled")
	// no source of cameras names a page to look through them: no part, never one without its address
	defer answers.Use(answers.Use(answerseed.Set(answers.Registered{Source: "hh_verkehrskameras", Rows: []string{access.RowsWebcam}})))
	if d = decode(t, do(t, h, http.MethodGet, "/v1/motorways/A1/along", bearer))["data"].(map[string]any); d["webcams"] != nil {
		t.Errorf("no page to view them on: %v", d["webcams"])
	}
}

// The messages and the bridges: each message with its families, words,
// window in UTC, point and junction, a title-less one null; the signed
// detours, the police sight; each bridge's state.
func TestTheMotorwayAlongAnswersTheMessagesAndBridges(t *testing.T) {
	since := time.Date(2026, 12, 6, 9, 0, 0, 0, time.FixedZone("CET", 3600))
	delay, place, via := 600, "A7 Hamburg", "B10, A7"
	j := roads.Junction{ID: "58:1:1", Name: "Moorfleet", Kind: "junction", Lat: 53.5, Lon: 10.1}
	at := geo.Point{Lat: 53.5, Lon: 10.1}
	f := &fakeFeatures{mwAlong: features.AlongAnswer{Road: "A7",
		Messages: &roads.Messages{Outcome: roads.OutcomeOK, ToldByLand: 2, Truncated: true,
			Items: []roads.AlongMessage{
				{Kind: "accident", Family: "nms_events", Author: "polizei_hamburg_lms", Credits: []string{"nms_events", "polizei_hamburg_lms"}, Title: "Unfall",
					Place: &place, DelayS: &delay, Since: &since, BothDirections: true, Copies: 2, At: &at, Junction: &j},
				{Kind: "roadworks", Family: "traffic_sh", Author: "traffic_sh", Credits: []string{"traffic_sh"}, Copies: 1},
			},
			Detours: []roads.Detour{{Family: "detours_nrw", Title: "Umleitung", Via: &via, VehiclesOnly: true, At: &at}, {Family: "detours_nrw"}},
			Sight:   []roads.PoliceSight{{Land: "02", Sight: "fresh"}},
		},
		Bridges: &roads.Bridges{Outcome: roads.OutcomeOK, Items: []roads.Bridge{{Family: "bridges_sh", Name: "Rader Hochbrücke", State: "restricted", Text: "Windwarnung", At: &at, Junction: &j},
			{Family: "bridges_sh", Name: roads.BridgeWord, NameBy: roads.HeadlineByViaFrei, State: "closed"}}},
	}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/motorways/A7/along?needs=messages,bridges", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	d := decode(t, w)["data"].(map[string]any)
	m := d["messages"].(map[string]any)
	items := m["items"].([]any)
	first, second := items[0].(map[string]any), items[1].(map[string]any)
	if m["outcome"] != "ok" || m["toldByLand"] != 2.0 || m["truncated"] != true || d["webcams"] != nil {
		t.Errorf("messages %v", m)
	}
	if first["sourceFamily"] != "nms_events" || first["authorFamily"] != "polizei_hamburg_lms" || len(first["creditedFamilies"].([]any)) != 2 || first["title"] != "Unfall" ||
		first["place"] != "A7 Hamburg" || first["detail"] != nil || first["delaySeconds"] != 600.0 || first["since"] != "2026-12-06T08:00:00Z" || first["until"] != nil ||
		first["bothDirections"] != true || first["copies"] != 2.0 || first["junction"].(map[string]any)["name"] != "Moorfleet" || first["location"].(map[string]any)["lat"] != 53.5 {
		t.Errorf("first %v", first)
	}
	if second["title"] != nil || second["location"] != nil || second["junction"] != nil {
		t.Errorf("second %v", second)
	}
	dt := m["detours"].([]any)
	if d0, d1 := dt[0].(map[string]any), dt[1].(map[string]any); d0["via"] != "B10, A7" || d0["vehiclesOnly"] != true || d0["title"] != "Umleitung" || d0["junction"] != nil ||
		d0["location"] == nil || d1["title"] != nil || d1["location"] != nil {
		t.Errorf("detours %v", dt)
	}
	if s := m["policeSight"].([]any)[0].(map[string]any); s["land"] != "02" || s["sight"] != "fresh" {
		t.Errorf("sight %v", s)
	}
	b := d["bridges"].(map[string]any)
	bi := b["items"].([]any)[0].(map[string]any)
	if b["outcome"] != "ok" || bi["name"] != "Rader Hochbrücke" || bi["state"] != "restricted" || bi["text"] != "Windwarnung" || bi["junction"] == nil || bi["nameBy"] != nil || b["items"].([]any)[1].(map[string]any)["nameBy"] != "viafrei" {
		t.Errorf("bridges %v", b)
	}
	f.mwAlong = features.AlongAnswer{Road: "A7"}
	if d = decode(t, do(t, h, http.MethodGet, "/v1/motorways/A7/along", bearer))["data"].(map[string]any); d["messages"] != nil || d["bridges"] != nil {
		t.Errorf("not asked %v", d)
	}
}

// The borders and the detours parts: each feature with the publisher's
// words and facts, its point nearest the line, its distance rounded to the
// metre and its junction; a part not asked is null.
func TestTheMotorwayAlongAnswersTheBordersAndDetours(t *testing.T) {
	name, class, route := "Pomellen", "Straße", "U 12"
	seen, published := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC), time.Date(2026, 2, 14, 0, 0, 0, 0, time.UTC)
	j := roads.Junction{ID: "58:1:9", Name: "Pomellen", Kind: "junction", Lat: 53.3, Lon: 14.4}
	f := &fakeFeatures{mwAlong: features.AlongAnswer{Road: "A11",
		Borders: &roads.Borders{Outcome: roads.OutcomeOK, BorderLand: true, Items: []roads.ContextItem{{
			ContextRow: roads.ContextRow{Kind: roads.BorderKind, Family: "bb_grenzuebergaenge", ID: "b1", Variant: &class, Name: &name, At: geo.Point{Lat: 53.3, Lon: 14.4}, DistanceM: 40.4, LastSeenAt: seen, ReadAt: seen.Add(time.Hour), ProviderUpdatedAt: &published},
			Junction:   &j}}},
		Detours: &roads.SignedDetours{Outcome: roads.OutcomeOK, Items: []roads.ContextItem{{
			ContextRow: roads.ContextRow{Kind: roads.MotorwayDetourKind, Family: "hh_bedarfsumleitungen", ID: "d1", Name: &route, Facts: map[string]any{"valid_from": "2026-12-01"},
				At: geo.Point{Lat: 53.5, Lon: 10.0}, DistanceM: 299.6, LastSeenAt: seen}}},
			Standing: []roads.StandingDetour{
				{StandingRow: roads.StandingRow{Family: "bw_bedarfsumleitungen", UNumber: "U 86", Direction: &route, FromNo: &class, VersionDate: "2026-10-12"}, FromEnd: &j, Junction: &j},
				{StandingRow: roads.StandingRow{UNumber: "U 87", VersionDate: "2026-10-12"}},
			}},
	}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/motorways/A11/along?needs=borders,detours", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	d := decode(t, w)["data"].(map[string]any)
	b := d["borders"].(map[string]any)
	bi := b["items"].([]any)[0].(map[string]any)
	if b["outcome"] != "ok" || b["borderLand"] != true || bi["sourceFamily"] != "bb_grenzuebergaenge" || bi["name"] != "Pomellen" || bi["variant"] != "Straße" ||
		bi["distanceM"] != 40.0 || bi["junction"].(map[string]any)["name"] != "Pomellen" || bi["publishedSeenAt"] != "2026-12-06T09:00:00Z" ||
		bi["lastReadAt"] != "2026-12-06T10:00:00Z" || bi["providerUpdatedAt"] != "2026-02-14T00:00:00Z" || bi["facts"] != nil {
		t.Errorf("borders %v", b)
	}
	dt := d["detours"].(map[string]any)
	di := dt["items"].([]any)[0].(map[string]any)
	if dt["outcome"] != "ok" || di["name"] != "U 12" || di["distanceM"] != 300.0 || di["junction"] != nil || di["facts"].(map[string]any)["valid_from"] != "2026-12-01" ||
		di["location"].(map[string]any)["lon"] != 10.0 || d["messages"] != nil {
		t.Errorf("detours %v", dt)
	}
	st := dt["standing"].([]any)
	s0, s1 := st[0].(map[string]any), st[1].(map[string]any)
	if s0["sourceFamily"] != "bw_bedarfsumleitungen" || s0["uNumber"] != "U 86" || s0["direction"] != "U 12" || s0["fromNumber"] != "Straße" || s0["versionDate"] != "2026-10-12" ||
		s0["fromJunction"].(map[string]any)["name"] != "Pomellen" || s0["toJunction"] != nil || s0["junction"] == nil || s0["route"] != nil {
		t.Errorf("standing %v", s0)
	}
	if s1["fromJunction"] != nil || s1["junction"] != nil || s1["direction"] != nil {
		t.Errorf("standing unplaced %v", s1)
	}
	f.mwAlong = features.AlongAnswer{Road: "A11"}
	if d = decode(t, do(t, h, http.MethodGet, "/v1/motorways/A11/along", bearer))["data"].(map[string]any); d["borders"] != nil || d["detours"] != nil {
		t.Errorf("not asked %v", d)
	}
}

// The lorry networks part: each network's block counted apart, its
// restrictions and stretches at their junctions, the note and the offer in
// the answer's language; no offer without a block.
func TestTheMotorwayAlongAnswersTheLorryNetworks(t *testing.T) {
	j := roads.Junction{ID: "58:1:9", Name: "Kreuz Ost", Kind: "junction", Lat: 51.2, Lon: 7.1}
	value, sign, lat, lon := 3.8, "265", 51.21, 7.12
	f := &fakeFeatures{mwAlong: features.AlongAnswer{Road: "A1", Lorry: &roads.Lorry{Outcome: roads.OutcomeOK, Credits: []string{"lorry_sevas_nrw"}, Blocks: []roads.LorryBlock{{
		Network: roads.LorryNetwork{Key: "sevas", Publisher: "NRW.Mobidrom (SEVAS)"}, Kinds: []roads.LorryKindCount{{Kind: "height", N: 2}}, Restrictions: 2, PrioritySegments: 4, PriorityRoutes: 1,
		Credits: []string{"lorry_sevas_nrw"}, ODbLDatabases: []string{"SEVAS (NRW.Mobidrom)"}, ItemsLeftOut: 1, Unplaced: 2,
		Items: []roads.LorryRestriction{
			{LorryAlongItem: roads.LorryAlongItem{ID: 42, Family: "lorry_sevas_nrw", Kind: "height", Sign: &sign, Value: &value, Exceptions: []string{"Anlieger frei"}, Lat: &lat, Lon: &lon}, From: &j, To: &j},
			{LorryAlongItem: roads.LorryAlongItem{ID: 43, Family: "lorry_sevas_nrw", Kind: "height"}},
		},
		Stretches: []roads.LorryStretch{{From: &j, At: roads.LatLon{Lat: 51.2, Lon: 7.1}, Sections: 4}},
	}}}}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/motorways/A1/along?needs=lorry_network&lang=en", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	l := decode(t, w)["data"].(map[string]any)["lorryNetwork"].(map[string]any)
	b := l["blocks"].([]any)[0].(map[string]any)
	if l["outcome"] != "ok" || !strings.HasPrefix(l["note"].(string), "For information only") || !strings.Contains(l["odblOffer"].(string), "“SEVAS (NRW.Mobidrom)”") ||
		b["network"] != "sevas" || b["publisher"] != "NRW.Mobidrom (SEVAS)" || b["restrictions"] != 2.0 || b["prioritySegments"] != 4.0 || b["itemsLeftOut"] != 1.0 ||
		b["unplaced"] != 2.0 || b["kinds"].([]any)[0].(map[string]any)["count"] != 2.0 {
		t.Errorf("lorry %v", l)
	}
	items := b["items"].([]any)
	i0, i1 := items[0].(map[string]any), items[1].(map[string]any)
	if i0["id"] != "42" || i0["value"] != 3.8 || i0["sign"] != "265" || i0["additionalSigns"].([]any)[0] != "Anlieger frei" || i0["location"].(map[string]any)["lat"] != 51.21 ||
		i0["junctionFrom"].(map[string]any)["name"] != "Kreuz Ost" || i1["location"] != nil || i1["junctionTo"] != nil || len(i1["additionalSigns"].([]any)) != 0 {
		t.Errorf("items %v", items)
	}
	s := b["stretches"].([]any)[0].(map[string]any)
	if !strings.Contains(s["text"].(string), "not an obligation") || s["sections"] != 4.0 || s["junctionTo"] != nil || s["junctionFrom"] == nil {
		t.Errorf("stretch %v", s)
	}
	f.mwAlong.Lorry = &roads.Lorry{Outcome: roads.OutcomeEmpty, Blocks: []roads.LorryBlock{}, Credits: []string{}}
	l = decode(t, do(t, h, http.MethodGet, "/v1/motorways/A1/along?needs=lorry_network&lang=de", bearer))["data"].(map[string]any)["lorryNetwork"].(map[string]any)
	if l["outcome"] != "empty" || l["odblOffer"] != nil || !strings.HasPrefix(l["note"].(string), "Nur zur Information") {
		t.Errorf("empty %v", l)
	}
}
