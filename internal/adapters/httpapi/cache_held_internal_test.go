package httpapi

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// heldContext is a sendContext with a request context: what sendEntry
// reads the request id from.
type heldContext struct{ sendContext }

func (h *heldContext) Context() context.Context { return context.Background() }

// A held answer is replayed within its max-age; past it, within its
// stale-while-revalidate, only while another request reads it again (that
// one reads; every other is answered from the copy); never past both, nor
// under another licence register, nor at its bound, nor without versions,
// nor once its body is dropped.
func TestAHeldAnswerIsReplayedStaleOnlyWhileItIsReadAgain(t *testing.T) {
	req.Covers(t, "NFR-PERF-005")
	at := time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)
	now := at
	s := &server{cfg: config.Defaults(), now: func() time.Time { return now }, at: func() time.Time { return now }, results: newResultCache(config.Defaults().Cache)}
	vs := provenance.Versions{Register: "r"}
	e := &entry{key: "k", register: "r", body: []byte(`{"data":{"a":1},"meta":{}}`), header: http.Header{}, built: at, stale: 5 * time.Minute, maxAge: time.Minute}
	hold(e, s.cfg.Cache.PagesMaxAge, s.cfg.Cache.PagesStaleWhileRevalidate)
	if !e.held || e.maxAge != 30*time.Second || e.swr != time.Minute || !e.keep.Equal(at.Add(5*time.Minute)) {
		t.Fatalf("held %v, max-age %s, swr %s, keep %v", e.held, e.maxAge, e.swr, e.keep)
	}
	replays := func(e *entry, vs provenance.Versions, versioned bool) bool {
		return s.replayHeld(&heldContext{sendContext{header: http.Header{}}}, e, "k", "", vs, versioned, now)
	}
	if !replays(e, vs, true) {
		t.Fatal("not replayed within its max-age")
	}
	now = at.Add(40 * time.Second)
	if replays(e, vs, true) {
		t.Fatal("replayed stale with no request reading it again")
	}
	f, _ := s.results.join("k")
	if !replays(e, vs, true) {
		t.Fatal("not replayed stale while another request reads it again")
	}
	now = at.Add(90 * time.Second)
	if replays(e, vs, true) {
		t.Fatal("replayed past its stale-while-revalidate")
	}
	s.results.land("k", f, nil, nil)
	now = at
	bound := *e
	bound.bound = at
	bare := *e
	bare.body = nil
	for name, ok := range map[string]bool{
		"another register": replays(e, provenance.Versions{Register: "r2"}, true),
		"no versions":      replays(e, vs, false),
		"at its bound":     replays(&bound, vs, true),
		"no body":          replays(&bare, vs, true),
		"not held":         replays(&entry{body: e.body, register: "r"}, vs, true),
		"no stored answer": replays(nil, vs, true),
	} {
		if ok {
			t.Errorf("replayed with %s", name)
		}
	}
	// An answer with no stale allowance (a no-stale family) has no
	// stale-while-revalidate: past its max-age it is not replayed, though
	// another request reads it again.
	strict := &entry{key: "k", register: "r", body: e.body, header: http.Header{}, built: at, maxAge: time.Minute}
	if hold(strict, s.cfg.Cache.PagesMaxAge, s.cfg.Cache.PagesStaleWhileRevalidate); strict.swr != 0 || !strict.keep.Equal(at.Add(30*time.Second)) {
		t.Fatalf("no stale allowance: swr %s, keep %v", strict.swr, strict.keep)
	}
	now = at.Add(31 * time.Second)
	f, _ = s.results.join("k")
	if replays(strict, vs, true) {
		t.Fatal("an answer with no stale allowance was replayed past its max-age")
	}
	s.results.land("k", f, nil, nil)
	now = at
	// An unversioned answer is not held: never stored, no validator.
	u := &entry{unversioned: true, body: e.body}
	if hold(u, time.Minute, 0); u.held || u.etag != "" {
		t.Fatal("an unversioned answer was held")
	}
}

// A held answer's validator is the hash of its data: its meta does not move
// it, its rows, its key and its register do; a body with no data member is
// hashed whole.
func TestAHeldAnswersValidatorIsItsData(t *testing.T) {
	req.Covers(t, "NFR-PERF-005")
	a := dataETag("k", "r", []byte(`{"data":{"a":1},"meta":{"generatedAt":"1"}}`))
	if a != dataETag("k", "r", []byte(`{"data":{"a":1},"meta":{"generatedAt":"2"}}`)) {
		t.Error("the meta moved the validator")
	}
	for name, other := range map[string]string{
		"rows":     dataETag("k", "r", []byte(`{"data":{"a":2},"meta":{"generatedAt":"1"}}`)),
		"key":      dataETag("k2", "r", []byte(`{"data":{"a":1},"meta":{"generatedAt":"1"}}`)),
		"register": dataETag("k", "r2", []byte(`{"data":{"a":1},"meta":{"generatedAt":"1"}}`)),
	} {
		if other == a {
			t.Errorf("the %s did not move the validator", name)
		}
	}
	if dataETag("k", "r", []byte(`[1]`)) == dataETag("k", "r", []byte(`[2]`)) {
		t.Error("a body with no data member is not hashed whole")
	}
}
