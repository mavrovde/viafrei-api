package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/admission"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// cardTargets are the cards of a place page and the request each card's
// own operation answers, as the site asks it.
var cardTargets = map[string]string{
	"roads":       "/v1/road-conditions?at=52.52,13.405&horizon_days=1&include=lorry&limit=20&place=Berlin&radius_m=5000",
	"weather":     "/v1/weather-risk?at=52.52,13.405",
	"parking":     "/v1/parking-options?at=52.52,13.405&include=nearest_charging,forecast&limit=20&radius_m=5000",
	"lorryParks":  "/v1/parking-options?at=52.52,13.405&kind=truck&limit=3&radius_m=15000",
	"restAreas":   "/v1/parking-options?at=52.52,13.405&kind=rest_area&limit=3&radius_m=15000",
	"charging":    "/v1/charging-options?at=52.52,13.405&limit=5&radius_m=5000",
	"nearby":      "/v1/nearby?at=52.52,13.405&categories=junction,motorways,groceries,health,money,food,lodging,garage,police,toilets&radius_m=15000",
	"stops":       "/v1/stop-boards?at=52.52,13.405&include=facilities,sharing,survey&radius_m=5000",
	"speed":       "/v1/speed-cameras?at=52.52,13.405&limit=50&radius_m=5000",
	"bays":        "/v1/parking-bays?at=52.52,13.405&kind=disabled&limit=3&radius_m=1000",
	"cityTraffic": "/v1/city-traffic?at=52.52,13.405&limit=5&radius_m=2000",
	"roadContext": "/v1/road-context?at=52.52,13.405&limit=3",
	"coaches":     "/v1/coach-departures?at=52.52,13.405&limit=5&radius_m=5000",
	"rules":       "/v1/driving-rules?at=52.52,13.405&city=Berlin&topic=lez",
	"neighbours":  "/v1/places/berlin/neighbours",
}

var requestIDs = regexp.MustCompile(`"requestId":"[^"]*"`)

// sameAnswer is body with its request id blanked: two requests differ in it
// only.
func sameAnswer(b []byte) string {
	return requestIDs.ReplaceAllString(string(b), `"requestId":""`)
}

