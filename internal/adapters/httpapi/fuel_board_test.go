package httpapi_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func (f *fakeFeatures) FuelBoard(_ context.Context, key access.Record, window time.Duration) (energy.FuelBoard, error) {
	f.record(func() { f.gotKey, f.fbWindow = key, window })
	return f.fuelBoard, f.fuelBoardErr
}

// boardAnswer is a board of two stations in Schleswig-Holstein, one each
// current and dated, and none elsewhere, as energy.BuildFuelBoard builds it.
func boardAnswer() energy.FuelBoard {
	s := func(v string) *string { return &v }
	land := "01"
	rows := []energy.FuelBoardRow{
		{Land: &land, Brand: s("Musterbrand"), Name: s("Muster Tankstelle"), Street: s("Musterstraße"), HouseNo: s("1"), Postcode: s("99999"), City: s("Musterstadt"),
			E5: s("1.799"), E10: s("1.739"), ObservedAt: fixedNow.Add(-10 * time.Minute), Current: true, LandCount: 7,
			TownPlaces: []energy.FuelTown{{AGS: "99999999", Name: "Musterstadt"}}},
		{Land: &land, Name: s("Zweite"), City: s("Anderswo"), Diesel: s("1.659"), ObservedAt: fixedNow.Add(-26 * time.Hour), LandCount: 7},
		{LandCount: 4},
	}
	b := energy.BuildFuelBoard(rows, 30*time.Minute)
	b.At = fixedNow
	from, seen := fixedNow.Add(-25*time.Minute), fixedNow.Add(-10*time.Minute)
	b.Summary = energy.BuildFuelSummary([]energy.FuelSummaryRow{
		{Product: "diesel", Label: "Diesel", Unit: "EUR/l", Price: s("1.599"), Name: s("Muster Tankstelle"), Brand: s("Muster"), Street: s("Musterweg"), HouseNo: s("1"),
			Postcode: s("99999"), City: s("Musterstadt"), Land: &land,
			TownPlaces: []energy.FuelTown{{AGS: "99999999", Name: "Musterstadt"}}, ObservedAt: &seen, Median: s("1.689"), StationCount: 12,
			WindowFrom: &from, WindowTo: &seen, LastSeen: &seen},
		{Product: "e10", Label: "Super E10", Unit: "EUR/l"},
	})
	slug := "musterstadt"
	for _, t := range b.Towns() {
		if t.AGS == "99999999" {
			t.Slug = &slug
		}
	}
	b.Credits = []provenance.Family{
		{Source: access.Source{Family: "tankerkoenig", Domain: "energy", AttributionText: energy.FuelBoardAttribution, Licence: "CC BY 4.0", LicenceURL: "https://creativecommons.org/licenses/by/4.0/"}},
		{Source: access.Source{Family: "bkg_gvisys", Domain: "places", AttributionText: energy.FuelBoardGazetteerText, Licence: "dl-de/by-2-0", LicenceURL: "https://www.govdata.de/dl-de/by-2-0"}},
	}
	return b
}

