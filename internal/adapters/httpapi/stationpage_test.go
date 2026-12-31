package httpapi_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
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
		Ampel: transit.RailAmpel{Lamp: "yellow", Trips: 3, Reasons: []transit.RailReason{{Kind: "alert", Lamp: "yellow", N: 1}, {Kind: "late", Lamp: "yellow", N: 1, Of: 3, Side: "dep"}},
			Lines: []transit.RailLine{{Line: "RE1", Lamp: "yellow", Trips: 3, Reasons: []transit.RailReason{{Kind: "alert", Lamp: "yellow", N: 1}}}}},
		StepFree:   []transit.StepFreePlatform{{Tracks: []string{"1"}, Lift: "ok"}},
		Blocked:    []transit.StepFreePlatform{},
		Lifts:      []transit.Facility{{ID: "e1", Kind: "elevator", State: "active"}},
		Platforms:  []transit.StationPlatforms{{StepFreeCounts: map[string]int{"yes": 1}, Platforms: []transit.Platform{{Tracks: []string{"1"}}}}},
		Departures: []transit.Departure{{JourneyID: "j", Line: &line, Mode: "rail", PlannedAt: fixedNow, Family: "src-alpha-transit"}},
		Alerts:     []transit.StationAlert{{Header: "Bauarbeiten", Lines: []string{"RE1"}, AtStation: true}},
	}
}

