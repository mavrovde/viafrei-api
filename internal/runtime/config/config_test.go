package config_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func TestDefaultsValidate(t *testing.T) {
	req.Covers(t, "CFG-001")
	cfg, err := config.Load(config.Options{})
	if err != nil {
		t.Fatalf("defaults refused: %v", err)
	}
	if cfg.Deadline.Request.String() != "2s" {
		t.Fatalf("deadline.request default = %s", cfg.Deadline.Request)
	}
}

// TestPooledConnectionsLiveForHours: a connection and its prepared
// statements live 12 hours by default, idle or not, so a statement asked a
// few dozen times an hour reaches the five runs after which the plan cache
// keeps its generic plan; 24 hours is the ceiling of both, and a lifetime
// past the idle limit is refused.
func TestPooledConnectionsLiveForHours(t *testing.T) {
	req.Covers(t, "CFG-001")
	cfg, err := config.Load(config.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DB.MaxConnLifetime != 12*time.Hour || cfg.DB.MaxConnIdle != 12*time.Hour {
		t.Errorf("db.max_conn_lifetime %s, db.max_conn_idle %s: want 12h each", cfg.DB.MaxConnLifetime, cfg.DB.MaxConnIdle)
	}
	if _, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_MAX_CONN_LIFETIME=24h", "VFAPI_DB_MAX_CONN_IDLE=24h"}}); err != nil {
		t.Errorf("24h is allowed: %v", err)
	}
	_, err = config.Load(config.Options{Environ: []string{"VFAPI_DB_MAX_CONN_LIFETIME=25h", "VFAPI_DB_MAX_CONN_IDLE=25h"}})
	assertRefused(t, err, "db.max_conn_lifetime:", "db.max_conn_idle:")
	_, err = config.Load(config.Options{Environ: []string{"VFAPI_DB_MAX_CONN_LIFETIME=13h"}})
	assertRefused(t, err, "db.max_conn_idle: 12h0m0s is shorter than db.max_conn_lifetime 13h0m0s")
}

func TestEveryKeyIsDeclaredCompletely(t *testing.T) {
	req.Covers(t, "CFG-001")
	fields := config.Fields()
	if len(fields) < 20 {
		t.Fatalf("only %d keys reflected; the walk did not read the declaration", len(fields))
	}
	for _, f := range fields {
		if f.Desc == "" {
			t.Errorf("%s: no description", f.Key)
		}
		if f.Secret {
			continue
		}
		if f.Type != "bool" && f.Type != "list" && f.Key != "contract.expected" && f.Validate == "" {
			t.Errorf("%s: no bounds", f.Key)
		}
	}
}