// The board answers its sixteen Länder with the stations' words and prices,
// the credits and the note each once, the register's strings verbatim, and
// is kept by no cache but the asking browser's: private, max-age of
// cache.fuel_board, no validator.
func TestFuelBoardAnswer(t *testing.T) {
	req.Covers(t, "FR-ENERGY-008")
	f := everyAnswer()
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/fuel/board", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("%d: %s", w.Code, w.Body.String())
	}
	if cc := w.Header().Get("Cache-Control"); cc != "private, max-age=60" {
		t.Errorf("Cache-Control %q", cc)
	}
	for _, h := range []string{"ETag", "Last-Modified"} {
		if v, ok := w.Header()[h]; ok {
			t.Errorf("%s %q", h, v)
		}
	}
	// No cache variance: the cache layer's Vary (the key and the language
	// headers) is never set on the board. The compression every answer
	// passes adds its Accept-Encoding alone.
	if v := w.Header().Values("Vary"); !slices.Equal(v, []string{"Accept-Encoding"}) {
		t.Errorf("Vary %q, want only the compression's Accept-Encoding", v)
	}
	if f.fbWindow != 30*time.Minute {
		t.Errorf("window %v, want fuel.price_fresh", f.fbWindow)
	}
	body := decode(t, w)
	meta, _ := body["meta"].(map[string]any)
	attr, _ := meta["attribution"].([]any)
	want := []any{
		"Tankstellenpreise: Tankerkönig.de — MTS-K, CC BY 4.0, bearbeitet",
		"Verwaltungseinheiten: © BKG (2026) dl-de/by-2-0, Datenquellen: https://sgx.geodatenzentrum.de/web_public/gdz/datenquellen/datenquellen_gn250.pdf (Daten verändert)",
	}
	if !slices.Equal(attr, want) || meta["attributionUrl"] != "https://creativecommons.tankerkoenig.de" {
		t.Errorf("credits %v %v", attr, meta["attributionUrl"])
	}
	notes, _ := meta["notes"].(map[string]any)
	if notes["purpose"] != "Hinweis zu den Kraftstoffpreisdaten (MTS-K): Diese Daten dürfen ausschließlich zum Zweck der Verbraucherinformation verwendet werden; daher ist insbesondere eine Verwendung der Daten zur Information der Mineralölwirtschaft und/oder ihrer IT-Dienstleister nicht erlaubt." {
		t.Errorf("note %v", notes)
	}
	if meta["generatedAt"] != "2026-03-29T01:30:00Z" {
		t.Errorf("generatedAt %v", meta["generatedAt"])
	}
	data, _ := body["data"].(map[string]any)
	lands, _ := data["lands"].([]any)
	if len(lands) != 16 || data["unplacedCount"] != 4.0 || data["windowSeconds"] != 1800.0 || data["heldSeconds"] != 259200.0 {
		t.Fatalf("board %v", data)
	}
	for i, l := range lands {
		lm, _ := l.(map[string]any)
		sts, _ := lm["stations"].([]any)
		if lm["ags"] != []string{"01", "02", "03", "04", "05", "06", "07", "08", "09", "10", "11", "12", "13", "14", "15", "16"}[i] || (i > 0 && (len(sts) != 0 || lm["heldCount"] != 0.0)) {
			t.Errorf("land %d: %v", i, lm)
		}
	}
	sh, _ := lands[0].(map[string]any)
	sts, _ := sh["stations"].([]any)
	first, _ := sts[0].(map[string]any)
	second, _ := sts[1].(map[string]any)
	prices, _ := first["prices"].(map[string]any)
	town, _ := first["town"].(map[string]any)
	if sh["name"] != "Schleswig-Holstein" || sh["nameEn"] != "Schleswig-Holstein" || sh["heldCount"] != 7.0 || len(sts) != 2 ||
		prices["e5"] != "1.799" || prices["e10"] != "1.739" || prices["diesel"] != nil || first["current"] != true ||
		first["observedAt"] != "2026-03-29T01:20:00Z" || town["ags"] != "99999999" || town["slug"] != "musterstadt" || second["town"] != nil || second["current"] != false {
		t.Errorf("Schleswig-Holstein %v", sh)
	}
	sum, _ := data["summary"].(map[string]any)
	grades, _ := sum["grades"].([]any)
	diesel, _ := grades[0].(map[string]any)
	cheap, _ := diesel["cheapest"].(map[string]any)
	ctown, _ := cheap["town"].(map[string]any)
	e10, _ := grades[1].(map[string]any)
	if len(grades) != 2 || diesel["grade"] != "diesel" || cheap["price"] != "1.599" || cheap["observedAt"] != "2026-03-29T01:20:00Z" ||
		cheap["stationName"] != "Muster Tankstelle" || cheap["land"] != "01" || ctown["ags"] != "99999999" || ctown["slug"] != "musterstadt" ||
		diesel["median"] != "1.689" || sum["sampleStations"] != 12.0 || sum["windowSeconds"] != 1800.0 ||
		e10["grade"] != "e10" || e10["cheapest"] != nil || e10["median"] != nil || e10["newestPriceAt"] != nil || e10["label"] != "Super E10" ||
		diesel["label"] != "Diesel" || diesel["unit"] != "EUR/l" || diesel["newestPriceAt"] != "2026-03-29T01:20:00Z" ||
		sum["sampleFrom"] != "2026-03-29T01:05:00Z" || sum["sampleTo"] != "2026-03-29T01:20:00Z" ||
		cheap["brand"] != "Muster" || cheap["street"] != "Musterweg" || cheap["houseNo"] != "1" || cheap["postcode"] != "99999" || cheap["city"] != "Musterstadt" {
		t.Errorf("summary %v", sum)
	}
	if !strings.HasPrefix(sum["qualifier"].(string), "These figures describe the stations ViaFrei observes") {
		t.Errorf("qualifier %v", sum["qualifier"])
	}
	credits, _ := meta["credits"].([]any)
	tk, _ := credits[0].(map[string]any)
	bkg, _ := credits[1].(map[string]any)
	if len(credits) != 2 || tk["family"] != "tankerkoenig" || tk["text"] != want[0] || tk["licence"] != "CC BY 4.0" ||
		bkg["family"] != "bkg_gvisys" || bkg["text"] != want[1] || bkg["licenceUrl"] != "https://www.govdata.de/dl-de/by-2-0" {
		t.Errorf("structured credits %v", credits)
	}
	assertBoardKeys(t, body)
}

