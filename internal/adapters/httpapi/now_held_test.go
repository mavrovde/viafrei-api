package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/app/auth"
	"github.com/mavrovde/viafrei-api/internal/buildinfo"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// nowHeldRig is nowRig under cfg, with its versions at hand: a family's
// new version is what made every request read Germany now again.
func nowHeldRig(t *testing.T, cfg *config.Config) (http.Handler, *nowCounting, *clock, *fakeVersions) {
	t.Helper()
	_, n, c := nowRig(t, now.OutcomeOK, time.Minute, featureScopes())
	v := &fakeVersions{vs: map[string]string{"src-zeta-places": "z1"}, register: "reg-1"}
	h, err := httpapi.NewHandler(httpapi.Deps{
		Config: cfg, Build: buildinfo.Info{Version: "t", Commit: "c"}, ContractVersion: "0.1", Now: c.now,
		Auth: &lockedAuth{p: featureScopes()}, Sources: &fakeSources{register: fixtureRegister}, Features: n, Versions: v,
	})
	if err != nil {
		t.Fatal(err)
	}
	return h, n, c, v
}

const nowTarget = "/v1/germany/now?needs=station"

// revalidate is the bearer header with If-None-Match etag.
func revalidate(etag string) http.Header {
	h := bearer.Clone()
	h.Set("If-None-Match", etag)
	return h
}

// Germany now is held (cache.now_max_age): replayed as of its read though a
// family took a new version since, its Cache-Control states the hold and
// the stale-while-revalidate, and its ETag is the hash of its data, so a
// revalidation within the hold is a 304.
func TestGermanyNowIsHeldAsOfItsRead(t *testing.T) {
	req.Covers(t, "NFR-PERF-005")
	h, n, c, v := nowHeldRig(t, config.Defaults())
	first := do(t, h, http.MethodGet, nowTarget, bearer)
	etag := first.Header().Get("ETag")
	if first.Code != http.StatusOK || etag == "" || first.Header().Get("Cache-Control") != "private, max-age=60, stale-while-revalidate=60" {
		t.Fatalf("first: %d %q %q", first.Code, etag, first.Header().Get("Cache-Control"))
	}
	c.add(10 * time.Second)
	v.change(func(v *fakeVersions) { v.vs["src-zeta-places"] = "z2" })
	if w := do(t, h, http.MethodGet, nowTarget, bearer); w.Code != http.StatusOK || n.reads.Load() != 1 || w.Header().Get("Age") != "10" {
		t.Fatalf("a new version within the hold: %d, %d reads, Age %q", w.Code, n.reads.Load(), w.Header().Get("Age"))
	}
	if w := do(t, h, http.MethodGet, nowTarget, revalidate(etag)); w.Code != http.StatusNotModified {
		t.Fatalf("a revalidation within the hold: %d", w.Code)
	}
	// Past the hold, with no other request reading it, it is read again.
	c.add(55 * time.Second)
	if w := do(t, h, http.MethodGet, nowTarget, bearer); w.Code != http.StatusOK || n.reads.Load() != 2 || w.Header().Get("Age") != "" {
		t.Fatalf("past the hold: %d, %d reads, Age %q", w.Code, n.reads.Load(), w.Header().Get("Age"))
	}
}

// With cache.now_max_age 0 Germany now is cached as every other answer: a
// family's new version reads it again, and no stale-while-revalidate is
// stated.
func TestGermanyNowIsNotHeldWithItsMaxAgeZero(t *testing.T) {
	req.Covers(t, "NFR-PERF-005")
	cfg := config.Defaults()
	cfg.Cache.NowMaxAge = 0
	h, n, c, v := nowHeldRig(t, cfg)
	first := do(t, h, http.MethodGet, nowTarget, bearer)
	if cc := first.Header().Get("Cache-Control"); first.Code != http.StatusOK || cc != "private, max-age=60" {
		t.Fatalf("first: %d %q", first.Code, cc)
	}
	c.add(10 * time.Second)
	v.change(func(v *fakeVersions) { v.vs["src-zeta-places"] = "z2" })
	if do(t, h, http.MethodGet, nowTarget, bearer); n.reads.Load() != 2 {
		t.Fatalf("a new version read it again %d times, want 2 reads", n.reads.Load())
	}
}

// An own key and a public key on the same plan never share an answer: the
// own key's rows (its own families, the row rule) are never replayed to the
// public one, held or within its hold, nor its validator matched, and each
// is then replayed to its own audience alone.
func TestAnOwnAndAPublicKeyNeverShareAnAnswer(t *testing.T) {
	req.Covers(t, "NFR-PERF-005", "LIC-009")
	_, n, c := nowRig(t, now.OutcomeOK, time.Minute, featureScopes())
	own := featureScopes()
	own.Key.Audience = access.AudienceOwn
	public := featureScopes()
	public.Key.Audience = access.AudiencePublic
	a := &lockedAuth{p: own}
	h, err := httpapi.NewHandler(httpapi.Deps{
		Config: config.Defaults(), Build: buildinfo.Info{Version: "t", Commit: "c"}, ContractVersion: "0.1", Now: c.now,
		Auth: a, Sources: &fakeSources{register: fixtureRegister}, Features: n,
		Versions: &fakeVersions{vs: map[string]string{"src-zeta-places": "z1"}, register: "reg-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	as := func(p auth.Principal, header http.Header) *httptest.ResponseRecorder {
		a.mu.Lock()
		a.p = p
		a.mu.Unlock()
		return do(t, h, http.MethodGet, nowTarget, header)
	}
	ownETag := as(own, bearer).Header().Get("ETag")
	if w := as(public, revalidate(ownETag)); w.Code != http.StatusOK || n.reads.Load() != 2 || w.Header().Get("Age") != "" {
		t.Fatalf("the public key was answered from the own key's read: %d, %d reads, Age %q", w.Code, n.reads.Load(), w.Header().Get("Age"))
	}
	for _, p := range []auth.Principal{own, public} {
		if w := as(p, bearer); w.Code != http.StatusOK || n.reads.Load() != 2 || w.Header().Get("Age") != "0" {
			t.Fatalf("%s: not replayed from its own read: %d, %d reads, Age %q", p.Key.Audience, w.Code, n.reads.Load(), w.Header().Get("Age"))
		}
	}
}
