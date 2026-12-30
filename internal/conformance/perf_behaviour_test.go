package conformance_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/app/admission"
	"github.com/mavrovde/viafrei-api/internal/app/auth"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/rules"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// cachedFeatures answers the charging operation from one family of a
// given domain, padded to a given number of sites, and counts its reads.
type cachedFeatures struct {
	laterFeatures
	domain string
	sites  int
	reads  atomic.Int32
	down   atomic.Bool // storage fails every read
}

func (f *cachedFeatures) Charging(context.Context, access.Record, energy.Query) (features.Answer[energy.Site], error) {
	f.reads.Add(1)
	if f.down.Load() {
		return features.Answer[energy.Site]{}, store.ErrUnavailable
	}
	fam := provenance.Family{Source: access.Source{Family: "fam-" + f.domain, Domain: f.domain, Publisher: "P",
		AttributionText: "T", Licence: "L", LicenceURL: "https://licences.example/l"}, StaleAfter: time.Hour, Version: "1"}
	items := make([]energy.Site, f.sites)
	for i := range items {
		items[i] = energy.Site{ID: fmt.Sprintf("cs-%04d", i), Family: fam.Source.Family, Access: energy.AccessPublic}
	}
	return features.Answer[energy.Site]{Items: items, Families: []provenance.Family{fam}, At: time.Now()}, nil
}

func (f *cachedFeatures) Parking(context.Context, access.Record, parking.Query) (features.Answer[parking.Site], error) {
	return features.Answer[parking.Site]{}, nil
}

func (f *cachedFeatures) Overview(context.Context, access.Record, features.OverviewQuery) (features.Overview, error) {
	return features.Overview{}, features.ErrNoPart
}

func (f *cachedFeatures) MotorwayConditions(context.Context, access.Record, roads.CorridorQuery) (features.Conditions, error) {
	return features.Conditions{}, nil
}

func (f *cachedFeatures) RoadConditions(context.Context, access.Record, roads.AreaQuery) (features.Conditions, error) {
	return features.Conditions{}, nil
}

func (f *cachedFeatures) RoadSituation(context.Context, access.Record, string) (features.Answer[roads.Situation], error) {
	return features.Answer[roads.Situation]{}, nil
}

func (f *cachedFeatures) WeatherRisk(context.Context, access.Record, weather.Query) (features.WeatherRisk, error) {
	return features.WeatherRisk{}, nil
}

func (f *cachedFeatures) DrivingRules(context.Context, access.Record, string) (rules.Topic, features.Answer[rules.Rule], error) {
	return rules.Topic{}, features.Answer[rules.Rule]{}, nil
}

func (f *cachedFeatures) LorryBanOutlook(context.Context, access.Record, []string, int) (rules.BanOutlook, features.Answer[struct{}], error) {
	return rules.BanOutlook{}, features.Answer[struct{}]{}, nil
}

func (f *cachedFeatures) Stations(context.Context, access.Record, transit.Query) (features.Answer[transit.Station], error) {
	return features.Answer[transit.Station]{}, nil
}

func (f *cachedFeatures) StationPage(context.Context, access.Record, features.StationPageQuery) (features.StationPage, error) {
	return features.StationPage{}, nil
}

func (f *cachedFeatures) StopBoards(context.Context, access.Record, transit.StopBoardsQuery) (features.StopBoards, error) {
	return features.StopBoards{}, nil
}

func (f *cachedFeatures) Departures(context.Context, access.Record, transit.DepartureQuery) (features.Board, error) {
	return features.Board{}, nil
}

// countedVersions answers one fixed version for every family and counts
// its reads.
type countedVersions struct{ reads atomic.Int32 }

func (v *countedVersions) FreshnessVersions(context.Context) (provenance.Versions, error) {
	v.reads.Add(1)
	return provenance.Versions{Families: map[string]string{
		"fam-places": "1", "fam-roads": "1", "fam-energy": "1", "fam-parking": "1", "fam-transit": "1",
		"fam-accessibility": "1", "fam-weather": "1", "fam-rules": "1", "fam-other": "1",
	}}, nil
}