func TestThePlaceCardsAreEachTheirOwnOperationsAnswer(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	for _, lang := range []string{"de", "en"} {
		f := everyAnswer()
		f.placeLorry = placeLorryAnswer()
		h := featureHandler(t, config.Defaults(), f, nil)
		w := do(t, h, http.MethodGet, "/v1/place-cards?at=52.52,13.405&place=berlin&city=Berlin&lang="+lang, bearer)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", lang, w.Code, w.Body)
		}
		type credits struct {
			Attribution []struct {
				Family    string `json:"family"`
				Publisher string `json:"publisher"`
				Text      string `json:"text"`
			} `json:"attribution"`
		}
		var body struct {
			Data map[string]struct {
				Status int             `json:"status"`
				Answer json.RawMessage `json:"answer"`
			} `json:"data"`
			Meta credits `json:"meta"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if len(body.Data) != len(cardTargets) {
			t.Fatalf("%s: cards %d, want %d", lang, len(body.Data), len(cardTargets))
		}
		// meta.attribution credits every family a card credits, once.
		want := map[string]string{}
		for _, c := range body.Data {
			var own struct {
				Meta credits `json:"meta"`
			}
			if err := json.Unmarshal(c.Answer, &own); err != nil {
				t.Fatal(err)
			}
			for _, a := range own.Meta.Attribution {
				want[a.Family] = a.Publisher + "|" + a.Text
			}
		}
		got := map[string]string{}
		for _, a := range body.Meta.Attribution {
			if _, twice := got[a.Family]; twice {
				t.Errorf("%s: meta.attribution credits %s twice", lang, a.Family)
			}
			got[a.Family] = a.Publisher + "|" + a.Text
		}
		if len(want) == 0 || !maps.Equal(got, want) {
			t.Errorf("%s: meta.attribution %v, want the cards' %v", lang, got, want)
		}
		// The road card carries the lorry rows, and their family is credited.
		if _, ok := got["lorry_sevas_nrw"]; !ok || !bytes.Contains(body.Data["roads"].Answer, []byte(`"lorry":{`)) {
			t.Errorf("%s: the road card has no lorry rows or credit: %s", lang, body.Data["roads"].Answer)
		}
		for name, target := range cardTargets {
			own := do(t, h, http.MethodGet, target+sep(target)+"lang="+lang, bearer)
			card := body.Data[name]
			var compact bytes.Buffer
			_ = json.Compact(&compact, own.Body.Bytes())
			if card.Status != own.Code || sameAnswer(card.Answer) != sameAnswer(compact.Bytes()) {
				t.Errorf("%s %s: card %d %s\nown %d %s", lang, name, card.Status, card.Answer, own.Code, own.Body)
			}
		}
	}
}

func sep(target string) string {
	if strings.Contains(target, "?") {
		return "&"
	}
	return "?"
}

func TestAPointsCardsLeaveOutTheNeighboursAndAFailedCardIsItsOwn(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	f := everyAnswer()
	f.err = errors.New("storage down")
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/place-cards?at=52.52,13.405", bearer)
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("ETag") != "" {
		t.Fatalf("%d %v %s", w.Code, w.Header(), w.Body)
	}
	answer := decode(t, w)
	data, _ := answer["data"].(map[string]any)
	if _, ok := data["neighbours"]; ok || len(data) != len(cardTargets)-1 {
		t.Fatalf("cards %v", data)
	}
	if credits, ok := answer["meta"].(map[string]any)["attribution"].([]any); !ok || len(credits) != 0 {
		t.Errorf("no card answered, yet meta.attribution is %v", answer["meta"])
	}
	for name, c := range data {
		if st := c.(map[string]any)["status"]; st == 200.0 {
			t.Errorf("%s answered %v with storage down", name, st)
		}
	}
}

func TestThePlaceCardsNeedTheScopeSite(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	w := do(t, featureHandlerAs(t, config.Defaults(), everyAnswer(), nil, noSiteScopes()), http.MethodGet, "/v1/place-cards?at=52.52,13.405", bearer)
	if w.Code != http.StatusForbidden {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/place-cards?at=52.52,13.405", bearer); w.Code != http.StatusNotFound {
		t.Fatalf("features off: %d %s", w.Code, w.Body)
	}
}

func TestACardTheKeyOrTheInstanceRefusesCarriesItsRefusal(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	cfg := config.Defaults()
	cfg.Endpoints.Disabled = []string{"listParkingBays"}
	p := featureScopes()
	p.Key.Plan.Scopes = slices.DeleteFunc(slices.Clone(p.Key.Plan.Scopes), func(s access.Scope) bool { return s == "roads" })
	h := featureHandlerAs(t, cfg, everyAnswer(), nil, p)
	w := do(t, h, http.MethodGet, "/v1/place-cards?at=52.52,13.405", http.Header{"Authorization": bearer["Authorization"], "Accept-Language": {"de"}})
	data, _ := decode(t, w)["data"].(map[string]any)
	speed, _ := data["bays"].(map[string]any)
	roads, _ := data["roads"].(map[string]any)
	weather, _ := data["weather"].(map[string]any)
	if w.Code != http.StatusOK || speed["status"] != 404.0 || roads["status"] != 403.0 || weather["status"] != 200.0 {
		t.Fatalf("%d speed %v roads %v weather %v", w.Code, speed["status"], roads["status"], weather["status"])
	}
	if typ := roads["answer"].(map[string]any)["type"]; !strings.HasSuffix(typ.(string), "/scope-denied") {
		t.Fatalf("roads: %v", roads)
	}
}

// A card that does not answer is logged with its operation, status and
// problem: the bundle answers 200 all the same, so its own request line
// names none of them. A card shed by admission is a warning; one refused
// for good (switched off) is info.
func TestACardThatDoesNotAnswerIsLogged(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	f := everyAnswer()
	f.err = &admission.Refusal{RetryAfter: time.Second}
	var logs bytes.Buffer
	w := do(t, featureHandler(t, config.Defaults(), f, &logs), http.MethodGet, "/v1/place-cards?at=52.52,13.405", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	data, _ := decode(t, w)["data"].(map[string]any)
	speed, _ := data["speed"].(map[string]any)
	if speed["status"] == 200.0 {
		t.Fatalf("speed answered with admission shedding: %v", speed)
	}
	shed := regexp.MustCompile(`"level":"WARN","msg":"a place card did not answer".*"card":"speed","operation":"listSpeedCameras","status":(429|503),"problem":"overloaded"`)
	if !shed.MatchString(logs.String()) {
		t.Errorf("the shed speed card is not logged as a warning: %s", logs.String())
	}

	cfg := config.Defaults()
	cfg.Endpoints.Disabled = []string{"listParkingBays"}
	logs.Reset()
	w = do(t, featureHandler(t, cfg, everyAnswer(), &logs), http.MethodGet, "/v1/place-cards?at=52.52,13.405", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	off := regexp.MustCompile(`"level":"INFO","msg":"a place card did not answer".*"card":"bays","operation":"listParkingBays","status":404,"problem":"feature-disabled"`)
	if !off.MatchString(logs.String()) {
		t.Errorf("the switched-off bays card is not logged as info: %s", logs.String())
	}
	if strings.Contains(logs.String(), `"card":"weather"`) {
		t.Errorf("an answered card is logged: %s", logs.String())
	}
}

// cardOps are the operations of the place cards and the cards each answers.
var cardOps = map[string][]string{
	"listRoadConditions":     {"roads"},
	"getWeatherRisk":         {"weather"},
	"listParkingOptions":     {"parking", "lorryParks", "restAreas"},
	"listChargingOptions":    {"charging"},
	"listNearby":             {"nearby"},
	"listStopBoards":         {"stops"},
	"listSpeedCameras":       {"speed"},
	"listParkingBays":        {"bays"},
	"listCityTraffic":        {"cityTraffic"},
	"listRoadContext":        {"roadContext"},
	"listCoachDepartures":    {"coaches"},
	"getDrivingRules":        {"rules"},
	"listNeighbouringPlaces": {"neighbours"},
}

// Any one card operation the instance switches off is switched off on its
// own and as its cards, and every other card still answers: the instance
// boots with each one off.
func TestEachCardOperationSwitchedOffIsOffAloneAndAsItsCards(t *testing.T) {
	req.Covers(t, "FR-PLACE-009", "CFG-008")
	for op, cards := range cardOps {
		t.Run(op, func(t *testing.T) {
			cfg := config.Defaults()
			cfg.Endpoints.Disabled = []string{op}
			h := featureHandler(t, cfg, everyAnswer(), nil)
			own := do(t, h, http.MethodGet, cardTargets[cards[0]], bearer)
			if own.Code != http.StatusNotFound || !strings.Contains(own.Body.String(), "feature-disabled") {
				t.Fatalf("own: %d %s", own.Code, own.Body)
			}
			w := do(t, h, http.MethodGet, "/v1/place-cards?at=52.52,13.405&place=berlin&city=Berlin", bearer)
			data, _ := decode(t, w)["data"].(map[string]any)
			if w.Code != http.StatusOK || len(data) != len(cardTargets) {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			for name, c := range data {
				want := 200.0
				if slices.Contains(cards, name) {
					want = 404.0
				}
				if st := c.(map[string]any)["status"]; st != want {
					t.Errorf("%s: %v, want %v", name, st, want)
				}
			}
		})
	}
	if len(cardOps) != 13 {
		t.Fatalf("card operations %d", len(cardOps))
	}
}

// A city the rules card could not ask with refuses the whole request.
func TestAPlaceCardsCityOutOfBoundsIsRefused(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	h := featureHandler(t, config.Defaults(), everyAnswer(), nil)
	for _, city := range []string{"K", strings.Repeat("x", 61)} {
		if w := do(t, h, http.MethodGet, "/v1/place-cards?at=52.52,13.405&city="+city, bearer); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "query.city") {
			t.Errorf("%q: %d %s", city, w.Code, w.Body)
		}
	}
}

// A card that panics is that card's own 500, logged with the panic: the
// other cards are answered and the process goes on. A card runs on its own
// goroutine, outside the server's panic handling, where an unrecovered
// panic ends the process (a stop board's read did, in prod).
func TestACardThatPanicsIsItsOwnFault(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	f := everyAnswer()
	f.stopsPanic = "index out of range [2] with length 0"
	var logs bytes.Buffer
	w := do(t, featureHandler(t, config.Defaults(), f, &logs), http.MethodGet, "/v1/place-cards?at=52.52,13.405", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	data, _ := decode(t, w)["data"].(map[string]any)
	for name, c := range data {
		st := c.(map[string]any)["status"]
		if name == "stops" && st != 500.0 || name != "stops" && st != 200.0 {
			t.Errorf("%s answered %v", name, st)
		}
	}
	if !strings.Contains(logs.String(), `"msg":"panic"`) || !strings.Contains(logs.String(), "index out of range [2] with length 0") {
		t.Errorf("the card's panic is not logged: %s", logs.String())
	}
}

// placeTranslated answers the road conditions with a translation that
// depends on the place asked, as the translator's mask does: with the
// town's name the cached sentence is found, without it the key differs and
// the row is still pending.
type placeTranslated struct{ *fakeFeatures }

func (f placeTranslated) RoadConditions(ctx context.Context, key access.Record, q roads.AreaQuery) (features.Conditions, error) {
	c, err := f.fakeFeatures.RoadConditions(ctx, key, q)
	c.Items = slices.Clone(c.Items)
	for i := range c.Items {
		r := &translation.Result{State: translation.Pending, Lang: "en", Machine: true}
		if q.Place != "" {
			r = &translation.Result{State: translation.Done, Lang: "en", Machine: true, Text: "Closed near " + q.Place + "."}
		}
		c.Items[i].Translation = r
	}
	return c, err
}

// TestThePlaceCardsRoadCardAsksWithTheTownAsItsPlace: the bundle's road
// card is the road conditions read with place set to the town's name, so
// its translations carry the state and text of the page's own read.
func TestThePlaceCardsRoadCardAsksWithTheTownAsItsPlace(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	f := placeTranslated{everyAnswer()}
	f.placeLorry = placeLorryAnswer()
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/place-cards?at=52.52,13.405&place=koeln&city=K%C3%B6ln&lang=en", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if f.gotArea.Place != "Köln" {
		t.Fatalf("the road card asked place %q, want Köln", f.gotArea.Place)
	}
	var body struct {
		Data map[string]struct {
			Answer json.RawMessage `json:"answer"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	card := body.Data["roads"].Answer
	own := do(t, h, http.MethodGet, "/v1/road-conditions?at=52.52,13.405&horizon_days=1&include=lorry&limit=20&place=K%C3%B6ln&radius_m=5000&lang=en", bearer)
	var compact bytes.Buffer
	_ = json.Compact(&compact, own.Body.Bytes())
	if sameAnswer(card) != sameAnswer(compact.Bytes()) {
		t.Errorf("card %s\nown %s", card, own.Body)
	}
	if !bytes.Contains(card, []byte(`"state":"done"`)) || !bytes.Contains(card, []byte(`Closed near Köln.`)) || bytes.Contains(card, []byte(`"state":"pending"`)) {
		t.Errorf("the road card's translations are not the page's: %s", card)
	}
	// Without a town the card is a position's: no place, as before.
	if w = do(t, h, http.MethodGet, "/v1/place-cards?at=52.52,13.405&lang=en", bearer); w.Code != http.StatusOK || f.gotArea.Place != "" {
		t.Errorf("no city: %d, place %q", w.Code, f.gotArea.Place)
	}
}

// TestThePlaceCardsStopsCardListsTheSharingAround: the bundle's stops card
// asks its boards with sharing included, as include=sharing reads it (the
// configured radius and station limit, only stations with a bike to take),
// and the sharing family's credit and licence notes join the bundle's.
func TestThePlaceCardsStopsCardListsTheSharingAround(t *testing.T) {
	req.Covers(t, "FR-PLACE-009", "CFG-001")
	f := everyAnswer()
	seen := fixedNow
	bikes := provenance.Family{
		Source:     access.Source{Family: "src-bike-sharing", Domain: "transit", Publisher: "B", AttributionText: "Bikes (synthetic)", Licence: "L", LicenceURL: "https://licences.example/b"},
		StaleAfter: time.Hour, DataAsOf: tp(fixedNow.Add(-time.Minute)),
		Notes: []provenance.Note{{Kind: provenance.Condition, Text: "Show the operator's name (synthetic)."}},
	}
	f.sharing = features.SharingAnswer{
		Stations: []transit.SharingStation{{ID: "nb:1", VehiclesAvailable: ip(2), StatusSeenAt: &seen, Family: "src-bike-sharing"}},
		InRadius: 1,
		Meta:     features.Answer[struct{}]{Families: []provenance.Family{bikes}, At: fixedNow},
	}
	cfg := config.Defaults()
	cfg.Transit.SharingRadiusM, cfg.Transit.SharingLimit = 700, 3
	h := featureHandler(t, cfg, f, nil)
	w := do(t, h, http.MethodGet, "/v1/place-cards?at=52.52,13.405&lang=en", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if q := f.gotSharing; q.RadiusM != 700 || q.Limit != 3 || !q.OnlyAvailable || q.At.Lat != 52.52 || q.At.Lon != 13.405 {
		t.Errorf("the stops card asked the sharing %+v", q)
	}
	var body struct {
		Data struct {
			Stops struct {
				Answer struct {
					Data struct {
						Sharing *struct {
							Stations []struct {
								ID           string `json:"id"`
								SourceFamily string `json:"sourceFamily"`
							} `json:"stations"`
						} `json:"sharing"`
					} `json:"data"`
				} `json:"answer"`
			} `json:"stops"`
		} `json:"data"`
		Meta struct {
			Attribution []struct {
				Family string `json:"family"`
				Text   string `json:"text"`
			} `json:"attribution"`
			NotesByFamily map[string]struct {
				Condition []string `json:"condition"`
			} `json:"notesByFamily"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	sh := body.Data.Stops.Answer.Data.Sharing
	if sh == nil || len(sh.Stations) != 1 || sh.Stations[0].ID != "nb:1" || sh.Stations[0].SourceFamily != "src-bike-sharing" {
		t.Fatalf("the stops card lists no sharing: %s", w.Body)
	}
	credited := slices.ContainsFunc(body.Meta.Attribution, func(a struct {
		Family string `json:"family"`
		Text   string `json:"text"`
	}) bool {
		return a.Family == "src-bike-sharing" && a.Text == "Bikes (synthetic)"
	})
	if n := body.Meta.NotesByFamily["src-bike-sharing"].Condition; !credited || len(n) != 1 || n[0] != "Show the operator's name (synthetic)." {
		t.Errorf("the bundle does not credit the sharing family: %v %v", body.Meta.Attribution, body.Meta.NotesByFamily)
	}
	// Every other family with a note keeps it: the parking terms.
	if n := body.Meta.NotesByFamily["src-delta-parking"].Condition; len(n) != 1 {
		t.Errorf("the parking terms are not in the bundle's notes: %v", body.Meta.NotesByFamily)
	}
}