// boardKeys are every key the board may carry (FB4, FB9): nothing else.
var boardKeys = map[string]bool{
	"data": true, "meta": true, "links": true, "self": true,
	"lands": true, "unplacedCount": true, "windowSeconds": true, "heldSeconds": true,
	"ags": true, "name": true, "nameEn": true, "heldCount": true, "stations": true,
	"brand": true, "street": true, "houseNo": true, "postcode": true, "city": true, "town": true,
	"prices": true, "e5": true, "e10": true, "diesel": true, "observedAt": true, "current": true,
	"summary": true, "grades": true, "grade": true, "cheapest": true, "price": true, "stationName": true, "land": true, "slug": true,
	"median": true, "sampleStations": true, "qualifier": true, "sampleFrom": true, "sampleTo": true, "newestPriceAt": true, "label": true, "unit": true,
	"credits": true, "family": true, "domain": true, "publisher": true, "text": true, "licence": true, "licenceUrl": true, "shareAlike": true,
	"shareAlikeOffer": true, "termsUrl": true, "sourceUrl": true, "creditPlacement": true,
	"requestId": true, "generatedAt": true, "language": true, "attribution": true, "attributionUrl": true, "notes": true, "purpose": true,
}

var (
	uuidShaped  = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	coordShaped = regexp.MustCompile(`-?\d{1,3}\.\d{4,}`)
)

// assertBoardKeys walks the answer for a key outside the board's list and
// for a value shaped like a uuid or a coordinate, but the request id.
func assertBoardKeys(t *testing.T, v any) {
	t.Helper()
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			if !boardKeys[k] {
				t.Errorf("stray key %q", k)
			}
			// The request's own id is the one uuid the answer carries.
			if k != "requestId" {
				assertBoardKeys(t, e)
			}
		}
	case []any:
		for _, e := range x {
			assertBoardKeys(t, e)
		}
	case string:
		if uuidShaped.MatchString(x) || coordShaped.MatchString(x) {
			t.Errorf("value %q is shaped like an id or a position", x)
		}
	case float64:
		if x != float64(int64(x)) {
			t.Errorf("number %v is shaped like a position", x)
		}
	}
}

