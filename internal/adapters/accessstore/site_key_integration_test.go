//go:build integration

package accessstore_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// The site's own key (issue 335): a key of ViaFrei's own audience on a plan
// of its own, with its own quota, beside the MCP server's key. Nothing in
// the code knows the site: its key, plan and quota are access-store data the
// operator sets with `keys plan` and `keys issue`, so a change is a
// configuration change, not a build.

// ownKeyOn issues a key of ViaFrei's own audience on a new plan of the
// critical tier with every scope, every fixture family and a day quota.
func (s limitedStack) ownKeyOn(t *testing.T, label string, day int64) access.Key {
	t.Helper()
	planSeq++
	name := fmt.Sprintf("%s-%d", label, planSeq)
	p := access.Plan{Name: name, UseClass: "consumer", Tier: "critical", Scopes: access.Scopes, Sources: allFamilies, Rate: 1000, Burst: 1000, QuotaDay: day}
	if err := s.keys.PutPlan(bounded(t), p, "tester"); err != nil {
		t.Fatal(err)
	}
	key, err := s.keys.IssueAs(bounded(t), access.AudienceOwn, name, "ViaFrei "+label, "ops@example.test", 0, "tester")
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// refusedForQuota fails the test unless w is the documented quota refusal:
// 429, the quota-exceeded problem, a Retry-After of at least a second and
// the RateLimit fields of the key's policy.
func refusedForQuota(t *testing.T, what string, w *httptest.ResponseRecorder) {
	t.Helper()
	ra, err := strconv.Atoi(w.Header().Get("Retry-After"))
	if w.Code != http.StatusTooManyRequests || !strings.Contains(w.Body.String(), "/problems/quota-exceeded") ||
		err != nil || ra < 1 || w.Header().Get("RateLimit-Policy") == "" || w.Header().Get("RateLimit") == "" {
		t.Fatalf("%s: want the quota refusal, got %d %v %s", what, w.Code, w.Header(), w.Body)
	}
}

// TestTheSiteKeyIsAcceptedAndAMissingOrRevokedKeyRefused is acceptance
// criterion 1: the site's key reads, a request without a key and the
// site's key once revoked are refused.
func TestTheSiteKeyIsAcceptedAndAMissingOrRevokedKeyRefused(t *testing.T) {
	req.Covers(t, "SEC-001", "SEC-042")
	s := newLimitedStack(t, 0)
	site := s.ownKeyOn(t, "site", 0)
	if w := s.get(t, site.Full); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"name":"site-`) {
		t.Fatalf("the site's key: %d %s", w.Code, w.Body)
	}
	if w := s.get(t, ""); w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "/problems/missing-key") {
		t.Fatalf("no key: %d %s", w.Code, w.Body)
	}
	if err := s.keys.Revoke(bounded(t), site.ID, "test", "tester"); err != nil {
		t.Fatal(err)
	}
	// A new instance reads the key afresh; a running one within
	// auth.revocation_propagation (TestKeyRefusalsEndToEnd, the refresh).
	if w := newLimitedStack(t, 0).get(t, site.Full); w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "/problems/key-revoked") {
		t.Fatalf("the revoked site key: %d %s", w.Code, w.Body)
	}
}

// TestTheSitesQuotaIsItsOwn is acceptance criteria 2 and 3: the site's and
// the MCP server's keys each have their own quota, so either used up leaves
// the other's intact; at exactly the quota the next request is refused with
// the documented answer and Retry-After, while the request that reaches it
// passes.
func TestTheSitesQuotaIsItsOwn(t *testing.T) {
	req.Covers(t, "RATE-003", "RATE-004", "RATE-006")
	const quota = 3
	s := newLimitedStack(t, 0)
	site, mcp := s.ownKeyOn(t, "site", quota), s.ownKeyOn(t, "mcp", quota)
	useUp := func(name string, k access.Key) {
		t.Helper()
		for i := range quota {
			if w := s.get(t, k.Full); w.Code != http.StatusOK {
				t.Fatalf("%s, request %d of a quota of %d: %d %s", name, i+1, quota, w.Code, w.Body)
			}
		}
		refusedForQuota(t, name+" past its quota", s.get(t, k.Full))
	}
	// A full MCP key leaves the site's quota intact: all of it passes, and
	// the site key is refused at exactly its own quota.
	useUp("the MCP key", mcp)
	useUp("the site key beside a used-up MCP key", site)
	// The reverse, with a fresh MCP key (the first one is used up): a
	// used-up site key leaves an MCP key's quota intact.
	useUp("an MCP key beside a used-up site key", s.ownKeyOn(t, "mcp", quota))
	refusedForQuota(t, "the used-up site key, still", s.get(t, site.Full))
}

