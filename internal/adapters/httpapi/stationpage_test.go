package httpapi_test

import (
	"net/http"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func pageAnswer() features.StationPage {
	at := fixedNow
	slug, land, line := "hamburg-hbf", "Hamburg", "RE1"
	secs := map[string]features.PageSection{}
	for _, id := range features.PageSections {
		secs[id] = features.PageSection{At: &at, Sources: []string{"src-alpha-transit"}}
	}
	secs["lifts"] = features.PageSection{}
	return features.StationPage{
		Meta: features.Answer[struct{}]{Families: []provenance.Family{transitFamily}, At: fixedNow},
		Record: transit.StationRecord{StationNo: "2514", Name: "Hamburg Hbf", DS100: sp("AH"), IFOPT: sp("de:02000:100"), Slug: &slug, Land: &land, At: &geo.Point{Lat: 53.55, Lon: 10.01},
			Flags: []string{"wifi"}},
		Sections: secs,
		Ampel: transit.RailAmpel{Lamp: "yellow", Trips: 3, Reasons: []transit.RailReason{{Kind: "alert", Lamp: "yellow", N: 1}},
			Lines: []transit.RailLine{{Line: "RE1", Lamp: "yellow", Trips: 3, Reasons: []transit.RailReason{{Kind: "alert", Lamp: "yellow", N: 1}}}}},
		StepFree:   []transit.StepFreePlatform{{Tracks: []string{"1"}, Lift: "ok"}},
		Blocked:    []transit.StepFreePlatform{},
		Lifts:      []transit.Facility{{ID: "e1", Kind: "elevator", State: "active"}},
		Platforms:  []transit.StationPlatforms{{StepFreeCounts: map[string]int{"yes": 1}, Platforms: []transit.Platform{{Tracks: []string{"1"}}}}},
		Departures: []transit.Departure{{JourneyID: "j", Line: &line, Mode: "rail", PlannedAt: fixedNow, Family: "src-alpha-transit"}},
		Alerts:     []transit.StationAlert{{Header: "Bauarbeiten", Lines: []string{"RE1"}, AtStation: true}},
	}
}

func TestStationPageAnswer(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-001")
	f := everyAnswer()
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/stations/8002549/page?lang=en", bearer)
	if w.Code != http.StatusOK || f.gotPage != (features.StationPageQuery{StationID: "8002549", Departures: 10}) {
		t.Fatalf("%d %+v: %s", w.Code, f.gotPage, w.Body)
	}
	data, _ := decode(t, w)["data"].(map[string]any)
	secs, _ := data["sections"].([]any)
	if data["pageUrl"] != "https://viafrei.de/en/station/hamburg-hbf" || len(secs) != 8 {
		t.Fatalf("data %v", data)
	}
	ids := ""
	for _, s := range secs {
		ids += s.(map[string]any)["id"].(string) + " "
	}
	if ids != "header rail_ampel step_free_now lifts platforms departures service_alerts parking_charging " {
		t.Errorf("order %s", ids)
	}
	h0 := secs[0].(map[string]any)["header"].(map[string]any)
	l3 := secs[3].(map[string]any)
	if h0["land"] != "Hamburg" || h0["ds100"] != "AH" || h0["ifopt"] != "de:02000:100" || l3["asOf"] != nil || secs[7].(map[string]any)["facilities"].(map[string]any)["location"] == nil {
		t.Errorf("sections %v", secs)
	}
	f.page.Record.Land = sp("Bayern")
	data, _ = decode(t, do(t, h, http.MethodGet, "/v1/stations/8002549/page?departures=50&lang=en", bearer))["data"].(map[string]any)
	if land := data["sections"].([]any)[0].(map[string]any)["header"].(map[string]any)["land"]; land != "Bavaria" || f.gotPage.Departures != 50 {
		t.Errorf("land %v", land)
	}
	f.page.Record.At = nil
	data, _ = decode(t, do(t, h, http.MethodGet, "/v1/stations/8002549/page", bearer))["data"].(map[string]any)
	if land := data["sections"].([]any)[0].(map[string]any)["header"].(map[string]any)["land"]; land != "Bayern" || data["pageUrl"] != "https://viafrei.de/de/station/hamburg-hbf" {
		t.Errorf("de %v", data)
	}
	for _, q := range []string{"departures=0", "departures=51"} {
		assertProblem(t, do(t, h, http.MethodGet, "/v1/stations/8002549/page?"+q, bearer), 400, "invalid-parameter")
	}
	f.page.Record.Land = nil
	data, _ = decode(t, do(t, h, http.MethodGet, "/v1/stations/8002549/page?lang=en", bearer))["data"].(map[string]any)
	if land := data["sections"].([]any)[0].(map[string]any)["header"].(map[string]any)["land"]; land != nil {
		t.Errorf("no land %v", land)
	}
	// A stop the register does not hold: no register number or slug, its
	// page under the station that lists it, or none.
	f.page.Stop, f.page.Record.StationNo, f.page.Record.Slug = true, "", nil
	f.page.Link = &transit.StopLink{Slug: "jungfernstieg", Key: "de-02000-11950-1-119004"}
	data, _ = decode(t, do(t, h, http.MethodGet, "/v1/stations/1:de:02000:11950:1:119004/page?lang=en", bearer))["data"].(map[string]any)
	h0 = data["sections"].([]any)[0].(map[string]any)["header"].(map[string]any)
	if data["pageUrl"] != "https://viafrei.de/en/station/jungfernstieg/stop/de-02000-11950-1-119004" || h0["stationNo"] != nil || h0["slug"] != nil ||
		h0["ds100"] != nil || h0["ifopt"] != nil {
		t.Errorf("stop %v", data)
	}
	f.page.Link = nil
	data, _ = decode(t, do(t, h, http.MethodGet, "/v1/stations/1:de:02000:11003:2:110032/page", bearer))["data"].(map[string]any)
	if v, ok := data["pageUrl"]; !ok || v != nil {
		t.Errorf("no station lists it %v", data)
	}
	f.pageErr = transit.ErrNotFound
	assertProblem(t, do(t, h, http.MethodGet, "/v1/stations/x/page", bearer), 404, "not-found")
	f.pageErr = errFake
	if w := do(t, h, http.MethodGet, "/v1/stations/x/page", bearer); w.Code < 500 {
		t.Errorf("failure %d", w.Code)
	}
}

// TestAnOSMDecidedStationPageStatesTheODbLOffer: a station whose page exists
// only because of the OpenStreetMap match names OpenStreetMap among its ODbL
// databases and states the share-alike offer in the language asked, as
// today's sources card does; every other station names none and no offer.
func TestAnOSMDecidedStationPageStatesTheODbLOffer(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-001")
	f := everyAnswer()
	h := featureHandler(t, config.Defaults(), f, nil)
	data, _ := decode(t, do(t, h, http.MethodGet, "/v1/stations/8002549/page", bearer))["data"].(map[string]any)
	if dbs, ok := data["odblDatabases"].([]any); !ok || len(dbs) != 0 || data["odblOffer"] != nil {
		t.Errorf("a register station: %v %v", data["odblDatabases"], data["odblOffer"])
	}
	f.page.Record.OSMDecided = true
	for lang, want := range map[string]string{
		"de": "Die Zuordnung der Haltestellen zu unterirdischen Stationen aus OpenStreetMap bieten wir als vollständige, maschinenlesbare Kopie (CSV) unter der ODbL 1.0 kostenlos auf Anfrage an; Kontakt im Impressum.",
		"en": "We offer the matching of stops to underground stations from OpenStreetMap as a complete machine-readable copy (CSV) under ODbL 1.0, free of charge on request; contact in the Impressum.",
	} {
		data, _ = decode(t, do(t, h, http.MethodGet, "/v1/stations/8002549/page?lang="+lang, bearer))["data"].(map[string]any)
		dbs, _ := data["odblDatabases"].([]any)
		if len(dbs) != 1 || dbs[0] != "OpenStreetMap" || data["odblOffer"] != want {
			t.Errorf("%s: %v %v", lang, dbs, data["odblOffer"])
		}
	}
}