// cacheRun sends the same charging request n times, pause apart on the
// handler's clock, and
// reports the last answer's caching headers, the operation's reads and the
// version reads.
func cacheRun(domain string, sites, n int, pause time.Duration) func(t *testing.T, c *config.Config) string {
	return func(t *testing.T, c *config.Config) string {
		t.Helper()
		f, v := &cachedFeatures{domain: domain, sites: sites}, &countedVersions{}
		now := time.Now()
		h, err := httpapi.NewHandler(httpapi.Deps{Config: c, ContractVersion: "0.1", Auth: everyScope{}, Features: f, Versions: v, Now: func() time.Time { return now }})
		if err != nil {
			t.Fatal(err)
		}
		var w *httptest.ResponseRecorder
		for i := range n {
			if i > 0 {
				now = now.Add(pause)
			}
			w = httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/charging-options?at=1,2", nil))
		}
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
		return fmt.Sprintf("cache-control=%q etag=%t reads=%d version-reads=%d",
			w.Header().Get("Cache-Control"), w.Header().Get("ETag") != "", f.reads.Load(), v.reads.Load())
	}
}

// cacheAlternate asks two different charging requests, then the first
// again, and reports the operation's reads: with room for one entry the
// first is dropped and read again.
func cacheAlternate(t *testing.T, c *config.Config) string {
	t.Helper()
	f, v := &cachedFeatures{domain: "energy", sites: 1}, &countedVersions{}
	h, err := httpapi.NewHandler(httpapi.Deps{Config: c, ContractVersion: "0.1", Auth: everyScope{}, Features: f, Versions: v})
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []string{"1,2", "3,4", "1,2"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/charging-options?at="+at, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
	}
	return fmt.Sprintf("reads=%d", f.reads.Load())
}

// cacheStale reads a charging answer, then asks again two minutes later
// while storage is down, and reports the status and Age of that answer: the
// stored one served stale, or the refusal.
func cacheStale(domain string) func(t *testing.T, c *config.Config) string {
	return func(t *testing.T, c *config.Config) string {
		t.Helper()
		return staleRun(t, c, domain)
	}
}

func staleRun(t *testing.T, c *config.Config, domain string) string {
	t.Helper()
	// Every answer is past its max-age at the second request, so only the
	// stale allowance can answer it, whatever the domain's max-age.
	second := time.Second
	c.Cache.MaxAge = config.CacheMaxAge{Places: second, Roads: second, Energy: second, Parking: second, Transit: second,
		Accessibility: second, Weather: second, Rules: second, Default: second}
	f, v := &cachedFeatures{domain: domain, sites: 1}, &countedVersions{}
	now := time.Now()
	clock := func() time.Time { return now }
	h, err := httpapi.NewHandler(httpapi.Deps{Config: c, ContractVersion: "0.1", Auth: everyScope{}, Features: f, Versions: v, Now: clock})
	if err != nil {
		t.Fatal(err)
	}
	var w *httptest.ResponseRecorder
	for range 2 {
		w = httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/charging-options?at=1,2", nil))
		now = now.Add(2 * time.Minute)
		f.down.Store(true)
	}
	return fmt.Sprintf("status=%d age=%q", w.Code, w.Header().Get("Age"))
}

// compressedSites is how many sites the compressed answer lists: tens of
// kilobytes, above the default smallest compressed body and below the
// largest a key may set. The OpenAPI document, a megabyte marshalled and
// compressed twice per key, took this test past its bound (TST-012).
const compressedSites = 300

// compressed fetches a charging answer gzip-encoded and reports the coding
// and the encoded size.
func compressed(t *testing.T, c *config.Config) string {
	t.Helper()
	h, err := httpapi.NewHandler(httpapi.Deps{Config: c, ContractVersion: "0.1", Auth: everyScope{},
		Features: &cachedFeatures{domain: "energy", sites: compressedSites}, Versions: &countedVersions{}})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/charging-options?at=1,2", nil)
	r.Header.Set("Accept-Encoding", "gzip")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	return fmt.Sprintf("%s %d", w.Header().Get("Content-Encoding"), w.Body.Len())
}