// TestAStationStatesItsServices: the facilities it has and those it has not,
// by the closed list; its telephone; and its staffed services with their hours
// now, of which nothing is said once the register lists it no more.
func TestAStationStatesItsServices(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-001")
	f := everyAnswer()
	r := &f.page.Record
	r.Lacks = []string{"parking"}
	r.ReadService(sp("040/5550100"), sp("Nur nach Voranmeldung"), []byte(`{"hours": {"sunday1": ["06:00", "22:00"]}, "staffOnSite": false, "meetingPoint": "Reisezentrum"}`),
		[]byte(`{"sunday": ["00:00", "23:59"], "monday": ["06:00", "22:00"], "holiday": ["06:00", "22:00"]}`), nil)
	h := featureHandler(t, config.Defaults(), f, nil)
	ask := func() string {
		t.Helper()
		return do(t, h, http.MethodGet, "/v1/stations/8002549/page", bearer).Body.String()
	}
	// fixedNow is half past three on Sunday, 29 March 2026
	for _, want := range []string{
		`"flags":["wifi"],"facilities":[{"facility":"parking","present":false},{"facility":"wifi","present":true}],"servicePhone":"040/5550100","mobilityService":"Nur nach Voranmeldung"`,
		`{"service":"information_desk","onSite":null,"meetingPoint":null,"openingState":"open","openUntil":"2026-03-29T22:00:00Z","opensAt":null,"openingHours":{"alwaysOpen":false,` +
			`"times":[{"weekdays":["monday"],"publicHolidays":true,"from":"06:00","to":"22:00"},{"weekdays":["sunday"],"publicHolidays":false,"from":"00:00","to":"24:00"}],"publicHolidays":"stated","exceptions":[],`,
		`{"service":"mobility_service","onSite":false,"meetingPoint":"Reisezentrum","openingState":"closed","openUntil":null,"opensAt":"2026-03-29T04:00:00Z"`,
	} {
		if body := ask(); !strings.Contains(body, want) {
			t.Errorf("lacks %s: %s", want, body)
		}
	}
	r.LastReported = &fixedNow
	if body := ask(); strings.Count(body, `"openingState":"unknown","openUntil":null,"opensAt":null,"openingHours":{`) != 2 {
		t.Errorf("a station the register lists no more: %s", body)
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
	// a figure of trains says which it counts; an alert counts neither side
	for _, want := range []string{`{"kind":"alert","lamp":"yellow","n":1}`, `{"kind":"late","lamp":"yellow","n":1,"of":3,"side":"dep"}`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("no reason %s in %s", want, w.Body)
		}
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
	// A closed station's page is not found, then gone; neither answer is
	// kept, so a station open again is answered at the next ask.
	for _, c := range []struct {
		err    error
		status int
		slug   string
	}{{transit.ErrNotFound, 404, "not-found"}, {transit.ErrGone, 410, "gone"}} {
		f.pageErr = c.err
		w := do(t, h, http.MethodGet, "/v1/stations/x/page", bearer)
		assertProblem(t, w, c.status, c.slug)
		if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("a %d may be kept: %q", c.status, cc)
		}
	}
	f.pageErr = nil
	if w := do(t, h, http.MethodGet, "/v1/stations/x/page", bearer); w.Code != http.StatusOK {
		t.Errorf("open again: %d", w.Code)
	}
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

// TestAPageNamesWhereItsPointLiesAsDescribeLocationDoes: a station's page
// and a charging site's carry the description of their point in
// describeLocation's data shape, asked at the record's point, its families
// credited beside the page's and its partial the page's; a page with no
// point, or a key the description is not answered for, carries none, and a
// failed description fails the page.
func TestAPageNamesWhereItsPointLiesAsDescribeLocationDoes(t *testing.T) {
	kreis := "Köln"
	where := &features.LocationAnswer{Location: places.Location{
		Gemeinde: &places.Gemeinde{Name: "Köln", Code: "05315000", Inside: true, Kreis: &kreis, Family: "bkg_gvisys"},
	}, Meta: features.Answer[struct{}]{Partial: true}}
	gvisys := []provenance.Family{{Source: access.Source{Family: "bkg_gvisys", AttributionText: "BKG", Licence: "dl-de/by-2-0", LicenceURL: "https://www.govdata.de/dl-de/by-2-0"}}}
	for _, path := range []string{"/v1/stations/8002549/page", "/v1/charging-options/cs-01-0000"} {
		t.Run(path, func(t *testing.T) {
			f := everyAnswer()
			h := featureHandler(t, config.Defaults(), f, nil)
			body := decode(t, do(t, h, http.MethodGet, path, bearer))
			data, _ := body["data"].(map[string]any)
			if _, ok := data["whereabouts"]; ok || f.gotPageAt == nil || strings.Contains(fmt.Sprint(body["meta"]), "code:partial") || strings.Contains(fmt.Sprint(body["meta"]), "code:withheld") {
				t.Fatalf("none answered, asked %v: %v %v", f.gotPageAt, data["whereabouts"], body["meta"])
			}
			f.pageLocation, f.pageLocationFams = where, gvisys
			want := f.charging.Items[0].Location
			if strings.Contains(path, "stations") {
				want = *f.page.Record.At
			}
			w := do(t, h, http.MethodGet, path, bearer)
			body = decode(t, w)
			data, _ = body["data"].(map[string]any)
			raw, _ := json.Marshal(httpapi.LocationData{Gemeinde: &httpapi.LocationGemeinde{Name: "Köln", Code: "05315000", Inside: true, Kreis: &kreis, SourceFamily: "bkg_gvisys"}})
			var shape any
			_ = json.Unmarshal(raw, &shape)
			got := fmt.Sprint(data["whereabouts"])
			if w.Code != http.StatusOK || got != fmt.Sprint(shape) || *f.gotPageAt != want {
				t.Fatalf("%d, asked %v: %s, want %v", w.Code, f.gotPageAt, got, shape)
			}
			if m := fmt.Sprint(body["meta"]); !strings.Contains(m, "family:bkg_gvisys") || !strings.Contains(m, "code:withheld") || strings.Contains(m, "code:partial") {
				t.Errorf("the description's family or partial: %s", m)
			}
			// A failed description leaves the block out and the page
			// standing, partial with its own warning, the page's families
			// credited, and the failure logged.
			f.pageLocation, f.pageLocationErr = nil, errFake
			var logs bytes.Buffer
			w = do(t, featureHandler(t, config.Defaults(), f, &logs), http.MethodGet, path, bearer)
			body = decode(t, w)
			data, _ = body["data"].(map[string]any)
			m := fmt.Sprint(body["meta"])
			if _, ok := data["whereabouts"]; w.Code != http.StatusOK || ok || !strings.Contains(m, "code:partial") ||
				!strings.Contains(m, "whereabouts is left out") || !strings.Contains(m, "family:src-alpha-") {
				t.Fatalf("a failed description: %d %v %s", w.Code, data["whereabouts"], m)
			}
			if l := logs.String(); !strings.Contains(l, `"level":"WARN"`) || !strings.Contains(l, "whereabouts did not answer") {
				t.Errorf("the failure is not logged: %s", l)
			}
		})
	}
	// A page with something withheld whose description the licence post-check
	// aborts: a warning for each cause, the abort logged as an error.
	f := everyAnswer()
	f.page.Meta.Partial, f.pageLocationErr = true, features.ErrGateViolation
	var logs bytes.Buffer
	body := decode(t, do(t, featureHandler(t, config.Defaults(), f, &logs), http.MethodGet, "/v1/stations/8002549/page", bearer))
	if m := fmt.Sprint(body["meta"]); !strings.Contains(m, "code:withheld") || !strings.Contains(m, "code:partial detail:The description of the page's point did not answer") {
		t.Errorf("a partial page, its description aborted: %s", m)
	}
	if l := logs.String(); !strings.Contains(l, `"level":"ERROR"`) || !strings.Contains(l, "post-check aborted a page's whereabouts") {
		t.Errorf("the abort is not logged: %s", l)
	}
	f = everyAnswer()
	f.pageLocation, f.page.Record.At = where, nil
	data, _ := decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/stations/8002549/page", bearer))["data"].(map[string]any)
	if _, ok := data["whereabouts"]; ok || f.gotPageAt != nil {
		t.Errorf("a station with no point: %v, asked %v", data["whereabouts"], f.gotPageAt)
	}
}
