package httpapi

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// stubFeatures is a feature service never asked: the cards are stubbed.
type stubFeatures struct{ Features }

func TestTheCardsValidatorIsTheirsTogether(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	ok := func(tag, cc, age string) *cardAnswer {
		h := http.Header{"Etag": {tag}, "Cache-Control": {cc}}
		if age != "" {
			h.Set("Age", age)
		}
		return &cardAnswer{status: http.StatusOK, header: h}
	}
	failed := func(status int) *cardAnswer { return &cardAnswer{status: status, header: http.Header{}} }
	answers := make([]*cardAnswer, len(placeCards))
	answers[0] = ok(`W/"a"`, "private, max-age=60", "10")
	answers[1] = ok(`W/"b"`, "private, max-age=30", "")
	etag, cc := cardsValidator(answers, 15)
	if !strings.HasPrefix(etag, `W/"`) || cc != "private, max-age=30" {
		t.Fatalf("%q %q", etag, cc)
	}
	answers[1] = ok(`W/"c"`, "private, max-age=30", "")
	if other, _ := cardsValidator(answers, 15); other == etag {
		t.Fatal("a card's new ETag kept the answer's")
	}
	answers[1] = ok(`W/"b"`, "private, max-age=30", "45")
	if _, cc := cardsValidator(answers, 15); cc != "private, max-age=0" {
		t.Fatalf("an aged card: %q", cc)
	}
	// An answered card without a validator is on its own: no-store.
	for _, bad := range []*cardAnswer{ok("", "private, max-age=30", ""), ok(`W/"b"`, "no-store", ""), ok(`W/"b"`, "private, max-age=x", "")} {
		answers[1] = bad
		if etag, cc := cardsValidator(answers, 15); etag != "" || cc != "no-store" {
			t.Errorf("%v: %q %q", bad, etag, cc)
		}
	}
	answers[1] = ok(`W/"b"`, "private, max-age=30", "")
	whole, _ := cardsValidator(answers, 15)
	// The texts beside a card are part of the validator, and a
	// card whose texts did not come in time is asked again soon.
	answers[1].texts = []CardText{{TranslatedText: TranslatedText{Original: "Aufzug defekt"}}}
	if told, _ := cardsValidator(answers, 15); told == whole {
		t.Error("the texts kept the answer's ETag")
	}
	answers[1].texts, answers[1].awaited = nil, true
	if same, cc := cardsValidator(answers, 15); same != whole || cc != "private, max-age=15" {
		t.Errorf("texts awaited: %q %q", same, cc)
	}
	answers[1].awaited = false
	// A card that failed for a passing cause is asked again soon; one
	// refused for good keeps the others' max-age; the ETag carries each
	// failed card's status.
	tags := map[string]bool{whole: true}
	for status, want := range map[int]string{
		http.StatusServiceUnavailable: "private, max-age=15", http.StatusInternalServerError: "private, max-age=15",
		http.StatusGatewayTimeout: "private, max-age=15", http.StatusTooManyRequests: "private, max-age=15",
		http.StatusRequestTimeout: "private, max-age=15", http.StatusNotFound: "private, max-age=30",
		http.StatusForbidden: "private, max-age=30",
	} {
		answers[2] = failed(status)
		etag, cc := cardsValidator(answers, 15)
		if cc != want || etag == "" || tags[etag] {
			t.Errorf("%d: %q %q", status, etag, cc)
		}
		tags[etag] = true
	}
	answers[2] = failed(http.StatusServiceUnavailable)
	if _, cc := cardsValidator(answers, 60); cc != "private, max-age=30" {
		t.Errorf("a failed card's max-age above the others': %q", cc)
	}
	// Every card failed: nothing to keep.
	for i := range answers {
		answers[i] = failed(http.StatusNotFound)
	}
	answers[3] = nil
	if etag, cc := cardsValidator(answers, 15); etag != "" || cc != "no-store" {
		t.Errorf("every card failed: %q %q", etag, cc)
	}
	if b, _ := rawJSON(nil).MarshalJSON(); string(b) != "null" {
		t.Fatalf("empty body: %s", b)
	}
}

func TestThePlaceCardsAnswerNotModifiedOnTheirETag(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	_, api := humatest.New(t)
	s := &server{cfg: config.Defaults(), features: stubFeatures{}, now: time.Now, at: time.Now,
		cards: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, ok := r.Context().Deadline(); !ok {
				t.Error("a card without the request's deadline")
			}
			w.Header().Set("ETag", `W/"`+r.URL.Path+`"`)
			w.Header().Set("Cache-Control", "private, max-age=60")
			_, _ = w.Write([]byte(`{"data":[]}`))
		})}
	registerPlaceCards(api, s, huma.Operation{OperationID: "listPlaceCards", Method: http.MethodGet, Path: "/v1/place-cards",
		Responses: map[string]*huma.Response{}, Middlewares: huma.Middlewares{withTestDeadline}})
	first := api.Get("/v1/place-cards?at=52.52,13.405&place=koeln")
	etag := first.Header().Get("ETag")
	if first.Code != http.StatusOK || etag == "" || !strings.Contains(first.Body.String(), `"neighbours":{"status":200,"answer":{"data":[]}}`) {
		t.Fatalf("%d %v %s", first.Code, first.Header(), first.Body)
	}
	again := api.Get("/v1/place-cards?at=52.52,13.405&place=koeln", "If-None-Match: "+etag)
	if again.Code != http.StatusNotModified || again.Body.Len() != 0 {
		t.Fatalf("%d %s", again.Code, again.Body)
	}
}