// perfBehaviours are the behaviours of the caching, compression and
// statement keys.
func perfBehaviours() map[string]behaviour {
	out := map[string]behaviour{
		"http.compress_min_bytes":     {"1048576", compressed},
		"http.compress_level":         {"1", compressed},
		"db.query_exec_mode":          {"exec", poolConfig},
		"db.statement_cache_capacity": {"16", poolConfig},
		"cache.enabled":               {"false", cacheRun("energy", 1, 2, 0)},
		"cache.max_bytes":             {"0", cacheRun("energy", 1, 2, 0)},
		// 40 sites are above 1024 bytes, below the default entry limit.
		"cache.max_entry_bytes": {"1024", cacheRun("energy", 40, 2, 0)},
		// Three requests 150ms apart read the versions once within 1s, twice
		// within 100ms.
		"cache.versions_ttl": {"100ms", cacheRun("energy", 1, 3, 150*time.Millisecond)},
		// Room for one entry: the first request's entry is dropped by the
		// second and read again by the third.
		"cache.max_entries": {"1", cacheAlternate},
		// An answer read two minutes ago is served stale within five
		// minutes, not within one, and never for a family listed.
		"cache.no_stale_families": {"fam-energy", cacheStale("energy")},
		// A card failed for a passing cause caps the bundle's max-age.
		"cache.cards_failed_max_age": {"1s", cardsWithAFailedCard},
		// An answer that lists nothing is kept this long.
		"cache.empty_max_age": {"2s", emptyBaysCacheControl},
		// With no hold the second request reads the finished translation.
		"cache.pending_hold": {"0s", pendingReads},
		// The tier the late cards are admitted in, and their permits.
		"admission.late_cards_tier":     {"bulk", lateCards},
		"admission.late_cards_inflight": {"5", lateCards},
		// The national fuel board's private max-age.
		"cache.fuel_board": {"30s", fuelBoardCacheControl},
		// A motorway page's answer is held this long, then this long more
		// while one request reads it again: its Cache-Control says both.
		"cache.pages_max_age":                {"10s", motorwayPageCacheControl},
		"cache.pages_stale_while_revalidate": {"2m", motorwayPageCacheControl},
		"cache.now_max_age":                  {"10s", germanyNowCacheControl},
		"cache.now_stale_while_revalidate":   {"2m", germanyNowCacheControl},
		"admission.cards_inflight": {"1", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(c.CardsBound())
		}},
	}
	for _, d := range []string{"places", "roads", "energy", "parking", "transit", "accessibility", "weather", "rules", "default"} {
		domain := d
		if d == "default" {
			domain = "other"
		}
		out["cache.max_age."+d] = behaviour{"2h", cacheRun(domain, 1, 1, 0)}
		out["cache.stale_if_error."+d] = behaviour{"1m", cacheStale(domain)}
	}
	return out
}

func (f *cachedFeatures) FuelStations(context.Context, access.Record, energy.FuelQuery) (features.FuelStations, error) {
	return features.FuelStations{}, nil
}

func (f *cachedFeatures) Places(context.Context, access.Record, places.Query) (features.Answer[places.Place], error) {
	return features.Answer[places.Place]{}, nil
}

func (f *cachedFeatures) Facilities(context.Context, access.Record, transit.FacilityQuery) (features.StationFacilities, error) {
	return features.StationFacilities{}, nil
}

func (f *cachedFeatures) StopFacilities(context.Context, access.Record, []string, int) ([]*features.StationFacilities, error) {
	return nil, nil
}

func (f *cachedFeatures) HydrogenStations(context.Context, access.Record, energy.HydrogenQuery) (features.HydrogenStations, error) {
	return features.HydrogenStations{}, nil
}

// cardScopes authenticates every key with the scope site and the parking
// and energy scopes, so listPlaceCards answers.
type cardScopes struct{}

func (cardScopes) Authenticate(context.Context, string, string) (auth.Principal, error) {
	return auth.Principal{Key: access.Record{Plan: access.Plan{Scopes: []access.Scope{"site", "energy", "parking"}}}}, nil
}

