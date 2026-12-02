package httpapi_test

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/app/auth"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/buildinfo"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// nowCounting counts Germany now's reads and answers at the rig's clock,
// as the service does.
type nowCounting struct {
	*fakeFeatures
	reads atomic.Int32
	clock *clock
}

func (n *nowCounting) Now(ctx context.Context, key access.Record, topics []now.Topic) (features.NowAnswer, error) {
	n.reads.Add(1)
	a, err := n.fakeFeatures.Now(ctx, key, topics)
	a.Meta.At = n.clock.now()
	return a, err
}

// nowRig serves Germany now through the result cache, its one tile asked
// again every cadence and read from a family whose own domain allows a day.
func nowRig(t *testing.T, outcome now.Outcome, cadence time.Duration, p auth.Principal) (http.Handler, *nowCounting, *clock) {
	t.Helper()
	places := provenance.Family{
		Source:     access.Source{Family: "src-zeta-places", Domain: "places", Publisher: "P", AttributionText: "T", Licence: "L", LicenceURL: "https://licences.example/z"},
		StaleAfter: 24 * time.Hour, DataAsOf: tp(fixedNow.Add(-time.Hour)), Version: "z1",
	}
	f := everyAnswer()
	f.objects.now = features.NowAnswer{Meta: features.Answer[struct{}]{Families: []provenance.Family{places}}, Tiles: []features.NowTile{
		{Topic: now.Station, Outcome: outcome, Cadence: cadence, Seen: now.Seen{At: fixedNow.Add(-time.Minute), StaleAfter: 30 * time.Minute},
			Sources: []string{"src-zeta-places"}, Missing: []string{}, Stations: &now.StationFigures{}},
	}}
	c := &clock{t: fixedNow}
	n := &nowCounting{fakeFeatures: f, clock: c}
	h, err := httpapi.NewHandler(httpapi.Deps{
		Config: config.Defaults(), Build: buildinfo.Info{Version: "t", Commit: "c"}, ContractVersion: "0.1", Now: c.now,
		Auth: &lockedAuth{p: p}, Sources: &fakeSources{register: fixtureRegister}, Features: n,
		Versions: &fakeVersions{vs: map[string]string{"src-zeta-places": "z1"}, register: "reg-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return h, n, c
}

// maxAge is the max-age a Cache-Control states, or -1.
func maxAge(cc string) int {
	for part := range strings.SplitSeq(cc, ",") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(part), "max-age="); ok {
			if n, err := strconv.Atoi(v); err == nil {
				return n
			}
		}
	}
	return -1
}

// TestGermanyNowIsServedFromTheCacheWithinItsCadence: the second request is
// the stored answer, with no second read; the answer is kept no longer than
// its tile's cadence, though its family's domain would allow a day; past the
// cadence it is read again.
func TestGermanyNowIsServedFromTheCacheWithinItsCadence(t *testing.T) {
	req.Covers(t, "NFR-PERF-005")
	h, n, c := nowRig(t, now.OutcomeOK, time.Minute, featureScopes())
	const target = "/v1/germany/now?needs=station"
	first := do(t, h, http.MethodGet, target, bearer)
	if first.Code != http.StatusOK {
		t.Fatalf("first: %d %s", first.Code, first.Body)
	}
	if age := maxAge(first.Header().Get("Cache-Control")); age <= 0 || age > 60 {
		t.Fatalf("Cache-Control %q: want a max-age within the 60 s cadence", first.Header().Get("Cache-Control"))
	}
	second := do(t, h, http.MethodGet, target, bearer)
	if second.Code != http.StatusOK || n.reads.Load() != 1 || second.Header().Get("Age") != "0" {
		t.Fatalf("the repeat was not served from the cache: %d, %d reads, Age %q", second.Code, n.reads.Load(), second.Header().Get("Age"))
	}
	c.add(59 * time.Second)
	if do(t, h, http.MethodGet, target, bearer); n.reads.Load() != 1 {
		t.Fatalf("within the cadence: %d reads", n.reads.Load())
	}
	c.add(2 * time.Second)
	if w := do(t, h, http.MethodGet, target, bearer); w.Code != http.StatusOK || n.reads.Load() != 2 {
		t.Fatalf("past the cadence: %d, %d reads", w.Code, n.reads.Load())
	}
}

// TestGermanyNowWithAFailedTileIsNotStored: a tile whose read failed or
// missed its deadline may answer on the next request, so the answer is
// sent unstored and read again.
func TestGermanyNowWithAFailedTileIsNotStored(t *testing.T) {
	req.Covers(t, "NFR-PERF-005")
	for _, o := range []now.Outcome{now.OutcomeUnavailable, now.OutcomeTimeout} {
		h, n, _ := nowRig(t, o, time.Minute, featureScopes())
		w := do(t, h, http.MethodGet, "/v1/germany/now?needs=station", bearer)
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: %d, Cache-Control %q", o, w.Code, w.Header().Get("Cache-Control"))
		}
		if do(t, h, http.MethodGet, "/v1/germany/now?needs=station", bearer); n.reads.Load() != 2 {
			t.Fatalf("%s: %d reads, want 2", o, n.reads.Load())
		}
	}
}

// TestGermanyNowAndTheCatalogueNeedTheSiteScope: a key whose plan lacks the
// scope site is refused both, before anything is read.
func TestGermanyNowAndTheCatalogueNeedTheSiteScope(t *testing.T) {
	p := featureScopes()
	p.Key.Plan.Scopes = slices.DeleteFunc(slices.Clone(p.Key.Plan.Scopes), func(s access.Scope) bool { return s == access.ScopeSite })
	h, n, _ := nowRig(t, now.OutcomeOK, time.Minute, p)
	for _, target := range []string{"/v1/germany/now", "/v1/catalogue/stations"} {
		assertProblem(t, do(t, h, http.MethodGet, target, bearer), http.StatusForbidden, "scope-denied")
	}
	if n.reads.Load() != 0 {
		t.Fatalf("a refused key read Germany now %d times", n.reads.Load())
	}
}
