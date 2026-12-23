package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// With a time budget every card is asked as without one, and an answer whose
// cards are all ready is the same, validator and max-age included; a card
// still read when the answer goes out, or when the caller goes away, is read
// on to its end within the request's deadline.
func TestATimeBudgetChangesNoCard(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	cfg := config.Defaults()
	var slow time.Duration
	var asked sync.Map
	var ended atomic.Int32
	_, api := humatest.New(t)
	s := &server{cfg: cfg, features: stubFeatures{}, now: time.Now, at: time.Now, log: slog.New(slog.DiscardHandler),
		cards: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			asked.Store(r.URL.String(), true)
			end, _ := r.Context().Deadline()
			want := cfg.Deadline.Request
			switch r.URL.Path {
			case "/v1/city-traffic", "/v1/road-context", "/v1/coach-departures":
				want -= slow // read when every other card has ended
			}
			if left := time.Until(end); left != want {
				t.Errorf("%s has %s left", r.URL, left)
			}
			if strings.HasPrefix(r.URL.Path, "/v1/stop-boards") {
				time.Sleep(slow)
			}
			if r.Context().Err() == nil {
				ended.Add(1)
			}
			w.Header().Set("ETag", `W/"`+r.URL.String()+`"`)
			w.Header().Set("Cache-Control", "private, max-age=60")
			_, _ = w.Write([]byte(`{"data":[]}`))
		})}
	registerPlaceCards(api, s, huma.Operation{OperationID: "listPlaceCards", Method: http.MethodGet, Path: "/v1/place-cards", Responses: map[string]*huma.Response{},
		Middlewares: huma.Middlewares{func(ctx huma.Context, next func(huma.Context)) {
			c, cancel := context.WithTimeout(ctx.Context(), cfg.Deadline.Request)
			defer cancel()
			next(huma.WithContext(ctx, c))
		}}})
	synctest.Test(t, func(t *testing.T) {
		const target = "/v1/place-cards?at=52.52,13.405&place=koeln"
		cards := int32(len(placeCards))
		whole := api.Get(target)
		in := api.Get(target + "&time_budget_ms=500")
		if whole.Code != http.StatusOK || in.Code != http.StatusOK || in.Body.String() != whole.Body.String() || whole.Header().Get("ETag") == "" ||
			in.Header().Get("ETag") != whole.Header().Get("ETag") || in.Header().Get("Cache-Control") != "private, max-age=60" {
			t.Errorf("%d %v %d %v", whole.Code, whole.Header(), in.Code, in.Header())
		}
		n := 0
		asked.Range(func(k, _ any) bool { n++; return !strings.Contains(k.(string), "budget") })
		if n != int(cards) {
			t.Errorf("%d cards asked in other words", n)
		}
		slow = 1900 * time.Millisecond
		ended.Store(0)
		start := time.Now()
		cut := api.Get(target + "&time_budget_ms=2000")
		if took := time.Since(start); took != slow || !strings.Contains(cut.Body.String(), `"stops":{"status":200,`) {
			t.Errorf("a card ready inside the longest budget: %s %s", took, cut.Body)
		}
		start = time.Now()
		cut = api.Get(target + "&time_budget_ms=500")
		if took := time.Since(start); took != 450*time.Millisecond || !strings.Contains(cut.Body.String(), `"stops":{"status":503,`) ||
			!strings.Contains(cut.Body.String(), `"instance":"/v1/stop-boards"`) || !strings.Contains(cut.Body.String(), `"weather":{"status":200,`) || cut.Header().Get("ETag") != "" {
			t.Errorf("cut after %s: %s", took, cut.Body)
		}
		gone, leave := context.WithCancel(t.Context())
		defer leave()
		time.AfterFunc(100*time.Millisecond, leave)
		start = time.Now()
		api.GetCtx(gone, target+"&time_budget_ms=500")
		if took := time.Since(start); took != 100*time.Millisecond {
			t.Errorf("the caller gone, answered after %s", took)
		}
		time.Sleep(cfg.Deadline.Request)
		synctest.Wait()
		if got := ended.Load(); got != 2*cards+cards {
			t.Errorf("%d cards read to their end, want %d", got, 3*cards)
		}
	})
}

// An answer cut to its caller's time that misses only last cards keeps a
// validator and the short max-age of a failed card, and is another than the
// whole one; one that misses any other card is kept by nobody.
func TestACutThatMissesOnlyTheLastCardsIsKeptShortly(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	_, api := humatest.New(t)
	var slow atomic.Bool
	s := &server{cfg: config.Defaults(), features: stubFeatures{}, now: time.Now, at: time.Now, log: slog.New(slog.DiscardHandler),
		cards: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if slow.Load() && strings.HasPrefix(r.URL.Path, "/v1/coach-departures") {
				time.Sleep(800 * time.Millisecond)
			}
			w.Header().Set("ETag", `W/"`+r.URL.Path+`"`)
			w.Header().Set("Cache-Control", "private, max-age=60")
			_, _ = w.Write([]byte(`{"data":[]}`))
		})}
	registerPlaceCards(api, s, huma.Operation{OperationID: "listPlaceCards", Method: http.MethodGet, Path: "/v1/place-cards", Responses: map[string]*huma.Response{},
		Middlewares: huma.Middlewares{func(ctx huma.Context, next func(huma.Context)) {
			c, cancel := context.WithTimeout(ctx.Context(), s.cfg.Deadline.Request)
			defer cancel()
			next(huma.WithContext(ctx, c))
		}}})
	synctest.Test(t, func(t *testing.T) {
		const target = "/v1/place-cards?at=52.52,13.405&time_budget_ms=500"
		whole := api.Get(target).Header().Get("ETag")
		slow.Store(true)
		cut := api.Get(target)
		tag := cut.Header().Get("ETag")
		if !strings.Contains(cut.Body.String(), `"coaches":{"status":503,`) || !strings.Contains(cut.Body.String(), `"cityTraffic":{"status":200,`) ||
			tag == "" || tag == whole || cut.Header().Get("Cache-Control") != "private, max-age=15" {
			t.Errorf("%v %s", cut.Header(), cut.Body)
		}
		time.Sleep(s.cfg.Deadline.Request)
		synctest.Wait()
	})
}