// failingParking answers the charging card and fails the parking reads.
type failingParking struct{ cachedFeatures }

func (*failingParking) Parking(context.Context, access.Record, parking.Query) (features.Answer[parking.Site], error) {
	return features.Answer[parking.Site]{}, store.ErrUnavailable
}

func (*failingParking) ParkingBays(context.Context, access.Record, parking.BayQuery) (features.BaysAnswer, error) {
	return features.BaysAnswer{}, store.ErrUnavailable
}

// cardsWithAFailedCard asks listPlaceCards while the charging card answers
// and storage fails the parking cards' reads, and reports the answer's
// Cache-Control.
func cardsWithAFailedCard(t *testing.T, c *config.Config) string {
	t.Helper()
	f := &failingParking{cachedFeatures{domain: "energy", sites: 1}}
	h, err := httpapi.NewHandler(httpapi.Deps{Config: c, ContractVersion: "0.1", Auth: cardScopes{}, Features: f, Versions: &countedVersions{}})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/place-cards?at=1,2", nil)
	r.Header.Set("Authorization", "Bearer k")
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	return w.Header().Get("Cache-Control")
}

// emptyBaysCacheControl is the Cache-Control of a bays answer that lists none.
func emptyBaysCacheControl(t *testing.T, c *config.Config) string {
	t.Helper()
	h, err := httpapi.NewHandler(httpapi.Deps{Config: c, ContractVersion: "0.1", Auth: cardScopes{}, Features: &cachedFeatures{domain: "energy", sites: 1}, Versions: &countedVersions{}})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/parking-bays?at=1,2", nil)
	r.Header.Set("Authorization", "Bearer k")
	h.ServeHTTP(w, r)
	return w.Header().Get("Cache-Control")
}

// lateFeatures notes the tier the coaches card is read in.
type lateFeatures struct {
	cachedFeatures
	tier admission.Tier
	most int
}

func (f *lateFeatures) CoachDepartures(ctx context.Context, _ access.Record, _ transit.CoachQuery) (features.CoachesAnswer, error) {
	f.tier, f.most = admission.TierOf(ctx), admission.MostOf(ctx)
	return features.CoachesAnswer{}, nil
}

// transitCards is cardScopes with the scope transit, on the critical tier.
type transitCards struct{}

func (transitCards) Authenticate(context.Context, string, string) (auth.Principal, error) {
	return auth.Principal{Key: access.Record{ID: "k", Plan: access.Plan{Tier: "critical", Scopes: []access.Scope{"site", "transit"}}}}, nil
}

// lateCards is the tier the place cards' coaches are read in, and the most
// permits they hold.
func lateCards(t *testing.T, c *config.Config) string {
	t.Helper()
	f := &lateFeatures{}
	h, err := httpapi.NewHandler(httpapi.Deps{Config: c, ContractVersion: "0.1", Auth: transitCards{}, Features: f})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/place-cards?at=1,2", nil)
	r.Header.Set("Authorization", "Bearer k")
	h.ServeHTTP(httptest.NewRecorder(), r)
	return fmt.Sprint(f.tier, f.most)
}

// cardsWithABudget is the status listPlaceCards answers time_budget_ms ms with.
func cardsWithABudget(t *testing.T, c *config.Config, ms string) int {
	t.Helper()
	h, err := httpapi.NewHandler(httpapi.Deps{Config: c, ContractVersion: "0.1", Auth: cardScopes{}, Features: &cachedFeatures{domain: "energy", sites: 1}, Versions: &countedVersions{}})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/place-cards?at=1,2&time_budget_ms="+ms, nil)
	r.Header.Set("Authorization", "Bearer k")
	h.ServeHTTP(w, r)
	return w.Code
}

// fuelBoardCacheControl is the Cache-Control the national fuel board is
// answered with.
func fuelBoardCacheControl(t *testing.T, c *config.Config) string {
	t.Helper()
	h, err := httpapi.NewHandler(httpapi.Deps{Config: c, ContractVersion: "0.1", Auth: everyScope{}, Features: &askedFeatures{}})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/fuel/board", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	return w.Header().Get("Cache-Control")
}