// The walk itself refuses what it is there to refuse.
func TestAssertBoardKeysRefusesIdsAndPositions(t *testing.T) {
	for _, v := range []any{
		map[string]any{"id": "x"},
		[]any{"0b1e8c52-5d3c-4b8e-9a4e-2f3c4d5e6f70"},
		map[string]any{"city": "50.1109"},
		map[string]any{"heldCount": 8.6821},
	} {
		inner := &testing.T{}
		assertBoardKeys(inner, v)
		if !inner.Failed() {
			t.Errorf("%v passed the walk", v)
		}
	}
}

// The board takes nothing: a parameter (the terms acceptance too) or a body
// is refused 400, another method 405, another spelling of the path 404
// (HEAD answers as GET, as every GET does: methods_test).
func TestFuelBoardTakesNothing(t *testing.T) {
	req.Covers(t, "FR-ENERGY-008")
	f := everyAnswer()
	h := featureHandler(t, config.Defaults(), f, nil)
	for _, q := range []string{"?land=01", "?" + access.AcceptParameter + "=x", "?lang=de", "?"} {
		w := do(t, h, http.MethodGet, "/v1/fuel/board"+q, bearer)
		if q == "?" {
			// An empty query is no query.
			if w.Code != http.StatusOK {
				t.Errorf("%s: %d", q, w.Code)
			}
			continue
		}
		assertProblem(t, w, 400, "invalid-parameter")
	}
	r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/fuel/board", strings.NewReader("{}"))
	for k, vs := range bearer {
		r.Header[k] = vs
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	assertProblem(t, w, 400, "invalid-parameter")
	assertProblem(t, do(t, h, http.MethodPost, "/v1/fuel/board", bearer), 405, "method-not-allowed")
	for _, p := range []string{"/v1/fuel/board/", "/v1/Fuel/Board", "/v1/fuel/BOARD"} {
		assertProblem(t, do(t, h, http.MethodGet, p, bearer), 404, "not-found")
	}
}

// A key the board is not for is refused source-not-permitted; with the
// features off the board is not served.
func TestFuelBoardRefusal(t *testing.T) {
	req.Covers(t, "FR-ENERGY-008")
	f := everyAnswer()
	f.fuelBoardErr = access.ErrNonePermitted
	h := featureHandlerAs(t, config.Defaults(), f, nil, noSiteScopes())
	assertProblem(t, do(t, h, http.MethodGet, "/v1/fuel/board", bearer), 403, "source-not-permitted")
	// With the features off the board is not served at all.
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/fuel/board", bearer), 404, "feature-disabled")
}

// The board's max-age follows cache.fuel_board, and with the cache off it is
// sent no-store; it is never stored by the service, so each request reads it.
func TestTheFuelBoardMaxAgeFollowsItsSetting(t *testing.T) {
	req.Covers(t, "FR-ENERGY-008")
	for _, c := range []struct {
		maxAge time.Duration
		off    bool
		want   string
	}{{30 * time.Second, false, "private, max-age=30"}, {0, false, "private, max-age=0"}, {time.Minute, true, "private, no-store"}} {
		cfg := config.Defaults()
		cfg.Cache.FuelBoard, cfg.Cache.Enabled = c.maxAge, !c.off
		f := everyAnswer()
		h := featureHandler(t, cfg, f, nil)
		for range 2 {
			f.fbWindow = 0
			w := do(t, h, http.MethodGet, "/v1/fuel/board", bearer)
			if cc := w.Header().Get("Cache-Control"); w.Code != http.StatusOK || cc != c.want || w.Header().Get("ETag") != "" || w.Header().Get("Last-Modified") != "" {
				t.Errorf("%v off=%v: %d %v", c.maxAge, c.off, w.Code, w.Header())
			}
			if f.fbWindow == 0 {
				t.Errorf("%v: a request was answered without reading the board", c.maxAge)
			}
		}
	}
}
