package httpapi_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// assertPersonal checks the headers of an answer to a request that accepts
// terms (api#111 A4): no-store, noindex, and no validator.
func assertPersonal(t *testing.T, name string, w *httptest.ResponseRecorder) {
	t.Helper()
	h := w.Header()
	if h.Get("Cache-Control") != "no-store" || h.Get("X-Robots-Tag") != "noindex" || h.Get("ETag") != "" || h.Get("Last-Modified") != "" || h.Get("Age") != "" {
		t.Errorf("%s: %d, Cache-Control %q, X-Robots-Tag %q, ETag %q, Last-Modified %q, Age %q", name, w.Code,
			h.Get("Cache-Control"), h.Get("X-Robots-Tag"), h.Get("ETag"), h.Get("Last-Modified"), h.Get("Age"))
	}
}

// TestAnAcceptedAnswerIsNeverStoredNorRevalidated (api#111 A4): the lorry-park
// occupancy the SID's terms gate is given to the request that accepts them
// alone. Its answer is sent no-store and noindex with no ETag, the result
// cache neither keeps it nor answers it from what it keeps, and no
// If-None-Match, not even the ETag of the same question asked without the
// acceptance, turns it into a 304: every accepting request reads afresh.
// The same question without the acceptance stays cached, as before.
func TestAnAcceptedAnswerIsNeverStoredNorRevalidated(t *testing.T) {
	req.Covers(t, "FR-PARK-003", "SEC-030")
	r := newCacheRig(t, config.Defaults(), "v1")
	fam := terms
	fam.Version = "p1"
	r.features.parking = features.Answer[parking.Site]{
		Items: []parking.Site{{ID: "pk-01-0000", Family: fam.Source.Family, Kind: parking.KindTruckParking, TermsRequired: true,
			Occupancy: &parking.Occupancy{Free: ip(3), Total: ip(40), State: parking.StateFree, ObservedAt: fixedNow.Add(-time.Minute), Family: fam.Source.Family}}},
		Families: []provenance.Family{fam}, At: fixedNow,
	}
	const plain = "/v1/parking-options?at=52.52,13.405&kind=truck"
	const accepted = plain + "&accept_terms=sid-terms-1"
	get := func(target, inm string) *httptest.ResponseRecorder {
		return do(t, r.h, http.MethodGet, target, http.Header{"Authorization": {"Bearer x"}, "If-None-Match": {inm}})
	}

	first := get(plain, "")
	etag := first.Header().Get("ETag")
	if first.Code != http.StatusOK || etag == "" || first.Header().Get("X-Robots-Tag") != "" {
		t.Fatalf("without the acceptance: %d %v", first.Code, first.Header())
	}
	if w := get(plain, etag); w.Code != http.StatusNotModified || r.features.parkCalls.Load() != 1 {
		t.Fatalf("without the acceptance, revalidated: %d, %d reads", w.Code, r.features.parkCalls.Load())
	}

	for i, inm := range []string{"", etag, "*", etag} {
		w := get(accepted, inm)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "pk-01-0000") {
			t.Fatalf("accepted %d (If-None-Match %q): %d %s", i, inm, w.Code, w.Body)
		}
		assertPersonal(t, "accepted", w)
		if got := r.features.parkCalls.Load(); got != int32(2+i) {
			t.Fatalf("accepted %d: %d reads, want %d: an accepting request reads afresh", i, got, 2+i)
		}
	}
	// the motorway's parking reads the acceptance too
	assertPersonal(t, "motorway", get("/v1/motorways/A7/parking-options?accept_terms=sid-terms-1", ""))
	// the overview reads it as well
	assertPersonal(t, "overview", get("/v1/places/pl-1/overview?accept_terms=sid-terms-1", ""))

	// an operation the terms do not gate ignores the parameter, and its
	// answer is cached as before
	if w := get(chargingURL+"&accept_terms=sid-terms-1", ""); w.Code != http.StatusOK || w.Header().Get("ETag") == "" || w.Header().Get("X-Robots-Tag") != "" {
		t.Fatalf("charging with the parameter: %d %v", w.Code, w.Header())
	}
}

// TestAnAcceptingRequestIsPersonalWhateverItsAnswer: a refusal of terms that
// are not current, and an answer with the cache switched off, carry the same
// headers; the access log names no part of the query (no acceptance, no
// position); and the place-cards bundle hands no acceptance to its cards,
// so it never serves the figures the terms gate.
func TestAnAcceptingRequestIsPersonalWhateverItsAnswer(t *testing.T) {
	req.Covers(t, "FR-PARK-003", "SEC-030")
	texts := []access.TermsText{{Gate: "sid-terms-1", ID: "sid-terms", Version: "1", EffectiveOn: time.Date(2026, 10, 27, 0, 0, 0, 0, time.UTC), Lang: "de", Binding: true,
		Heading: "2. Lkw", Body: "Angaben ...", URL: "https://viafrei.de/nutzungsbedingungen", ProviderURL: "https://provider.example/terms"}}
	var log bytes.Buffer
	stale := featureHandler(t, config.Defaults(), &fakeFeatures{err: &features.TermsRefusal{Texts: texts}}, &log)
	w := do(t, stale, http.MethodGet, "/v1/parking-options?at=52.52,13.405&accept_terms=sid-terms-0", bearer)
	assertProblem(t, w, http.StatusForbidden, "terms-not-accepted")
	assertPersonal(t, "refused", w)
	for _, leak := range []string{"accept_terms", "sid-terms", "52.52", "13.405"} {
		if strings.Contains(log.String(), leak) {
			t.Errorf("the log names %q: %s", leak, log.String())
		}
	}
	if !strings.Contains(log.String(), `"path":"/v1/parking-options"`) {
		t.Errorf("no access line: %s", log.String())
	}

	off := config.Defaults()
	off.Cache.Enabled = false
	f := everyAnswer()
	w = do(t, featureHandler(t, off, f, nil), http.MethodGet, "/v1/parking-options?at=52.52,13.405&accept_terms=sid-terms-1", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("cache off: %d %s", w.Code, w.Body)
	}
	assertPersonal(t, "cache off", w)

	f = everyAnswer()
	w = do(t, featureHandler(t, config.Defaults(), f, nil), http.MethodGet, "/v1/place-cards?at=52.52,13.405&accept_terms=sid-terms-1", bearer)
	if w.Code != http.StatusOK || f.gotAccept != nil || w.Header().Get("X-Robots-Tag") != "" {
		t.Fatalf("place cards: %d, accepted %v, %v", w.Code, f.gotAccept, w.Header())
	}
}
