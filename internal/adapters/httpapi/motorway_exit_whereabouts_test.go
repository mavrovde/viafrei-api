package httpapi_test

import (
	"bytes"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// TestMotorwayExitCarriesItsWhereabouts: the exit's answer carries the
// description of the junction's point the service read for it, in
// describeLocation's shape; without one the field is left out; a
// description that failed is left out too, logged, and the answer partial
// with the warning that says so.
func TestMotorwayExitCarriesItsWhereabouts(t *testing.T) {
	f := everyAnswer()
	var log bytes.Buffer
	h := featureHandler(t, config.Defaults(), f, &log)
	const path, unread = "/v1/motorways/A3/exits/58:1:101", "The description of the page's point did not answer; whereabouts is left out."
	w := do(t, h, http.MethodGet, path, bearer)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), `"whereabouts"`) || strings.Contains(w.Body.String(), unread) {
		t.Fatalf("no description: %d %s", w.Code, w.Body)
	}
	f.mexit.Whereabouts = &features.LocationAnswer{Location: places.Location{Gemeinde: &places.Gemeinde{Name: "Köln", Family: "f1"}}}
	w = do(t, h, http.MethodGet, path, bearer)
	if body := w.Body.String(); w.Code != http.StatusOK || !strings.Contains(body, `"whereabouts":{`) || !strings.Contains(body, `"name":"Köln"`) ||
		strings.Contains(body, unread) || strings.Contains(body, `"warnings":[{`) || strings.Contains(log.String(), "whereabouts") {
		t.Errorf("description: %d %s; log %s", w.Code, body, log.String())
	}
	// A description that is itself partial makes the answer partial.
	f.mexit.Whereabouts.Meta.Partial = true
	if w = do(t, h, http.MethodGet, path, bearer); !strings.Contains(w.Body.String(), `"warnings":[{`) || strings.Contains(w.Body.String(), unread) {
		t.Errorf("partial description: %s", w.Body)
	}
	// A failed one is left out, logged, and the answer says so.
	f.mexit.Whereabouts, f.mexit.WhereaboutsFailed = nil, errors.New("boom")
	w = do(t, h, http.MethodGet, path, bearer)
	if body := w.Body.String(); w.Code != http.StatusOK || strings.Contains(body, `"whereabouts"`) ||
		!strings.Contains(body, unread) || !strings.Contains(log.String(), "a page's whereabouts did not answer") {
		t.Errorf("failed description: %d %s; log %s", w.Code, body, log.String())
	}
	f.mexit.WhereaboutsFailed = features.ErrGateViolation
	if w = do(t, h, http.MethodGet, path, bearer); w.Code != http.StatusOK || !strings.Contains(log.String(), "licence gate post-check aborted a page's whereabouts") {
		t.Errorf("post-check: %d; log %s", w.Code, log.String())
	}
}