func TestEnvironmentOverridesFileOverridesDefault(t *testing.T) {
	req.Covers(t, "CFG-002")
	path := writeFile(t, "server:\n  max_uri_bytes: 4096\n  max_header_bytes: 8192\n")
	cfg, err := config.Load(config.Options{
		File:    path,
		Environ: []string{"VFAPI_SERVER_MAX_URI_BYTES=3000"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.MaxURIBytes != 3000 {
		t.Errorf("env did not win: %d", cfg.Server.MaxURIBytes)
	}
	if cfg.Server.MaxHeaderBytes != 8192 {
		t.Errorf("file did not win over default: %d", cfg.Server.MaxHeaderBytes)
	}
}

func TestFileNamedByEnvironment(t *testing.T) {
	req.Covers(t, "CFG-002")
	path := writeFile(t, "log:\n  level: debug\n")
	cfg, err := config.Load(config.Options{Environ: []string{config.FileEnv + "=" + path}})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Log.Level != "debug" {
		t.Fatalf("log.level = %q", cfg.Log.Level)
	}
}

func TestSecretFromFileVariant(t *testing.T) {
	req.Covers(t, "CFG-002")
	path := writeFile(t, "postgres://reader:planted-file-secret@db/x\n")
	cfg, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_URL_FILE=" + path}, RequireSecrets: true})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DB.URL.Reveal() != "postgres://reader:planted-file-secret@db/x" {
		t.Fatalf("secret not read from file")
	}
}

func TestSecretSetTwiceRefused(t *testing.T) {
	req.Covers(t, "CFG-002", "CFG-003")
	path := writeFile(t, "postgres://reader:planted-file-secret@db/x\n")
	_, err := config.Load(config.Options{Environ: []string{
		"VFAPI_DB_URL=postgres://reader:planted-env-secret@db/x",
		"VFAPI_DB_URL_FILE=" + path,
	}, RequireSecrets: true})
	assertRefused(t, err, "db.url: set by both VFAPI_DB_URL and VFAPI_DB_URL_FILE")
	if strings.Contains(err.Error(), "planted-env-secret") || strings.Contains(err.Error(), "planted-file-secret") {
		t.Fatal("the refusal printed the secret")
	}
}

func TestSecretInConfigFileRefused(t *testing.T) {
	req.Covers(t, "CFG-002", "CFG-007")
	path := writeFile(t, "db:\n  url: postgres://reader:planted-yaml-secret@db/x\n")
	_, err := config.Load(config.Options{File: path})
	assertRefused(t, err, "db.url: is a secret")
	if strings.Contains(err.Error(), "planted-yaml-secret") {
		t.Fatal("the refusal printed the secret")
	}
}

func TestBootRefusesEveryViolationAtOnce(t *testing.T) {
	req.Covers(t, "CFG-003")
	path := writeFile(t, "server:\n  no_such_key: 1\n")
	_, err := config.Load(config.Options{
		File: path,
		Environ: []string{
			"VFAPI_DB_POOL_MAX=65",
			"VFAPI_DEADLINE_REQUEST=3s",
			"VFAPI_LOG_LEVEL=chatty",
			"VFAPI_NO_SUCH_VARIABLE=1",
		},
	})
	assertRefused(t, err,
		"server.no_such_key: unknown key in the config file",
		"VFAPI_NO_SUCH_VARIABLE: unknown environment variable",
		"db.pool_max: above the maximum 64",
		"deadline.request: above the maximum 2s",
		"log.level: not one of debug info warn error",
	)
}

func TestMalformedValuesNamed(t *testing.T) {
	req.Covers(t, "CFG-003")
	_, err := config.Load(config.Options{Environ: []string{
		"VFAPI_DB_POOL_MAX=four",
		"VFAPI_SERVER_READ_TIMEOUT=5",
		"VFAPI_DOCS_ENABLED=maybe",
	}})
	assertRefused(t, err, "db.pool_max:", "server.read_timeout:", "docs.enabled:")
}

func TestCrossFieldRules(t *testing.T) {
	req.Covers(t, "CFG-004")
	_, err := config.Load(config.Options{Environ: []string{
		"VFAPI_DB_POOL_MIN=5",
		"VFAPI_DB_POOL_MAX=4",
		"VFAPI_DEADLINE_REQUEST=300ms",
		"VFAPI_DEADLINE_RESERVE=300ms",
		"VFAPI_HEALTH_READY_TIMEOUT=500ms",
		"VFAPI_DB_MAX_CONN_IDLE=10m",
		"VFAPI_TRANSLATION_WRITER_POOL_MAX=2",
		"VFAPI_TRANSLATION_SERVICE_TIMEOUT=140ms",
	}})
	assertRefused(t, err,
		"db.pool_min: 5 is larger than the requests' pool, db.pool_max 4 less db.rare_pool_max 1",
		"translation.service_timeout: 140ms is not more than translation.service_budget 140ms",
		"translation.writer_pool_max: 2 is more than half of translation.writer_connection_share 2 (a rollout runs two pods)",
		"db.max_conn_idle: 10m0s is shorter than db.max_conn_lifetime 12h0m0s",
		"deadline.reserve:",
		"health.ready_timeout:",
		"db.statement_timeout_floor:",
		"compose.part_deadline: 800ms × 2 parts is longer than deadline.request minus deadline.reserve",
		"compose.along_part_deadline: 1.5s is not shorter than deadline.request minus deadline.reserve",
		"compose.cards_time_min: 150ms is longer than deadline.request minus deadline.reserve",
	)
	_, err = config.Load(config.Options{Environ: []string{"VFAPI_DEADLINE_REQUEST=1s", "VFAPI_COMPOSE_PART_DEADLINE=450ms", "VFAPI_COMPOSE_ALONG_PART_DEADLINE=900ms", "VFAPI_COMPOSE_CARDS_TIME_MIN=951ms"}})
	assertRefused(t, err, "compose.cards_time_min: 951ms is longer than deadline.request minus deadline.reserve")
	_, err = config.Load(config.Options{Environ: []string{"VFAPI_FUEL_PRICE_FRESH=2h", "VFAPI_FUEL_PRICE_CURRENT=1h"}})
	assertRefused(t, err, "fuel.price_fresh: 2h0m0s is longer than fuel.price_current 1h0m0s")
	if _, err = config.Load(config.Options{Environ: []string{"VFAPI_FUEL_PRICE_FRESH=1h", "VFAPI_FUEL_PRICE_CURRENT=1h"}}); err != nil {
		t.Errorf("a price as long fresh as current: %v", err)
	}
	// A call begun at the end of an ask ends before the row's transaction
	// does (#105 E1): each key within its bounds, the two together not.
	_, err = config.Load(config.Options{Environ: []string{"VFAPI_TRANSLATION_ASK_TIME=8200ms"}})
	assertRefused(t, err, "translation.ask_time: 8.2s and one translation.timeout 1.8s are not less than the 10s after which the database ends the transaction that holds the row")
	for _, env := range [][]string{{"VFAPI_TRANSLATION_ASK_TIME=8199ms"}, {"VFAPI_TRANSLATION_ASK_TIME=8200ms", "VFAPI_TRANSLATION_TIMEOUT=1s"}} {
		if _, err := config.Load(config.Options{Environ: env}); err != nil {
			t.Errorf("%v: %v", env, err)
		}
	}
	// A shutdown lets a translator call begun before it end (#105 C3).
	_, err = config.Load(config.Options{Environ: []string{"VFAPI_TRANSLATION_DRAIN_TIMEOUT=1s"}})
	assertRefused(t, err, "translation.drain_timeout: 1s is less than translation.timeout 1.8s (a call begun before the shutdown must be able to end)")
	if _, err := config.Load(config.Options{Environ: []string{"VFAPI_TRANSLATION_DRAIN_TIMEOUT=1s", "VFAPI_TRANSLATION_TIMEOUT=1s"}}); err != nil {
		t.Errorf("a drain as long as one call: %v", err)
	}
	// One part fits the budget, every part together does not.
	_, err = config.Load(config.Options{Environ: []string{"VFAPI_DEADLINE_REQUEST=1s", "VFAPI_COMPOSE_PART_DEADLINE=500ms", "VFAPI_COMPOSE_ALONG_PART_DEADLINE=900ms"}})
	assertRefused(t, err, "compose.part_deadline: 500ms × 2 parts is longer than deadline.request minus deadline.reserve")
	if _, err := config.Load(config.Options{Environ: []string{"VFAPI_DEADLINE_REQUEST=1s", "VFAPI_COMPOSE_PART_DEADLINE=450ms", "VFAPI_COMPOSE_ALONG_PART_DEADLINE=900ms"}}); err != nil {
		t.Errorf("every part fits the budget: %v", err)
	}
	// The parts along a motorway run side by side: each must end inside the
	// request's budget.
	_, err = config.Load(config.Options{Environ: []string{"VFAPI_DEADLINE_REQUEST=1s", "VFAPI_COMPOSE_PART_DEADLINE=450ms", "VFAPI_COMPOSE_ALONG_PART_DEADLINE=950ms"}})
	assertRefused(t, err, "compose.along_part_deadline: 950ms is not shorter than deadline.request minus deadline.reserve")
	// One stored body must fit the result cache; a cache of 0 bytes stores
	// nothing, so any entry size is allowed with it.
	_, err = config.Load(config.Options{Environ: []string{"VFAPI_CACHE_MAX_BYTES=1048576", "VFAPI_CACHE_MAX_ENTRY_BYTES=2097152"}})
	assertRefused(t, err, "cache.max_entry_bytes: 2097152 is more than cache.max_bytes 1048576")
	if _, err := config.Load(config.Options{Environ: []string{"VFAPI_CACHE_MAX_BYTES=0", "VFAPI_CACHE_MAX_ENTRY_BYTES=2097152"}}); err != nil {
		t.Errorf("a cache that stores nothing bounds no entry: %v", err)
	}
	// A default within its bounds, a radius's base within its cap.
	_, err = config.Load(config.Options{Environ: []string{"VFAPI_ROADS_SITUATIONS_DEFAULT=50", "VFAPI_ROADS_SITUATIONS_MAX=40",
		"VFAPI_ROADS_AROUND_RADIUS_MIN_M=30000", "VFAPI_SPOT_FUEL_BASE_M=80", "VFAPI_SPOT_REST_BASE_M=301"}})
	assertRefused(t, err,
		"roads.situations_default: 50 is more than roads.situations_max 40",
		"roads.around_radius_default_m: 25000 is not within roads.around_radius_min_m 30000 and roads.around_radius_max_m 100000",
		"spot.fuel_base_m: 80 is more than spot.fuel_cap_m 75",
		"spot.rest_base_m: 301 is more than spot.rest_cap_m 300")
	_, err = config.Load(config.Options{Environ: []string{"VFAPI_ROADS_AROUND_RADIUS_MAX_M=20000"}})
	assertRefused(t, err, "roads.around_radius_default_m: 25000 is not within roads.around_radius_min_m 1000 and roads.around_radius_max_m 20000")
	_, err = config.Load(config.Options{Environ: []string{"VFAPI_ROADS_AROUND_RADIUS_MIN_M=60000", "VFAPI_ROADS_AROUND_RADIUS_MAX_M=50000", "VFAPI_ROADS_AROUND_RADIUS_DEFAULT_M=55000"}})
	assertRefused(t, err, "roads.around_radius_default_m: 55000 is not within roads.around_radius_min_m 60000 and roads.around_radius_max_m 50000")
}

func TestMissingRequiredSecret(t *testing.T) {
	req.Covers(t, "CFG-003")
	_, err := config.Load(config.Options{RequireSecrets: true})
	assertRefused(t, err, "db.url: required")
}

func TestSecretNeverPrinted(t *testing.T) {
	req.Covers(t, "CFG-007")
	const planted = "planted-secret-value-7f3a"
	cfg, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_URL=postgres://reader:" + planted + "@db/x"}})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	logger.Info("config", "cfg", cfg, "url", cfg.DB.URL)
	slog.New(slog.NewTextHandler(&buf, nil)).Info("config", "cfg", cfg)
	j, _ := json.Marshal(cfg)
	buf.Write(j)
	fmt.Fprintf(&buf, "%v %+v %#v %s %q %x", cfg, cfg, cfg, cfg.DB.URL, cfg.DB.URL, cfg.DB.URL)
	// Each printable method on its own, since fmt prefers Format over them.
	text, _ := cfg.DB.URL.MarshalText()
	buf.WriteString(cfg.DB.URL.String() + cfg.DB.URL.GoString() + string(text) + cfg.DB.URL.LogValue().String())
	if strings.Contains(buf.String(), planted) {
		t.Fatalf("a printable form carried the secret:\n%s", buf.String())
	}
	if !strings.Contains(buf.String(), config.Redacted) {
		t.Fatal("the redaction marker is missing, so nothing was printed")
	}
}

func TestReferenceIsCurrent(t *testing.T) {
	req.Covers(t, "CFG-005")
	var buf bytes.Buffer
	if err := config.WriteReference(&buf); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("..", "..", "..", "docs", "configuration.md")
	if os.Getenv("UPDATE_GENERATED") == "1" {
		if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(path) // #nosec G304 -- fixed repository path
	if err != nil {
		t.Fatalf("docs/configuration.md unreadable: %v (run: make generate)", err)
	}
	if !bytes.Equal(got, buf.Bytes()) {
		t.Fatal("docs/configuration.md drifted from the declaration; run: make generate")
	}
	for _, f := range config.Fields() {
		if !bytes.Contains(got, []byte("`"+f.Key+"`")) {
			t.Errorf("reference lacks %s", f.Key)
		}
	}
}

func writeFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func assertRefused(t *testing.T, err error, wants ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("configuration accepted; expected a refusal")
	}
	for _, want := range wants {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal lacks %q:\n%v", want, err)
		}
	}
}

func TestCrossFieldAuthRules(t *testing.T) {
	req.Covers(t, "CFG-004")
	_, err := config.Load(config.Options{Environ: []string{
		"VFAPI_AUTH_KEY_PREFIX_TEST=vf_live_",
		"VFAPI_AUTH_REVOCATION_PROPAGATION=30s",
		"VFAPI_AUTH_KEY_CACHE_TTL=10s",
		"VFAPI_ACCESS_URL=postgres://access@db.invalid/x",
		"VFAPI_AUTH_PEPPER_PREVIOUS=short",
	}})
	assertRefused(t, err,
		"auth.key_prefix_test: equal to auth.key_prefix_live",
		"auth.revocation_propagation: 30s is longer than auth.key_cache_ttl 10s",
		"auth.pepper: required with access.url",
		"auth.pepper_previous: shorter than 32 bytes",
	)
	same := strings.Repeat("s", 32)
	_, err = config.Load(config.Options{Environ: []string{"VFAPI_AUTH_PEPPER=" + same, "VFAPI_AUTH_PEPPER_PREVIOUS=" + same, "VFAPI_AUTH_KEY_PREFIX_LIVE=Bad"}})
	assertRefused(t, err, "auth.pepper_previous: equal to auth.pepper", "auth.key_prefix_live: fails the key_prefix rule")
	if _, err := config.Load(config.Options{Environ: []string{"VFAPI_AUTH_PEPPER=" + same, "VFAPI_ACCESS_URL=postgres://a@b/c"}}); err != nil {
		t.Fatal(err)
	}
}

// The national fuel board's max-age is 60 seconds by default and never
// above: the data steward's ruling FB8 (amended 2026-12-11) caps it, and a
// larger value refuses to start.
func TestTheFuelBoardMaxAgeIsCappedAtAMinute(t *testing.T) {
	req.Covers(t, "CFG-003")
	if d := config.Defaults().Cache.FuelBoard; d != time.Minute {
		t.Errorf("default %v, want 60s", d)
	}
	c, err := config.Load(config.Options{Environ: []string{"VFAPI_CACHE_FUEL_BOARD=60s"}})
	if err != nil || c.Cache.FuelBoard != time.Minute {
		t.Fatalf("60s: %v %v", c, err)
	}
	_, err = config.Load(config.Options{Environ: []string{"VFAPI_CACHE_FUEL_BOARD=61s"}})
	assertRefused(t, err, "cache.fuel_board: above the maximum 60s")
}

// The lasting roads must answer until they are read again: a stale bound
// shorter than their cadence is refused.
func TestTheLastingRoadsAnswerUntilTheyAreReadAgain(t *testing.T) {
	_, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_KEPT_ROADS_STALE_FOR=23h"}})
	assertRefused(t, err, "db.kept_roads_stale_for:")
	if _, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_KEPT_ROADS_STALE_FOR=24h"}}); err != nil {
		t.Error(err)
	}
}

