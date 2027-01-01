package conformance_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/accessstore"
	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/adapters/translatestore"
	"github.com/mavrovde/viafrei-api/internal/app/health"
	"github.com/mavrovde/viafrei-api/internal/dbcontract"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/runtime/logging"
	"github.com/mavrovde/viafrei-api/internal/runtime/wire"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// behaviour is one key's proof: setting the key to value must change what
// observe reports, compared with the defaults. A key that is declared but
// read by nothing observes the same thing twice and fails.
type behaviour struct {
	value   string
	observe func(t *testing.T, cfg *config.Config) string
}

const baseURL = "postgres://reader:pw@db.invalid:6000/x"

func get(t *testing.T, cfg *config.Config, target string) *httptest.ResponseRecorder {
	t.Helper()
	h, err := httpapi.NewHandler(httpapi.Deps{Config: cfg, ContractVersion: "0.1"})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, target, nil))
	return w
}

func server(t *testing.T, cfg *config.Config) *http.Server {
	t.Helper()
	s, err := httpapi.NewServer(httpapi.Deps{Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func poolConfig(t *testing.T, cfg *config.Config) string {
	t.Helper()
	pc, err := store.PoolConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	h := pc.ConnConfig.BuildContextWatcherHandler(nil)
	return fmt.Sprintf("%s:%d max=%d min=%d connect=%s life=%s idle=%s app=%s watcher=%+v mode=%s statements=%d descriptions=%d",
		pc.ConnConfig.Host, pc.ConnConfig.Port, pc.MaxConns, pc.MinConns, pc.ConnConfig.ConnectTimeout,
		pc.MaxConnLifetime, pc.MaxConnIdleTime, pc.ConnConfig.RuntimeParams["application_name"], h,
		pc.ConnConfig.DefaultQueryExecMode, pc.ConnConfig.StatementCacheCapacity, pc.ConnConfig.DescriptionCacheCapacity)
}

type slowReader struct{ delay time.Duration }

func (r slowReader) ContractVersion(ctx context.Context) (string, error) {
	select {
	case <-time.After(r.delay):
		return dbcontract.ContractVersion, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// readNotAnswered is a source register read, on a database that does not
// state how the sources are answered.
type readNotAnswered struct{}

func (readNotAnswered) RegisterRead() bool      { return true }
func (readNotAnswered) RegisterRefreshed() bool { return true }
func (readNotAnswered) AnswersStated() bool     { return false }

func behaviours() map[string]behaviour {
	return map[string]behaviour{
		"server.listen_addr": {"localhost:9099", func(t *testing.T, c *config.Config) string { return server(t, c).Addr }},
		"server.public_base_url": {"https://example.test", func(t *testing.T, c *config.Config) string {
			return get(t, c, "/v1/meta").Body.String()
		}},
		"server.read_header_timeout": {"3s", func(t *testing.T, c *config.Config) string { return server(t, c).ReadHeaderTimeout.String() }},
		"server.read_timeout":        {"7s", func(t *testing.T, c *config.Config) string { return server(t, c).ReadTimeout.String() }},
		"server.write_timeout":       {"7s", func(t *testing.T, c *config.Config) string { return server(t, c).WriteTimeout.String() }},
		"server.idle_timeout":        {"30s", func(t *testing.T, c *config.Config) string { return server(t, c).IdleTimeout.String() }},
		"server.max_header_bytes":    {"4096", func(t *testing.T, c *config.Config) string { return headerVerdict(t, c) }},
		"server.max_uri_bytes": {"2048", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(get(t, c, "/v1/meta?pad="+strings.Repeat("a", 3000)).Code)
		}},
		"server.shutdown_grace": {"3s", func(t *testing.T, c *config.Config) string {
			ctx, cancel := httpapi.ShutdownContext(c)
			defer cancel()
			d, _ := ctx.Deadline()
			return time.Until(d).Round(time.Second).String()
		}},
		"http.hsts_max_age": {"1h", func(t *testing.T, c *config.Config) string {
			return get(t, c, "/v1/meta").Header().Get("Strict-Transport-Security")
		}},
		"db.url":               {"postgres://reader:pw@other.invalid:6001/x", poolConfig},
		"db.pool_max":          {"5", poolConfig},
		"db.pool_min":          {"0", poolConfig},
		"db.connect_timeout":   {"500ms", poolConfig},
		"db.max_conn_lifetime": {"10m", poolConfig},
		"db.max_conn_idle":     {"20h", poolConfig},
		"db.cancel_grace":      {"400ms", poolConfig},
		"db.application_name":  {"another-name", poolConfig},
		// Only a pool of at most half the role's limit is accepted.
		"db.reader_connection_limit": {"40", func(t *testing.T, c *config.Config) string {
			_, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_URL=" + baseURL, "VFAPI_DB_POOL_MAX=12",
				"VFAPI_DB_READER_CONNECTION_LIMIT=" + strconv.Itoa(c.DB.ReaderConnectionLimit)}})
			return fmt.Sprint(err == nil)
		}},
		// The keepers' own connections bound the keepers' slots (#338).
		"db.keeper_pool_max": {"1", func(t *testing.T, c *config.Config) string { return strconv.Itoa(wire.KeptSettings(c).ReadsAtOnce) }},
		// The status reads' own connections (#339): the pool the store opens.
		"db.status_pool_max": {"1", func(t *testing.T, c *config.Config) string {
			st, err := store.Open(context.Background(), c)
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			return strconv.Itoa(st.StatusConnections())
		}},
		// The rare reads' waiters (#338): the gate's queue.
		"db.rare_queue_len": {"2", func(t *testing.T, c *config.Config) string {
			return strconv.Itoa(store.New(nil, c).RareQueueLen())
		}},
		// The oldest punctuality snapshot an answer reads figures from (#507).
		"db.punctuality_snapshot_max_age": {"5m", func(t *testing.T, c *config.Config) string {
			return store.New(nil, c).PunctualitySnapshotMaxAge().String()
		}},
		// The rare reads' own connections (#338): the pool the store opens.
		"db.rare_pool_max": {"2", func(t *testing.T, c *config.Config) string {
			st, err := store.Open(context.Background(), c)
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			return strconv.Itoa(st.RareConnections())
		}},
		"db.warm_connections": {"2", func(t *testing.T, c *config.Config) string {
			return fmt.Sprintf("%+v", store.New(nil, c).WarmSettings())
		}},
		"db.warm_statements": {"api_provenance_all", func(t *testing.T, c *config.Config) string {
			return fmt.Sprintf("%+v", store.New(nil, c).WarmSettings())
		}},
		"db.register_snapshot_ttl": {"3s", func(t *testing.T, c *config.Config) string {
			ttl, _ := store.New(nil, c).RegisterSnapshot()
			return ttl.String()
		}},
		"db.register_stale_for": {"20s", func(t *testing.T, c *config.Config) string {
			_, staleFor := store.New(nil, c).RegisterSnapshot()
			return staleFor.String()
		}},
		"db.snapshot_timeout": {"9s", func(t *testing.T, c *config.Config) string {
			limit, _ := store.New(nil, c).SharedReads()
			return limit.String()
		}},
		"db.register_gather": {"20s", func(t *testing.T, c *config.Config) string {
			_, gather := store.New(nil, c).SharedReads()
			return gather.String()
		}},
		"db.provenance_snapshot_ttl": {"4s", func(t *testing.T, c *config.Config) string {
			ttl, _ := store.New(nil, c).ProvenanceSnapshot()
			return ttl.String()
		}},
		"db.provenance_stale_for": {"20s", func(t *testing.T, c *config.Config) string {
			_, staleFor := store.New(nil, c).ProvenanceSnapshot()
			return staleFor.String()
		}},
		"db.provenance_status_ttl": {"7s", func(t *testing.T, c *config.Config) string {
			return store.New(nil, c).ProvenanceStatus().String()
		}},
		"db.road_snapshot_ttl": {"10m", func(t *testing.T, c *config.Config) string {
			ttl, _ := store.New(nil, c).RoadSnapshot()
			return ttl.String()
		}},
		"db.road_stale_for": {"3h", func(t *testing.T, c *config.Config) string {
			_, staleFor := store.New(nil, c).RoadSnapshot()
			return staleFor.String()
		}},
		"db.reference_versions_ttl": {"7m", func(t *testing.T, c *config.Config) string {
			return store.New(nil, c).ReferenceVersions().String()
		}},
		"db.kept_refresh_at":          {"2m", func(t *testing.T, c *config.Config) string { return wire.KeptSettings(c).RefreshAt.String() }},
		"db.kept_stale_for":           {"7m", func(t *testing.T, c *config.Config) string { return wire.KeptSettings(c).StaleFor.String() }},
		"db.kept_motorway_refresh_at": {"2m", func(t *testing.T, c *config.Config) string { return wire.KeptSettings(c).MotorwayRefreshAt.String() }},
		"db.kept_motorway_stale_for":  {"7m", func(t *testing.T, c *config.Config) string { return wire.KeptSettings(c).MotorwayStaleFor.String() }},
		"db.kept_stops_refresh_at":    {"2h0m0s", func(t *testing.T, c *config.Config) string { return wire.KeptSettings(c).StopsRefreshAt.String() }},
		"db.kept_stops_stale_for":     {"5h0m0s", func(t *testing.T, c *config.Config) string { return wire.KeptSettings(c).StopsStaleFor.String() }},
		"db.kept_stops_timeout":       {"45s", func(t *testing.T, c *config.Config) string { return wire.KeptSettings(c).StopsTimeout.String() }},
		"db.kept_roads_refresh_at":    {"12h0m0s", func(t *testing.T, c *config.Config) string { return wire.KeptSettings(c).RoadsRefreshAt.String() }},
		"db.kept_roads_stale_for":     {"200h0m0s", func(t *testing.T, c *config.Config) string { return wire.KeptSettings(c).RoadsStaleFor.String() }},
		"db.kept_roads_timeout":       {"45s", func(t *testing.T, c *config.Config) string { return wire.KeptSettings(c).RoadsTimeout.String() }},
		"db.kept_roads_least_percent": {"70", func(t *testing.T, c *config.Config) string {
			return strconv.Itoa(wire.KeptSettings(c).RoadsLeastPercent)
		}},
		"db.kept_retry_max":            {"2m", func(t *testing.T, c *config.Config) string { return wire.KeptSettings(c).RetryMax.String() }},
		"db.kept_index_refresh_at":     {"3h", func(t *testing.T, c *config.Config) string { return wire.KeptSettings(c).Index.RefreshAt.String() }},
		"db.kept_index_stale_for":      {"12h", func(t *testing.T, c *config.Config) string { return wire.KeptSettings(c).Index.StaleFor.String() }},
		"db.kept_index_timeout":        {"45s", func(t *testing.T, c *config.Config) string { return wire.KeptSettings(c).Index.Timeout.String() }},
		"db.kept_index_spread":         {"10m", func(t *testing.T, c *config.Config) string { return wire.KeptSettings(c).Index.Spread.String() }},
		"db.kept_index_max_bytes":      {"33554432", func(t *testing.T, c *config.Config) string { return fmt.Sprint(wire.KeptSettings(c).Index.MaxBytes) }},
		"charging.compare_kwh":         {"40", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", store.New(nil, c).Reach()) }},
		"charging.compare_vat_percent": {"7", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", store.New(nil, c).Reach()) }},
		"charging.compare_max_age":     {"720h", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", store.New(nil, c).Reach()) }},
		"charging.compare_max_ahead":   {"2h", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", store.New(nil, c).Reach()) }},
		"charging.compare_ac_kw":       {"22", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", store.New(nil, c).Reach()) }},
		"charging.compare_dc_kw":       {"100", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", store.New(nil, c).Reach()) }},
		"charging.price_block":         {"10", func(t *testing.T, c *config.Config) string { return fmt.Sprint(wire.FeatureSettings(c).PriceBlock) }},
		"fuel.town_max":                {"600", func(t *testing.T, c *config.Config) string { return fmt.Sprint(wire.FeatureSettings(c).FuelTownMax) }},
		"db.kept_family_rulings": {"false", func(t *testing.T, c *config.Config) string {
			return strconv.FormatBool(wire.KeptSettings(c).FamilyRulings)
		}},
		"db.kept_near_refresh_at": {"20s", func(t *testing.T, c *config.Config) string { return wire.KeptSettings(c).NearRefreshAt.String() }},
		"db.kept_idle":            {"2h", func(t *testing.T, c *config.Config) string { return wire.KeptSettings(c).Idle.String() }},
		"db.kept_timeout":         {"9s", func(t *testing.T, c *config.Config) string { return wire.KeptSettings(c).Timeout.String() }},
		"db.kept_tick":            {"20s", func(t *testing.T, c *config.Config) string { return wire.KeptSettings(c).Tick.String() }},
		"db.kept_reads_at_once":   {"1", func(t *testing.T, c *config.Config) string { return strconv.Itoa(wire.KeptSettings(c).ReadsAtOnce) }},
		"db.kept_max_entries":     {"500", func(t *testing.T, c *config.Config) string { return strconv.Itoa(wire.KeptSettings(c).MaxEntries) }},
		"db.kept_max_bytes": {"67108864", func(t *testing.T, c *config.Config) string {
			return strconv.FormatInt(wire.KeptSettings(c).MaxBytes, 10)
		}},
		"db.kept_reserved_percent": {"80", func(t *testing.T, c *config.Config) string {
			return strconv.Itoa(wire.KeptSettings(c).ReservedPercent)
		}},
		"db.kept_places_max_entries": {"500", func(t *testing.T, c *config.Config) string {
			return strconv.Itoa(wire.KeptSettings(c).PlacesMaxEntries)
		}},
		"db.kept_points_max_entries": {"500", func(t *testing.T, c *config.Config) string {
			return strconv.Itoa(wire.KeptSettings(c).PointsMaxEntries)
		}},
		"db.kept_places_max_bytes": {"2097152", func(t *testing.T, c *config.Config) string {
			return strconv.FormatInt(wire.KeptSettings(c).PlacesMaxBytes, 10)
		}},
		"db.kept_places_moving_for": {"20s", func(t *testing.T, c *config.Config) string {
			return wire.KeptSettings(c).PlacesMovingFor.String()
		}},
		"db.kept_places_for": {"2h", func(t *testing.T, c *config.Config) string { return wire.KeptSettings(c).PlacesFor.String() }},
		"db.kept_key_id":     {"another-key", func(t *testing.T, c *config.Config) string { return wire.WarmupSettings(c).KeyID }},
		"db.kept_warm_deadline": {"30s", func(t *testing.T, c *config.Config) string {
			return wire.WarmupSettings(c).Deadline.String()
		}},
		"db.feeding_snapshot_ttl": {"20m", func(t *testing.T, c *config.Config) string {
			ttl, _ := store.New(nil, c).FeedingSnapshot()
			return ttl.String()
		}},
		"db.covered_snapshot_ttl": {"20m", func(t *testing.T, c *config.Config) string {
			ttl, _ := store.New(nil, c).CoveredSnapshot()
			return ttl.String()
		}},
		"db.covered_stale_for": {"3h", func(t *testing.T, c *config.Config) string {
			_, staleFor := store.New(nil, c).CoveredSnapshot()
			return staleFor.String()
		}},
		"db.feeding_stale_for": {"3h", func(t *testing.T, c *config.Config) string {
			_, staleFor := store.New(nil, c).FeedingSnapshot()
			return staleFor.String()
		}},
		// the budget of a 1 s read (950 ms after the reserve) rounded down to the step: 900ms by default, 500ms here
		"db.statement_timeout_step": {"500ms", func(t *testing.T, c *config.Config) string {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			b, _ := store.New(nil, c).Budget(ctx)
			return b.String()
		}},
		"db.statement_timeout_floor": {"980ms", func(t *testing.T, c *config.Config) string {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_, ok := store.New(nil, c).Budget(ctx)
			return fmt.Sprint(ok)
		}},
		"deadline.request": {"1750ms", func(t *testing.T, c *config.Config) string {
			b, _ := store.New(nil, c).Budget(context.Background())
			return b.Round(100 * time.Millisecond).String()
		}},
		"deadline.reserve": {"400ms", func(t *testing.T, c *config.Config) string {
			b, _ := store.New(nil, c).Budget(context.Background())
			return b.Round(100 * time.Millisecond).String()
		}},
		"contract.expected": {"0.7", func(t *testing.T, c *config.Config) string {
			v, err := health.ExpectedVersion(c.Contract.Expected, dbcontract.ContractVersion)
			if err != nil {
				t.Fatal(err)
			}
			return v.String()
		}},
		"health.ready_cache_ttl": {"100ms", func(t *testing.T, c *config.Config) string {
			// Two checks 500 ms apart on a fixed clock moved by hand: the
			// default interval answers the second from the first.
			r := &countingReader{}
			at := time.Unix(0, 0)
			expected, _ := health.ExpectedVersion("", dbcontract.ContractVersion)
			m := health.Memoise(health.NewChecker(r, expected, c.Health.ReadyTimeout), c.Health.ReadyCacheTTL, func() time.Time { return at })
			m.Check(context.Background())
			at = at.Add(500 * time.Millisecond)
			m.Check(context.Background())
			return fmt.Sprint(r.reads)
		}},
		"health.ready_timeout": {"1s", func(t *testing.T, c *config.Config) string {
			expected, _ := health.ExpectedVersion("", dbcontract.ContractVersion)
			ready := false
			synctest.Test(t, func(t *testing.T) { // the reader's delay takes no time here
				ready = health.NewChecker(slowReader{600 * time.Millisecond}, expected, c.Health.ReadyTimeout).Check(t.Context()).Ready
			})
			return fmt.Sprint(ready)
		}},
		"health.answers_wait": {"0s", func(t *testing.T, c *config.Config) string {
			expected, _ := health.ExpectedVersion("", dbcontract.ContractVersion)
			return fmt.Sprint(health.NewChecker(slowReader{}, expected, c.Health.ReadyTimeout).WithRegister(readNotAnswered{}, c.Health.AnswersWait, time.Now).Check(context.Background()).Ready)
		}},
		"health.answers_min_percent": {"100", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(answerseed.Set(answers.Registered{Source: "silent", Older: true}).Lacking(c.Health.AnswersMinPercent))
		}},
		"health.probe_timeout": {"100ms", probeVerdict},
		"health.listen_addr": {"localhost:9098", func(t *testing.T, c *config.Config) string {
			s, err := httpapi.NewHealthServer(httpapi.Deps{Config: c})
			if err != nil {
				t.Fatal(err)
			}
			return s.Addr
		}},
		"callers.allow_cidr": {"127.0.0.0/8", func(t *testing.T, c *config.Config) string {
			return callerVerdict(t, c, "127.0.0.1:4000", "")
		}},
		// The pair is set together (a cross-field rule), so each key's
		// proof holds the other at a value and varies only itself: an edge
		// at 10.0.0.1 names an admitted caller in X-Real-IP.
		"callers.trusted_proxy_header": {"X-Real-IP", func(t *testing.T, c *config.Config) string {
			k := *c
			k.Callers.AllowCIDR, k.Callers.TrustedProxyCIDR = []string{"127.0.0.0/8"}, []string{"10.0.0.0/8"}
			return callerVerdict(t, &k, "10.0.0.1:4000", "127.0.0.1")
		}},
		"callers.trusted_proxy_cidr": {"10.0.0.0/8", func(t *testing.T, c *config.Config) string {
			k := *c
			k.Callers.AllowCIDR, k.Callers.TrustedProxyHeader = []string{"127.0.0.0/8"}, "X-Real-IP"
			return callerVerdict(t, &k, "10.0.0.1:4000", "127.0.0.1")
		}},
		"log.level": {"debug", func(t *testing.T, c *config.Config) string {
			var buf bytes.Buffer
			logging.New(c.Log, &buf).Debug("probe")
			return buf.String()
		}},
		"log.format": {"text", func(t *testing.T, c *config.Config) string {
			var buf bytes.Buffer
			logging.New(c.Log, &buf).Info("probe")
			return buf.String()[:1]
		}},
		"docs.enabled": {"false", func(t *testing.T, c *config.Config) string {
			// The document's routes are there or not: /openapi.json, the
			// redirect to it, says which without marshalling the ~1 MB
			// document (half a second under the race detector, TST-012).
			return fmt.Sprint(get(t, c, "/openapi.json").Code)
		}},
		"endpoints.disabled": {"getMeta", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(get(t, c, "/v1/meta").Code)
		}},
		"access.url":                  {"postgres://access:pw@other.invalid:6002/x", accessPool},
		"access.pool_max":             {"7", accessPool},
		"translation.translator_url":  {"http://mt.test", func(_ *testing.T, c *config.Config) string { return wire.Translator(c).URL() }},
		"translation.timeout":         {"900ms", func(_ *testing.T, c *config.Config) string { return wire.Translator(c).Timeout().String() }},
		"translation.writer_url":      {"postgres://w:pw@db.invalid:6003/x", translationPool},
		"translation.writer_pool_max": {"2", translationPool},
		// Only a writer pool of at most half the API's share is accepted.
		"translation.writer_connection_share": {"4", func(t *testing.T, c *config.Config) string {
			_, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_URL=" + baseURL, "VFAPI_TRANSLATION_WRITER_POOL_MAX=2",
				"VFAPI_TRANSLATION_WRITER_CONNECTION_SHARE=" + strconv.Itoa(c.Translation.WriterConnectionShare)}})
			return fmt.Sprint(err == nil)
		}},
		"translation.workers":       {"2", translationFill},
		"translation.name_street_m": {"300", translationFill},
		"translation.name_place_m":  {"5000", translationFill},
		"translation.oldest_every":  {"3", translationFill},
		"translation.run_most":      {"20", translationFill},
		"translation.queue_max":     {"50", translationFill},
		"translation.failure_cool":  {"2h", translationFill},
		"translation.refused_cool":  {"48h", translationFill},
		"translation.service_url": {"http://translation.test", func(_ *testing.T, c *config.Config) string {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return fmt.Sprint(wire.TranslationService(ctx, c, slog.New(slog.DiscardHandler)) != nil)
		}},
		"translation.service_budget":        {"100ms", translationService},
		"translation.service_timeout":       {"300ms", translationService},
		"translation.service_early_timeout": {"10s", translationService},
		"translation.service_failures":      {"3", translationService},
		"translation.service_pause":         {"30s", translationService},
		"translation.service_poll":          {"2s", translationService},
		"translation.service_texts_max":     {"100", translationService},
		"translation.service_text_max":      {"1000", translationService},
		"translation.service_body_max":      {"4096", translationService},
		"translation.service_tickets_max":   {"50", translationService},
		"translation.length_factor":         {"3", translationLength},
		"translation.length_extra":          {"40", translationLength},
		"translation.retry_cool":            {"30s", translationFill},
		"translation.cooling_max":           {"100", translationFill},
		"translation.wait_poll":             {"200ms", translationFill},
		"translation.wait_asks":             {"5", translationFill},
		"translation.ask_time":              {"4s", translationFill},
		"translation.early_calls":           {"40", translationFill},
		"translation.early_languages":       {"4", translationEarly},
		"translation.early_every":           {"2m", translationEarly},
		"translation.early_window":          {"1h", translationEarly},
		"translation.early_messages":        {"100", translationEarly},
		"translation.early_language_memory": {"12h", translationEarly},
		"translation.touch_flush":           {"30s", translationFill},
		"translation.touched_max":           {"100", translationFill},
		"translation.drain_timeout":         {"3s", translationFill},
		"translation.stats_every":           {"0s", translationFill},
		"translation.street_near_m": {"80", func(_ *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).StreetNearM)
		}},
		"translation.street_reads": {"5", func(_ *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).StreetReads)
		}},
		"translation.further_texts": {"false", func(_ *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).FurtherTextsOff)
		}},
		"auth.environment":            {"test", authSettings},
		"auth.key_prefix_live":        {"ab_live_", authSettings},
		"auth.key_prefix_test":        {"ab_test_", authSettings},
		"auth.pepper":                 {strings.Repeat("c", 32), authSettings},
		"auth.pepper_previous":        {strings.Repeat("d", 32), authSettings},
		"auth.key_cache_ttl":          {"30s", authSettings},
		"auth.negative_cache_ttl":     {"0s", authSettings},
		"auth.key_cache_size":         {"50", authSettings},
		"auth.rotation_overlap":       {"24h", authSettings},
		"auth.default_expiry":         {"720h", authSettings},
		"auth.revocation_propagation": {"10s", authSettings},
		"auth.expiry_warning_days":    {"30", authSettings},
		"auth.failure_limit":          {"3", authSettings},
		"auth.failure_window":         {"10s", authSettings},
		"auth.failure_track_size":     {"20", authSettings},
		"audit.retention_days":        {"90", authSettings},
		"admin.enabled":               {"true", consoleSettings},
		"admin.listen_addr":           {"[::1]:9091", consoleSettings},
		"admin.origin":                {"http://localhost:9090", consoleSettings},
		"admin.rp_id": {"example.test", func(t *testing.T, c *config.Config) string {
			return wire.ConsoleWeb(c).RPID
		}},
		"admin.rp_name":                  {"Another console", consoleSettings},
		"admin.session_ttl":              {"30m", consoleSettings},
		"admin.challenge_ttl":            {"2m", consoleSettings},
		"admin.confirm_ttl":              {"5m", consoleSettings},
		"admin.enrolment_ttl":            {"1h", consoleSettings},
		"admin.signin_limit":             {"3", consoleSettings},
		"admin.signin_window":            {"10m", consoleSettings},
		"admin.max_pending":              {"8", consoleSettings},
		"admin.max_sessions":             {"2", consoleSettings},
		"admin.audit_page":               {"20", consoleSettings},
		"admin.max_body_bytes":           {"8192", consoleSettings},
		"geo.default_radius_m":           {"750", featureAsk("/v1/charging-options?at=1,2")},
		"geo.border_gemeinde_m":          {"1234", featureAsk("/v1/location?at=1,2&include=border_crossings")},
		"geo.border_crossings_max":       {"7", featureAsk("/v1/location?at=1,2&include=border_crossings")},
		"geo.border_crossings_near_m":    {"4321", featureAsk("/v1/location?at=1,2&include=border_crossings")},
		"geo.border_crossing_candidates": {"55", featureAsk("/v1/location?at=1,2&include=border_crossings")},
		"geo.border_line_m":              {"777", featureAsk("/v1/location?at=1,2&include=border_crossings")},
		"pagination.default_limit":       {"7", featureAsk("/v1/parking-options?at=1,2")},
		"pagination.places_largest": {"1200", func(_ *testing.T, c *config.Config) string {
			return strconv.Itoa(wire.FeatureSettings(c).PlacesLargest)
		}},
		"compose.per_part_limit":     {"3", featureAsk("/v1/places/pl-1/overview")},
		"charging.status_max_age":    {"5m", chargingState},
		"charging.parking_nearest_m": {"120", featureAsk("/v1/parking-options?at=1,2&include=nearest_charging")},
		"roads.municipality_reads": {"7", func(_ *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).MunicipalityReads)
		}},
		"roads.municipality_near_m": {"15000", func(_ *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).MunicipalityNearM)
		}},
		"roads.city_state_radius_m":         {"700", featureAsk("/v1/city-traffic?at=1,2")},
		"roads.city_state_limit":            {"3", featureAsk("/v1/city-traffic?at=1,2")},
		"roads.city_state_max_age":          {"7m", featureAsk("/v1/city-traffic?at=1,2")},
		"roads.city_future_slack":           {"3m", featureAsk("/v1/city-traffic?at=1,2")},
		"roads.city_count_radius_m":         {"700", featureAsk("/v1/city-traffic?at=1,2")},
		"roads.city_count_sections":         {"3", featureAsk("/v1/city-traffic?at=1,2")},
		"roads.city_count_max_age":          {"20m", featureAsk("/v1/city-traffic?at=1,2")},
		"roads.city_usual_history_days":     {"9", featureAsk("/v1/city-traffic?at=1,2")},
		"roads.city_usual_min_days":         {"3", featureAsk("/v1/city-traffic?at=1,2")},
		"roads.city_profile_max_age_months": {"7", featureAsk("/v1/city-traffic?at=1,2")},
		"roads.work_sections_m":             {"250", featureAsk("/v1/road-conditions?at=1,2")},
		"roads.context_limit":               {"3", featureAsk("/v1/road-context?at=1,2")},
		"roads.context_winter_radius_m":     {"777", featureAsk("/v1/road-context?at=1,2")},
		"roads.context_loading_radius_m":    {"777", featureAsk("/v1/road-context?at=1,2")},
		"roads.context_pedestrian_radius_m": {"777", featureAsk("/v1/road-context?at=1,2")},
		"roads.context_signal_radius_m":     {"777", featureAsk("/v1/road-context?at=1,2")},
		"roads.context_border_radius_m":     {"777", featureAsk("/v1/road-context?at=1,2")},
		"roads.context_detour_radius_m":     {"777", featureAsk("/v1/road-context?at=1,2")},
		"roads.context_standby_radius_m":    {"777", featureAsk("/v1/road-context?at=1,2")},
		"roads.context_other_radius_m":      {"777", featureAsk("/v1/road-context?at=1,2")},
		"roads.context_other_kinds_max":     {"3", featureAsk("/v1/road-context?at=1,2")},
		"roads.context_other_limit":         {"3", featureAsk("/v1/road-context?at=1,2")},
		"roads.context_motorhome_radius_m":  {"777", featureAsk("/v1/road-context?at=1,2")},
		"roads.context_camera_radius_m":     {"777", featureAsk("/v1/road-context?at=1,2")},
		"transit.coach_radius_m":            {"700", featureAsk("/v1/coach-departures?at=1,2")},
		"transit.coach_limit":               {"3", featureAsk("/v1/coach-departures?at=1,2")},
		"transit.coach_window":              {"2h", featureAsk("/v1/coach-departures?at=1,2")},
		"transit.coach_late":                {"1h", featureAsk("/v1/coach-departures?at=1,2")},
		"transit.coach_realtime_max_age":    {"9m", featureAsk("/v1/coach-departures?at=1,2")},
		"transit.sharing_radius_m":          {"700", featureAsk("/v1/stop-boards?at=1,2&include=sharing")},
		"transit.sharing_limit":             {"3", featureAsk("/v1/sharing-options?at=1,2")},
		"fuel.price_current":                {"1h", fuelWindow},
		"fuel.price_fresh":                  {"1h", fuelFresh},
		"fuel.price_held":                   {"24h", fuelHeld},
		"fuel.site_areas_per_minute":        {"1", fuelSiteAreas},
		"fuel.national_min_stations":        {"7", fuelNationalLeast},
		"fuel.national_window":              {"2h", fuelNationalWindow},
		"refresh.wait":                      {"300ms", refreshWait},
		"refresh.answer_reserve": {"100ms", func(t *testing.T, c *config.Config) string {
			s, err := accessstore.Open(context.Background(), c)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			return s.AnswerReserve().String()
		}},
		"refresh.sources_file": {"../../test/live/registry.json", refreshSources},
		"refresh.sources_json": {`{"schema":1,"sources":[{"id":"weather-de","status":"enabled","subject":{"type":"object"},"subject_key":{"cases":[{"match":{"at":"."},"emit":"{at}"}]}}]}`, refreshSources},
		"compose.part_deadline": {"300ms", func(t *testing.T, c *config.Config) string {
			return wire.FeatureSettings(c).PartDeadline.String()
		}},
		"compose.along_part_deadline": {"900ms", func(t *testing.T, c *config.Config) string {
			return wire.FeatureSettings(c).AlongPartDeadline.String()
		}},
		"compose.cards_time_min": {"400ms", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(cardsWithABudget(t, c, "300"))
		}},
		"compose.now_cadence": {"2m", func(t *testing.T, c *config.Config) string {
			return wire.FeatureSettings(c).NowCadence.String()
		}},
		"compose.now_transit_stale": {"20m", func(t *testing.T, c *config.Config) string {
			return wire.FeatureSettings(c).NowStale.String()
		}},
		"roads.around_on_road_m": {"3000", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).Around.OnRoadM)
		}},
		"roads.around_reach_m": {"6000", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).Around.ReachM)
		}},
		"roads.around_ip_area_m": {"4000", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).Around.IPAreaM)
		}},
		"roads.around_list_max": {"12", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).Around.ListMax)
		}},
		"roads.around_line_margin_km": {"20", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).Around.LineMarginKm)
		}},
		"roads.around_vg250_below_km": {"30", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).Around.VG250BelowKm)
		}},
		"roads.lasting_junctions":            {"4", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", store.New(nil, c).Reach()) }},
		"roads.lasting_towns":                {"6", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", store.New(nil, c).Reach()) }},
		"roads.lasting_motorway_m":           {"900", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", store.New(nil, c).Reach()) }},
		"roads.lasting_near_m":               {"300", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", store.New(nil, c).Reach()) }},
		"roads.lasting_nearest":              {"7", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", store.New(nil, c).Reach()) }},
		"roads.situations_place_max_m":       {"9000", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", store.New(nil, c).Reach()) }},
		"roads.motorway_fuel_service_area_m": {"500", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", store.New(nil, c).Reach()) }},
		"roads.motorway_fuel_junction_m":     {"2000", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", store.New(nil, c).Reach()) }},
		"roads.related_branch_m":             {"1200", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", store.New(nil, c).Reach()) }},
		"roads.related_leaves_m":             {"2500", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", store.New(nil, c).Reach()) }},
		"roads.related_leaves_along_m":       {"12000", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", store.New(nil, c).Reach()) }},
		"roads.related_bridge_m":             {"1800", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", store.New(nil, c).Reach()) }},
		"fuel.motorway_per_anchor":           {"3", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", store.New(nil, c).Reach()) }},
		"fuel.near_max":                      {"120", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", store.New(nil, c).Reach()) }},
		"roads.situations_default": {"30", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(httpapi.RoadSituationsLimit(c.Roads, 0))
		}},
		"roads.situations_max": {"100", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(httpapi.RoadSituationsLimit(c.Roads, 150))
		}},
		"roads.around_radius_default_m": {"30000", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(httpapi.AroundRadius(c.Roads, 0))
		}},
		"roads.around_radius_min_m": {"2000", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(httpapi.AroundRadius(c.Roads, 1000))
		}},
		"roads.around_radius_max_m": {"50000", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(httpapi.AroundRadius(c.Roads, 60000))
		}},
		"fuel.motorway_max": {"5", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).MotorwayFuelMax)
		}},
		"translation.max_body": {"4096", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.Translator(c).MaxBody())
		}},
		"spot.fuel_base_m":            {"30", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", wire.FeatureSettings(c).Spot) }},
		"spot.fuel_cap_m":             {"60", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", wire.FeatureSettings(c).Spot) }},
		"spot.fuel_max_acc_m":         {"60", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", wire.FeatureSettings(c).Spot) }},
		"spot.charging_base_m":        {"20", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", wire.FeatureSettings(c).Spot) }},
		"spot.charging_cap_m":         {"45", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", wire.FeatureSettings(c).Spot) }},
		"spot.charging_max_acc_m":     {"40", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", wire.FeatureSettings(c).Spot) }},
		"spot.station_hub_base_m":     {"200", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", wire.FeatureSettings(c).Spot) }},
		"spot.station_hub_cap_m":      {"280", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", wire.FeatureSettings(c).Spot) }},
		"spot.station_hub_max_acc_m":  {"120", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", wire.FeatureSettings(c).Spot) }},
		"spot.station_mid_base_m":     {"100", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", wire.FeatureSettings(c).Spot) }},
		"spot.station_mid_cap_m":      {"180", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", wire.FeatureSettings(c).Spot) }},
		"spot.station_mid_max_acc_m":  {"120", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", wire.FeatureSettings(c).Spot) }},
		"spot.station_halt_base_m":    {"60", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", wire.FeatureSettings(c).Spot) }},
		"spot.station_halt_cap_m":     {"100", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", wire.FeatureSettings(c).Spot) }},
		"spot.station_halt_max_acc_m": {"120", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", wire.FeatureSettings(c).Spot) }},
		"spot.rest_base_m":            {"150", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", wire.FeatureSettings(c).Spot) }},
		"spot.rest_cap_m":             {"250", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", wire.FeatureSettings(c).Spot) }},
		"spot.rest_max_acc_m":         {"120", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", wire.FeatureSettings(c).Spot) }},
		"spot.per_kind":               {"2", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", wire.FeatureSettings(c).Spot) }},
		"roads.around_towns_max": {"500", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).Around.TownsMax)
		}},
		"roads.ended_retention_h": {"6", func(t *testing.T, c *config.Config) string {
			return wire.FeatureSettings(c).EndedRetention.String()
		}},
		"roads.motorway_summary_fresh": {"45m", func(t *testing.T, c *config.Config) string {
			return wire.FeatureSettings(c).MotorwaySummaryFresh.String()
		}},
		"roads.motorway_search_number_max": {"9", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).MotorwaySearch.NumberMax)
		}},
		"roads.motorway_search_name_max": {"30", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).MotorwaySearch.NameMax)
		}},
		"roads.motorway_search_query_max": {"50", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).MotorwaySearch.QueryMax)
		}},
		"roads.motorway_search_hits_per_road": {"3", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).MotorwaySearch.HitsPerRoad)
		}},
		"roads.motorway_search_suggestions": {"2", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).MotorwaySearch.Suggestions)
		}},
		"transit.map_delay_chunk": {"250", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).MapDelayChunk)
		}},
		"transit.board_max_rows": {"3", featureAsk("/v1/stations/1:x/departures?limit=40")},
		"transit.alerts_read": {"5", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).AlertsRead)
		}},
		"transit.stop_candidates": {"24", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(store.New(nil, c).StopCandidates())
		}},
		"transit.page_lift_limit": {"60", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).PageLiftLimit)
		}},
		"transit.page_board_limit": {"200", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).PageBoardLimit)
		}},
		"pages.gone_after": {"48h", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).GoneAfter)
		}},
		"pages.unsure_retry": {"7m", func(t *testing.T, c *config.Config) string {
			return unsureRetry(t, c)
		}},
		"parking.street_lookups": {"7", func(_ *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).StreetLookups)
		}},
		"parking.motorway_per_junction": {"3", func(t *testing.T, c *config.Config) string { return fmt.Sprintf("%+v", store.New(nil, c).Reach()) }},
		"parking.coverage_scan": {"50", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).CoverageScan)
		}},
		"refresh.prune_interval": {"10m", func(t *testing.T, c *config.Config) string {
			return wire.RefreshPruneInterval(c).String()
		}},
		"db.map_frame_fresh_for": {"30s", func(t *testing.T, c *config.Config) string {
			return store.New(nil, c).MapFrameFreshFor().String()
		}},
		"db.land_jam_place_chunk": {"30", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(store.New(nil, c).LandJamPlaceChunk())
		}},
		"db.jam_history_ttl": {"5m", func(t *testing.T, c *config.Config) string {
			return store.New(nil, c).JamHistoryTTL().String()
		}},
		"db.plan_history_check": {"7m", func(t *testing.T, c *config.Config) string {
			return store.New(nil, c).PlanHistoryCheck().String()
		}},
		"weather.max_warnings": {"7", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).MaxWarnings)
		}},
		"weather.lookahead": {"6h0m0s", func(t *testing.T, c *config.Config) string {
			return wire.FeatureSettings(c).LookAhead.String()
		}},
		"weather.motorway_lookahead": {"3h0m0s", func(t *testing.T, c *config.Config) string {
			return wire.FeatureSettings(c).MotorwayLookAhead.String()
		}},
		"weather.motorway_run_stale": {"2h0m0s", func(t *testing.T, c *config.Config) string {
			return wire.FeatureSettings(c).MotorwayRuns.Stale.String()
		}},
		"weather.motorway_run_unavailable": {"6h0m0s", func(t *testing.T, c *config.Config) string {
			return wire.FeatureSettings(c).MotorwayRuns.Unavailable.String()
		}},
		"weather.road_stations": {"5", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).Road.Stations)
		}},
		"weather.road_radius_m": {"10000", func(t *testing.T, c *config.Config) string {
			return fmt.Sprint(wire.FeatureSettings(c).Road.RadiusM)
		}},
		"weather.road_current": {"30m0s", func(t *testing.T, c *config.Config) string {
			return wire.FeatureSettings(c).Road.Current.String()
		}},
		"weather.road_lookahead": {"12h0m0s", func(t *testing.T, c *config.Config) string {
			return wire.FeatureSettings(c).Road.LookAhead.String()
		}},
		"clock.fixed_now": {"2001-02-03T04:05:06Z", func(t *testing.T, c *config.Config) string {
			h, err := httpapi.NewHandler(httpapi.Deps{Config: c, ContractVersion: "0.1", At: wire.AnswerClock(c, slog.New(slog.DiscardHandler))})
			if err != nil {
				t.Fatal(err)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/meta", nil))
			_, at, _ := strings.Cut(w.Body.String(), `"generatedAt":"`)
			return at[:20]
		}},
		"sources.disabled": {"alpha", func(t *testing.T, c *config.Config) string {
			register := []access.Terms{{Family: "alpha", UseClasses: access.UseClasses}}
			return fmt.Sprint(access.NewGate(register, access.Plan{UseClass: "consumer", Sources: []string{"alpha"}}, access.AudiencePublic, nil, c.Sources.Disabled).Allowed())
		}},
		"sources.terms_gated_off": {"true", func(t *testing.T, c *config.Config) string {
			// One of ViaFrei's own keys that accepted the current terms reads
			// the family whose terms need accepting; with the switch, no key does.
			register := []access.Terms{{Family: "alpha", UseClasses: access.UseClasses, AcceptanceRequired: true, Version: "alpha-terms-1"}}
			gates := access.NewGates(c.Sources.Disabled).TermsGatedOff(c.Sources.TermsGatedOff)
			return fmt.Sprint(gates.For(register, access.Plan{UseClass: "consumer", Sources: []string{"alpha"}}, access.AudienceOwn, []string{"alpha-terms-1"}).Allowed())
		}},
	}
}

