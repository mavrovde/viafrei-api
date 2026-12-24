package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// A card a caller's time cut is cut for that caller alone: the request that
// waits for the same read gets the read's answer, and so do the later ones,
// with no other read.
func TestATimeBudgetCutsNobodyElsesAnswer(t *testing.T) {
	req.Covers(t, "FR-PLACE-009", "NFR-PERF-006")
	r := newCacheRig(t, config.Defaults(), "v1")
	own := http.Header{"Authorization": {"Bearer x"}}
	const cardURL = "/v1/charging-options?at=52.52,13.405&limit=5&radius_m=5000"
	charging := func(w *httptest.ResponseRecorder) any {
		data, _ := decode(t, w)["data"].(map[string]any)
		card, _ := data["charging"].(map[string]any)
		return card["status"]
	}
	synctest.Test(t, func(t *testing.T) {
		r.features.hold = make(chan struct{})
		start := time.Now()
		cut := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			cut <- do(t, r.h, http.MethodGet, "/v1/place-cards?at=52.52,13.405&time_budget_ms=500", own)
		}()
		synctest.Wait()
		waiting := make(chan *httptest.ResponseRecorder, 1)
		go func() { waiting <- do(t, r.h, http.MethodGet, cardURL, own) }()
		w := <-cut
		if took := time.Since(start); w.Code != http.StatusOK || took != 450*time.Millisecond {
			t.Errorf("answered %d after %s", w.Code, took)
		}
		if st := charging(w); st != 503.0 || !strings.Contains(w.Body.String(), "/problems/deadline-exhausted") {
			t.Errorf("the late card: %v %s", st, w.Body)
		}
		if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("ETag") != "" {
			t.Errorf("a cut answer may be kept: %v", w.Header())
		}
		time.Sleep(time.Second)
		close(r.features.hold)
		if w := <-waiting; w.Code != http.StatusOK {
			t.Errorf("the request waiting for the same read: %d %s", w.Code, w.Body)
		}
		synctest.Wait()
	})
	r.features.hold = nil
	if w := do(t, r.h, http.MethodGet, "/v1/place-cards?at=52.52,13.405", own); charging(w) != 200.0 {
		t.Errorf("the next request: %s", w.Body)
	}
	if n := r.features.calls.Load(); n != 1 {
		t.Errorf("%d reads", n)
	}
}

// A time budget that is no whole number, or outside the settings' bounds, is
// refused as any other parameter is.
func TestATimeBudgetOutOfBoundsIsRefused(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	short := config.Defaults()
	short.Deadline.Request = time.Second
	least := config.Defaults()
	least.Compose.CardsTimeMin = 350 * time.Millisecond
	// One handler for each configuration: building one is what takes time.
	usual, shortest, floored := featureHandler(t, config.Defaults(), everyAnswer(), nil), featureHandler(t, short, everyAnswer(), nil), featureHandler(t, least, everyAnswer(), nil)
	for _, c := range []struct {
		h      http.Handler
		budget string
		status int
	}{
		{usual, "200", 200}, {usual, "2000", 200}, {usual, "199", 400}, {usual, "2001", 400},
		{usual, "0", 400}, {usual, "-500", 400}, {usual, "500.5", 400}, {usual, "soon", 400}, {usual, "", 400},
		{shortest, "1000", 200}, {shortest, "1001", 400}, {floored, "400", 200}, {floored, "399", 400},
	} {
		w := do(t, c.h, http.MethodGet, "/v1/place-cards?at=52.52,13.405&time_budget_ms="+c.budget, bearer)
		if c.status == http.StatusOK {
			if w.Code != http.StatusOK {
				t.Errorf("%q: %d %s", c.budget, w.Code, w.Body)
			}
			continue
		}
		assertProblem(t, w, 400, "invalid-parameter")
		if !strings.Contains(w.Body.String(), "query.time_budget_ms") {
			t.Errorf("%q names no parameter: %s", c.budget, w.Body)
		}
	}
}