// roadsScope authenticates every request with the roads scope.
type roadsScope struct{}

func (roadsScope) Authenticate(context.Context, string, string) (auth.Principal, error) {
	return auth.Principal{Key: access.Record{Plan: access.Plan{Scopes: []access.Scope{"roads"}}}}, nil
}

// pagedFeatures answers a motorway's conditions from a roads family.
type pagedFeatures struct{ cachedFeatures }

func (f *pagedFeatures) MotorwayConditions(context.Context, access.Record, roads.CorridorQuery) (features.Conditions, error) {
	fam := provenance.Family{Source: access.Source{Family: "fam-roads", Domain: "roads", Publisher: "P",
		AttributionText: "T", Licence: "L", LicenceURL: "https://licences.example/l"}, StaleAfter: time.Hour, Version: "1"}
	return features.Conditions{
		Answer: features.Answer[roads.Situation]{Families: []provenance.Family{fam}, At: time.Now()},
		Road:   &roads.Road{Ref: "A8", Class: roads.ClassMotorway},
		Lamp:   roads.LampGreen,
	}, nil
}

// pendingFeatures answers a charging request with a text shown pending whose
// translation is there right after.
type pendingFeatures struct{ cachedFeatures }

func (f *pendingFeatures) Charging(ctx context.Context, key access.Record, q energy.Query) (features.Answer[energy.Site], error) {
	features.NotePending(ctx, features.PendingText{Tag: "t", Landed: func() bool { return true }})
	return f.cachedFeatures.Charging(ctx, key, q)
}

// pendingReads reports how often two requests read an answer whose text is
// translated between them.
func pendingReads(t *testing.T, c *config.Config) string {
	t.Helper()
	f := &pendingFeatures{cachedFeatures{domain: "energy", sites: 1}}
	h, err := httpapi.NewHandler(httpapi.Deps{Config: c, ContractVersion: "0.1", Auth: everyScope{}, Features: f, Versions: &countedVersions{}})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/charging-options?at=1,2", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
	}
	return fmt.Sprint(f.reads.Load())
}

// motorwayPageCacheControl reports a motorway conditions answer's
// Cache-Control.
func motorwayPageCacheControl(t *testing.T, c *config.Config) string {
	t.Helper()
	h, err := httpapi.NewHandler(httpapi.Deps{Config: c, ContractVersion: "0.1", Auth: roadsScope{}, Features: &pagedFeatures{}, Versions: &countedVersions{}})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/motorways/A8/conditions", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	return w.Header().Get("Cache-Control")
}

// nowFeatures answers Germany now with one station tile from a transit
// family.
type nowFeatures struct{ cachedFeatures }

func (f *nowFeatures) Now(context.Context, access.Record, []now.Topic) (features.NowAnswer, error) {
	fam := provenance.Family{Source: access.Source{Family: "fam-transit", Domain: "transit", Publisher: "P",
		AttributionText: "T", Licence: "L", LicenceURL: "https://licences.example/l"}, StaleAfter: time.Hour, Version: "1"}
	return features.NowAnswer{Meta: features.Answer[struct{}]{Families: []provenance.Family{fam}, At: time.Now()}, Tiles: []features.NowTile{
		{Topic: now.Station, Outcome: now.OutcomeOK, Cadence: time.Hour, Seen: now.Seen{At: time.Now(), StaleAfter: time.Hour},
			Sources: []string{"fam-transit"}, Missing: []string{}, Stations: &now.StationFigures{}},
	}}, nil
}

// germanyNowCacheControl reports Germany now's Cache-Control.
func germanyNowCacheControl(t *testing.T, c *config.Config) string {
	t.Helper()
	h, err := httpapi.NewHandler(httpapi.Deps{Config: c, ContractVersion: "0.1", Auth: siteScope{}, Features: &nowFeatures{}, Versions: &countedVersions{}})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/germany/now?needs=station", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	return w.Header().Get("Cache-Control")
}