// TestTheSiteKeyIsUnderTheLicenceGate is acceptance criterion 4: the
// site's key is gated as any other. A family whose terms a person must
// accept before it is shown (the lorry parking occupancy) is not in the
// site key's machine-readable list of its sources, and a family the terms
// grant no use class is never served, own key or not.
func TestTheSiteKeyIsUnderTheLicenceGate(t *testing.T) {
	req.Covers(t, "SEC-030", "SEC-034")
	s := newLimitedStack(t, 0)
	site := s.ownKeyOn(t, "site", 0)
	got := s.families(t, site.Full)
	if !slices.Contains(got, "charge_alpha") {
		t.Fatalf("the site key reads none of its plan's families: %v", got)
	}
	for _, f := range []string{"truckpark_sid_dyn", "roads_epsilon"} {
		if slices.Contains(got, f) {
			t.Errorf("the site key's sources list %s: %v", f, got)
		}
	}
}

// TestTheSiteKeyNeverLeaves is acceptance criterion 5: the site's key,
// presented in both headers, answered and refused, appears in no log line,
// no answer and no usage record; only its public id is recorded. The API
// has no metrics surface (no exporter, no metric labels), so the
// criterion's "metric label" part holds with nothing to check.
func TestTheSiteKeyNeverLeaves(t *testing.T) {
	req.Covers(t, "SEC-012")
	s := newLimitedStack(t, 0)
	site := s.ownKeyOn(t, "site", 1)
	var answers []string
	for _, header := range []string{"Authorization", "X-API-Key"} {
		for range 2 { // the second is the quota refusal (on the first header)
			r := httptest.NewRequestWithContext(bounded(t), http.MethodGet, "/v1/key", nil)
			v := site.Full
			if header == "Authorization" {
				v = "Bearer " + v
			}
			r.Header.Set(header, v)
			w := httptest.NewRecorder()
			s.h.ServeHTTP(w, r)
			answers = append(answers, fmt.Sprint(w.Code, w.Header(), w.Body.String()))
		}
	}
	if !strings.Contains(answers[1], "/problems/quota-exceeded") {
		t.Fatalf("no refusal was tested: %s", answers[1])
	}
	if rep := s.meter.Flush(bounded(t)); rep.Err != nil {
		t.Fatal(rep.Err)
	}
	rows, err := s.keys.Usage(bounded(t), site.ID, time.Hour)
	if err != nil || len(rows) == 0 {
		t.Fatalf("usage: %v %+v", err, rows)
	}
	for where, text := range map[string]string{"the log": s.log.String(), "the answers": strings.Join(answers, "\n"), "the usage": fmt.Sprintf("%+v", rows)} {
		if strings.Contains(text, site.Secret) || strings.Contains(text, site.Full) {
			t.Errorf("the site key reached %s", where)
		}
	}
	// The checks above read a log that holds a line for every request, and
	// usage records that name the key by its public id (the log names no
	// key at all), so they read what the requests left behind.
	if n := strings.Count(s.log.String(), `"path":"/v1/key"`); n != len(answers) {
		t.Errorf("the log holds %d request lines for %d requests:\n%s", n, len(answers), s.log)
	}
	if rows[0].Key != site.ID {
		t.Errorf("the usage names %q, not the key's public id", rows[0].Key)
	}
}