// headerVerdict serves the configured server on the loopback and sends a
// 10 KiB header block (net/http allows 4 KiB above the limit): accepted at the default, refused with 431 at 4096.
func headerVerdict(t *testing.T, c *config.Config) string {
	t.Helper()
	ln, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := server(t, c)
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	r, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ln.Addr().String()+"/healthz", nil)
	r.Header.Set("X-Pad", strings.Repeat("b", 10*1024))
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return fmt.Sprint(resp.StatusCode)
}

// probeVerdict points the healthcheck at a loopback server that answers in
// 300ms: inside the default probe_timeout, outside 100ms.
func probeVerdict(t *testing.T, c *config.Config) string {
	t.Helper()
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer slow.Close()
	_, port, _ := net.SplitHostPort(slow.Listener.Addr().String())
	probe := *c
	probe.Health.ListenAddr = "localhost:" + port
	return fmt.Sprint(httpapi.Probe(context.Background(), &probe) == nil)
}

// callerVerdict is the public listener's status for /v1/meta from peer, with
// X-Real-IP set to realIP when it is not empty.
func callerVerdict(t *testing.T, c *config.Config, peer, realIP string) string {
	t.Helper()
	h, err := httpapi.NewPublicHandler(httpapi.Deps{Config: c, ContractVersion: "0.1"})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/meta", nil)
	r.RemoteAddr = peer
	if realIP != "" {
		r.Header.Set("X-Real-IP", realIP)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return fmt.Sprint(w.Code)
}

func TestEveryKeyChangesBehaviour(t *testing.T) {
	req.Covers(t, "CFG-006")
	all := behaviours()
	for k, b := range limitBehaviours() {
		all[k] = b
	}
	for k, b := range perfBehaviours() {
		all[k] = b
	}
	for _, f := range config.Fields() {
		b, ok := all[f.Key]
		if !ok {
			t.Errorf("%s: no behaviour test; add one to behaviours()", f.Key)
			continue
		}
		delete(all, f.Key)
		t.Run(f.Key, func(t *testing.T) {
			t.Parallel()
			base := []string{"VFAPI_DB_URL=" + baseURL}
			def, err := config.Load(config.Options{Environ: base})
			if err != nil {
				t.Fatal(err)
			}
			env := base
			if f.Key == "db.url" {
				env = nil
			}
			if f.Key == "access.url" {
				env = append(env, "VFAPI_AUTH_PEPPER="+strings.Repeat("e", 32))
			}
			if f.Key == "admin.enabled" { // the console needs an access store
				env = append(env, "VFAPI_ACCESS_URL=postgres://access:pw@db.invalid:6002/x", "VFAPI_AUTH_PEPPER="+strings.Repeat("e", 32))
			}
			if f.Key == "callers.trusted_proxy_header" { // set together with its ranges
				env = append(env, "VFAPI_CALLERS_TRUSTED_PROXY_CIDR=10.0.0.0/8")
			}
			if f.Key == "callers.trusted_proxy_cidr" { // set together with its header
				env = append(env, "VFAPI_CALLERS_TRUSTED_PROXY_HEADER=X-Real-IP")
			}
			if f.Key == "clock.fixed_now" { // a fixed clock only on a test instance
				env = append(env, "VFAPI_AUTH_ENVIRONMENT=test")
			}
			if f.Key == "tiers.critical.per_key_inflight" { // a full service key leaves the general share (#168)
				env = append(env, "VFAPI_TIERS_PER_KEY_INFLIGHT=1")
			}
			if f.Key == "db.pool_max" { // two pods of one more need a higher limit
				env = append(env, "VFAPI_DB_READER_CONNECTION_LIMIT=18")
			}
			if f.Key == "db.rare_pool_max" { // a key's share fits the permits left
				env = append(env, "VFAPI_TIERS_PER_KEY_INFLIGHT=2")
			}
			if f.Key == "translation.writer_pool_max" { // two pods of 2 need a share of 4
				env = append(env, "VFAPI_TRANSLATION_WRITER_CONNECTION_SHARE=4")
			}
			if f.Key == "admin.rp_id" { // the id must cover the origin's host
				env = append(env, "VFAPI_ADMIN_ORIGIN=https://console.example.test")
			}
			changed, err := config.Load(config.Options{Environ: append(env, f.Env+"="+b.value)})
			if err != nil {
				t.Fatal(err)
			}
			before, after := b.observe(t, def), b.observe(t, changed)
			if before == after {
				t.Fatalf("setting %s=%s changed nothing observable (%q)", f.Env, b.value, before)
			}
		})
	}
	for key := range all {
		t.Errorf("behaviour for %s, which is not a declared key", key)
	}
}

// authSettings is what the authenticator and the key lifecycle are built
// with; their own tests prove each setting drives their behaviour.
func authSettings(t *testing.T, c *config.Config) string {
	t.Helper()
	return fmt.Sprintf("%+v", wire.AuthSettings(c))
}

// consoleSettings is what the owner console is built with; the console's
// own tests prove each setting drives its behaviour. The pepper is left out.
func consoleSettings(t *testing.T, c *config.Config) string {
	t.Helper()
	addr, on := wire.ConsoleListener(c)
	return fmt.Sprintf("%s %v %+v %v %+v", addr, on, wire.ConsoleGuard(c), wire.ConsoleOwners(c).EnrolmentTTL, wire.ConsoleWeb(c))
}

// translationPool is the writer role's pool of the translation fill.
func translationPool(t *testing.T, c *config.Config) string {
	t.Helper()
	pc, err := translatestore.PoolConfig(c)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%s:%d max=%d", pc.ConnConfig.Host, pc.ConnConfig.Port, pc.MaxConns)
}

// translationFill is the fill's queue settings.
func translationFill(_ *testing.T, c *config.Config) string {
	return fmt.Sprintf("%+v", wire.TranslationSettings(c))
}

func translationService(_ *testing.T, c *config.Config) string {
	return fmt.Sprintf("%+v", wire.ServiceSettings(c))
}

// translationLength is the limit of a translation's length where it is stored
// and where it is shown.
func translationLength(_ *testing.T, c *config.Config) string {
	return fmt.Sprintf("%+v %+v", wire.TranslationSettings(c).Length, wire.FeatureSettings(c).Length)
}

// translationEarly is the settings of the pass that translates new messages
// before an answer shows them.
func translationEarly(_ *testing.T, c *config.Config) string {
	return fmt.Sprintf("%+v", wire.FeatureSettings(c).Early)
}

func accessPool(t *testing.T, c *config.Config) string {
	t.Helper()
	pc, err := accessstore.PoolConfig(c)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%s:%d max=%d", pc.ConnConfig.Host, pc.ConnConfig.Port, pc.MaxConns)
}

// countingReader answers the built-in contract version and counts reads.
type countingReader struct{ reads int }

func (r *countingReader) ContractVersion(context.Context) (string, error) {
	r.reads++
	return dbcontract.ContractVersion, nil
}
