package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/rules"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func (f *fakeFeatures) LorryBanOutlook(_ context.Context, key access.Record, states []string, days int) (rules.BanOutlook, features.Answer[struct{}], error) {
	f.record(func() { f.gotKey, f.gotStates, f.gotDays = key, states, days })
	at := fixedNow
	if !f.outlookAt.IsZero() {
		at = f.outlookAt
	}
	return rules.LorryBanOutlook(states, at, days), features.Answer[struct{}]{Families: []provenance.Family{rulesFamily}, At: fixedNow}, f.err
}

// The outlook at 03:30 Berlin on the Sunday the clocks go forward: today's
// ban until 22:00 CEST, the Länder once each in their asked order, the
// Easter holidays after it and the stop at the first whole-route day.
func TestLorryBanOutlookAnswer(t *testing.T) {
	req.Covers(t, "FR-RULES-001", "ENV-040")
	f := everyAnswer()
	w := do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/lorry-rules/outlook?states=14,09,14&days=7", bearer)
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if !slices.Equal(f.gotStates, []string{"14", "09"}) || f.gotDays != 7 {
		t.Errorf("asked %v %d", f.gotStates, f.gotDays)
	}
	body := decode(t, w)
	data, _ := body["data"].(map[string]any)
	now, _ := data["now"].(map[string]any)
	if now["date"] != "2026-03-29" || now["sunday"] != true || now["holiday"] != nil || now["wholeRoute"] != true ||
		now["fromLocal"] != "2026-03-29T00:00:00+01:00" || now["untilLocal"] != "2026-03-29T22:00:00+02:00" || data["until"] != "2026-03-29T20:00:00Z" {
		t.Errorf("now %v until %v", now, data["until"])
	}
	next, _ := data["next"].([]any)
	n0, _ := next[0].(map[string]any)
	if len(next) != 1 || n0["date"] != "2026-04-03" || n0["holiday"] != rules.HolidayKarfreitag || n0["sunday"] != false {
		t.Errorf("next %v", next)
	}
	if s, ok := data["summerSaturdays"].([]any); !ok || len(s) != 0 {
		t.Errorf("summer %v", data["summerSaturdays"])
	}
	if data["reviewedOn"] != rules.LorryBanReviewed || data["disclaimer"] != rules.Disclaimer {
		t.Errorf("data %v", data)
	}
	if attr, _ := meta(t, body)["attribution"].([]any); len(attr) != 1 {
		t.Errorf("attribution %v", attr)
	}

	f = everyAnswer()
	body = decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/lorry-rules/outlook?states=08", bearer))
	if f.gotDays != 7 {
		t.Errorf("default days %d", f.gotDays)
	}
	if d, _ := body["data"].(map[string]any); d["now"] == nil {
		t.Errorf("data %v", d)
	}

	// A Friday in July: the summer Saturday, then the Sunday it stops at.
	f = everyAnswer()
	f.outlookAt = time.Date(2026, 7, 10, 8, 0, 0, 0, time.UTC)
	body = decode(t, do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/lorry-rules/outlook?states=09", bearer))
	if d, _ := body["data"].(map[string]any); fmt.Sprint(d["summerSaturdays"]) != "[2026-07-11]" || d["now"] != nil || d["until"] != nil {
		t.Errorf("data %v", d)
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), nil, nil), http.MethodGet, "/v1/lorry-rules/outlook?states=09", bearer), 404, "feature-disabled")
}

func TestLorryBanOutlookRefusals(t *testing.T) {
	req.Covers(t, "FR-RULES-001", "NFR-SEC-002")
	h := featureHandler(t, config.Defaults(), everyAnswer(), nil)
	for _, q := range []string{"", "?states=17", "?states=9", "?states=09;14", "?states=09&days=32", "?states=09&days=-1"} {
		assertProblem(t, do(t, h, http.MethodGet, "/v1/lorry-rules/outlook"+q, bearer), 400, "invalid-parameter")
	}
	assertProblem(t, do(t, featureHandler(t, config.Defaults(), &fakeFeatures{err: access.ErrNonePermitted}, nil), http.MethodGet, "/v1/lorry-rules/outlook?states=09", bearer), 403, "source-not-permitted")
}