// withTestDeadline gives the request a deadline, as withDeadline does.
func withTestDeadline(ctx huma.Context, next func(huma.Context)) {
	c, cancel := context.WithTimeout(ctx.Context(), time.Second)
	defer cancel()
	next(huma.WithContext(ctx, c))
}

// A card that panics, before or after it started its answer, and one that
// panics with http.ErrAbortHandler, is that card's own 500, logged at error
// with its stack; the other cards are answered and nothing is raised again
// on the card's goroutine, where it would end the process.
func TestACardsPanicIsItsOwn500WhateverItRaises(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	for name, card := range map[string]func(w http.ResponseWriter){
		"after writing": func(w http.ResponseWriter) {
			_, _ = w.Write([]byte(`{"data":`))
			panic("index out of range [2] with length 0")
		},
		"with the abort":      func(http.ResponseWriter) { panic(http.ErrAbortHandler) },
		"after writing abort": func(w http.ResponseWriter) { w.WriteHeader(http.StatusOK); panic(http.ErrAbortHandler) },
	} {
		_, api := humatest.New(t)
		var logs bytes.Buffer
		s := &server{cfg: config.Defaults(), features: stubFeatures{}, now: time.Now, at: time.Now, log: slog.New(slog.NewJSONHandler(&logs, nil)),
			cards: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasPrefix(r.URL.Path, "/v1/stop-boards") {
					card(w)
				}
				w.Header().Set("Cache-Control", "private, max-age=60")
				_, _ = w.Write([]byte(`{"data":[]}`))
			})}
		registerPlaceCards(api, s, huma.Operation{OperationID: "listPlaceCards", Method: http.MethodGet, Path: "/v1/place-cards",
			Responses: map[string]*huma.Response{}, Middlewares: huma.Middlewares{withTestDeadline}})
		w := api.Get("/v1/place-cards?at=52.52,13.405")
		body := w.Body.String()
		if w.Code != http.StatusOK || !strings.Contains(body, `"stops":{"status":500,`) || !strings.Contains(body, `"weather":{"status":200,`) {
			t.Fatalf("%s: %d %s", name, w.Code, body)
		}
		if l := logs.String(); !strings.Contains(l, `"level":"ERROR","msg":"panic"`) || !strings.Contains(l, `"card":"stops"`) || !strings.Contains(l, `"stack":"goroutine`) {
			t.Fatalf("%s: log %s", name, l)
		}
	}
}

// The bundle's credits are every answered card's families once, in the
// cards' order, with each family's licence notes as the first answered
// card stating them does; a failed card or a body that is no envelope
// credits nothing.
func TestTheCardsCreditsAreTheAnsweredCardsOnce(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	card := func(status int, body string) *cardAnswer { return &cardAnswer{status: status, body: []byte(body)} }
	answers := []*cardAnswer{
		nil,
		card(http.StatusOK, `{"meta":{"attribution":[{"family":"a"},{"family":"b"}],"notesByFamily":{"b":{"condition":["first"],"purpose":[]}}}}`),
		card(http.StatusServiceUnavailable, `{"meta":{"attribution":[{"family":"x"}],"notesByFamily":{"x":{"condition":["failed"],"purpose":[]}}}}`),
		card(http.StatusOK, `not json`),
		card(http.StatusOK, `{"meta":{"attribution":[{"family":"b"},{"family":"c"}],"notesByFamily":{"b":{"condition":["second"],"purpose":[]},"c":{"condition":[],"purpose":["p"]}}}}`),
	}
	credits, notes := cardsCredits(answers)
	var fams []string
	for _, a := range credits {
		fams = append(fams, a.Family)
	}
	if strings.Join(fams, ",") != "a,b,c" {
		t.Errorf("credits %v", fams)
	}
	if len(notes) != 2 || notes["b"].Condition[0] != "first" || notes["c"].Purpose[0] != "p" {
		t.Errorf("notes %+v", notes)
	}
	if c, n := cardsCredits(nil); c == nil || n == nil || len(c)+len(n) != 0 {
		t.Errorf("no card: %v %v", c, n)
	}
}

// The parking lists read together are the cards' own: every parking card's
// circle, as its query asks it.
func TestTheCardsParkingListsAreTheirQueries(t *testing.T) {
	at := geo.Point{Lat: 52.52, Lon: 13.405}
	asks := cardParking(at)
	n := 0
	for _, c := range placeCards {
		if c.op != "listParkingOptions" {
			continue
		}
		if n == len(asks) {
			t.Fatalf("%s is not read with the others", c.name)
		}
		q, a := c.query("52.52,13.405", &PlaceCardsInput{}), asks[n]
		if a.At != at || !a.Circle() || q.Get("radius_m") != strconv.Itoa(a.RadiusM) || q.Get("limit") != strconv.Itoa(a.Limit) || q.Get("kind") != a.Kind {
			t.Errorf("%s asks %v, read as %+v", c.name, q, a)
		}
		n++
	}
	if n != len(asks) || n != 3 {
		t.Errorf("%d parking cards, %d read together", n, len(asks))
	}
}