// A keeper waits at least one tick after a read that failed.
func TestTheKeepersWaitNoShorterThanATick(t *testing.T) {
	_, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_KEPT_TICK=20s", "VFAPI_DB_KEPT_RETRY_MAX=19s"}})
	assertRefused(t, err, "db.kept_retry_max: 19s is shorter than db.kept_tick 20s")
	if _, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_KEPT_TICK=20s", "VFAPI_DB_KEPT_RETRY_MAX=20s"}}); err != nil {
		t.Errorf("one tick: %v", err)
	}
}

// The index of a whole town's charging places and filling stations answers at
// least until its next read.
func TestTheEnergyIndexIsNotTooOldBeforeItsNextRead(t *testing.T) {
	_, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_KEPT_INDEX_REFRESH_AT=2h", "VFAPI_DB_KEPT_INDEX_STALE_FOR=119m"}})
	assertRefused(t, err, "db.kept_index_stale_for: 1h59m0s is shorter than db.kept_index_refresh_at 2h0m0s")
	if _, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_KEPT_INDEX_REFRESH_AT=2h", "VFAPI_DB_KEPT_INDEX_STALE_FOR=2h"}}); err != nil {
		t.Errorf("as old as its next read: %v", err)
	}
	_, err = config.Load(config.Options{Environ: []string{"VFAPI_DB_KEPT_INDEX_REFRESH_AT=1h", "VFAPI_DB_KEPT_INDEX_SPREAD=1h"}})
	assertRefused(t, err, "db.kept_index_spread: 1h0m0s is not shorter than db.kept_index_refresh_at 1h0m0s")
	if _, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_KEPT_INDEX_REFRESH_AT=1h", "VFAPI_DB_KEPT_INDEX_SPREAD=59m"}}); err != nil {
		t.Errorf("a spread below the cadence: %v", err)
	}
}

