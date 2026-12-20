package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestAPersonalAnswerDropsTheOperationsOwnValidators (api#111 A4): an
// operation that sets its own ETag, Last-Modified or Cache-Control still
// answers an accepting request with no validator, no-store and noindex, so a
// revalidation can never be answered 304 with gated figures.
func TestAPersonalAnswerDropsTheOperationsOwnValidators(t *testing.T) {
	req.Covers(t, "FR-PARK-003", "SEC-030")
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/v1/parking-options?accept_terms=sid-terms-1", nil)
	answerPersonally(humatest.NewContext(nil, r, w), func(c huma.Context) {
		c.SetHeader("ETag", `"op"`)
		c.SetHeader("Last-Modified", "Sun, 20 Dec 2026 09:00:00 GMT")
		c.SetHeader("Cache-Control", "private, max-age=60")
		c.SetStatus(http.StatusOK)
		_, _ = c.BodyWriter().Write([]byte("{}"))
	})
	h := w.Header()
	if w.Code != http.StatusOK || h.Get("ETag") != "" || h.Get("Last-Modified") != "" ||
		h.Get("Cache-Control") != "no-store" || h.Get("X-Robots-Tag") != "noindex" || w.Body.String() != "{}" {
		t.Fatalf("%d %v %q", w.Code, h, w.Body.String())
	}
}