// A near list read less often than the keepers look would end before it is
// read again: refused, unless it or the keepers are off.
func TestTheNearListsAreReadNoFasterThanTheKeepersLook(t *testing.T) {
	for _, env := range [][]string{{"VFAPI_DB_KEPT_NEAR_REFRESH_AT=5s"}, {"VFAPI_DB_KEPT_TICK=31s"}} {
		_, err := config.Load(config.Options{Environ: env})
		assertRefused(t, err, "db.kept_near_refresh_at:")
	}
	for _, env := range [][]string{{"VFAPI_DB_KEPT_NEAR_REFRESH_AT=10s"}, {"VFAPI_DB_KEPT_NEAR_REFRESH_AT=0s"},
		{"VFAPI_DB_KEPT_TICK=31s", "VFAPI_DB_KEPT_REFRESH_AT=0s"}} {
		if _, err := config.Load(config.Options{Environ: env}); err != nil {
			t.Errorf("%v: %v", env, err)
		}
	}
}

// The reads held around a place are held in the keepers' room: a bound of
// their own past the room's is refused, unless none is held, and one nobody
// set is the room's where that is smaller.
func TestTheReadsAroundAPlaceFitTheKeepersRoom(t *testing.T) {
	const small = "VFAPI_DB_KEPT_MAX_BYTES=2097152"
	_, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_KEPT_PLACES_MAX_BYTES=33554432", small}})
	assertRefused(t, err, "db.kept_places_max_bytes:")
	for _, c := range []struct {
		env  []string
		want int
	}{
		{nil, 32 << 20},
		{[]string{small}, 2 << 20},
		{[]string{small, "VFAPI_DB_KEPT_PLACES_MAX_BYTES=2097152"}, 2 << 20},
		{[]string{small, "VFAPI_DB_KEPT_PLACES_MAX_BYTES=33554432", "VFAPI_DB_KEPT_PLACES_MAX_ENTRIES=0"}, 32 << 20},
	} {
		if cfg, err := config.Load(config.Options{Environ: c.env}); err != nil || cfg.DB.KeptPlacesMaxBytes != c.want {
			t.Errorf("%v: %v, want %d bytes", c.env, err, c.want)
		}
	}
}
