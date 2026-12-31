//go:build integration

// Package examplerun_test runs every documented example (api/examples, the
// examples the OpenAPI document carries) against the service on the synthetic
// fixture set, and fails when an answer drifts from its example (DX-003).
// Record mode rewrites the examples' answers; docs/examples.md says when.
package examplerun_test

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/api"
	"github.com/mavrovde/viafrei-api/internal/adapters/accessstore"
	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/app/auth"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/app/health"
	"github.com/mavrovde/viafrei-api/internal/app/opsstats"
	"github.com/mavrovde/viafrei-api/internal/buildinfo"
	"github.com/mavrovde/viafrei-api/internal/dbcontract"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/fixtures"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/runtime/wire"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
	"github.com/mavrovde/viafrei-api/internal/testkit/fakelive"
	"github.com/mavrovde/viafrei-api/internal/testkit/oascheck"
	"github.com/mavrovde/viafrei-api/internal/testkit/pace"
	"github.com/mavrovde/viafrei-api/internal/testkit/pgtest"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

var record = flag.Bool("examples.record", false, "rewrite the answers of api/examples from the service on the fixtures")

// root is the repository root, relative to this package.
const root = "../../.."

const testBound = pace.Guard

// The fixed inputs every example is answered under, so that an answer is a
// function of the fixtures and the code only.
const (
	profile   = "tiny"
	seed      = 1
	requestID = "example-request-0001"
	keyID     = "examplekey"
	// examplePepper is the access store's pepper in the example run: a fixed
	// test value; no key is ever MACed with it (the examples authenticate by
	// keyAuth).
	examplePepper = "example-run-pepper-not-a-secret-0123456789"
)

var (
	now   = fixtures.ReferenceInstant.AddDate(0, 0, 2)
	build = buildinfo.Info{Version: "1.0.0-example", Commit: "0123456789ab"}
)

var db *pgtest.DB

func TestMain(m *testing.M) {
	answerseed.Use(answers.Registered{Source: "roads_alpha", Answers: []byte(`{"scope": "national", "reads": ["national"]}`)})
	flag.Parse()
	// Starting the container is setup, outside every test body's bound.
	// Seeding the fixture set is setup too: done in the first test body
	// it counted against that test's bound, and grew with every example.
	if err := seedFixtures(); err != nil {
		fmt.Fprintln(os.Stderr, "seeding the fixture set:", err)
		os.Exit(1)
	}
	if err := plantTown(); err != nil {
		fmt.Fprintln(os.Stderr, "planting the example's town:", err)
		db.Stop()
		os.Exit(1)
	}
	if err := plantFacts(); err != nil {
		fmt.Fprintln(os.Stderr, "planting the examples' facts:", err)
		db.Stop()
		os.Exit(1)
	}
	fake, err := startFake()
	if err != nil {
		fmt.Fprintln(os.Stderr, "starting the fake live refresher:", err)
		db.Stop()
		os.Exit(1)
	}
	code := m.Run()
	if refreshStore != nil {
		refreshStore.Close()
	}
	if err := fake.Stop(); err != nil {
		fmt.Fprintln(os.Stderr, "the fake live refresher:", err)
		code = 1
	}
	db.Stop()
	os.Exit(code)
}

// load opens the service's store on the fixture set TestMain seeded.
func load(t *testing.T, extra ...string) (*config.Config, *store.Store) {
	t.Helper()
	cfg, err := config.Load(config.Options{Environ: append([]string{"VFAPI_DB_URL=" + db.ReaderURL, "VFAPI_ACCESS_URL=" + db.AccessURL, "VFAPI_AUTH_PEPPER=" + examplePepper,
		"VFAPI_REFRESH_SOURCES_FILE=" + filepath.Join(root, "test", "live", "registry.json")}, extra...), RequireSecrets: true})
	if err != nil {
		t.Fatal(err)
	}
	octx, ocancel := context.WithTimeout(context.Background(), testBound)
	defer ocancel()
	st, err := store.Open(octx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	return cfg, st
}

// refreshStore is the access store the refreshes are recorded in, the
// API's own role as in service: one pool for the whole run, closed by
// TestMain, so the examples do not each hold connections of their own.
var refreshStore *accessstore.Store

func writer(t *testing.T, cfg *config.Config) *accessstore.Store {
	t.Helper()
	if refreshStore == nil {
		as, err := accessstore.Open(context.Background(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		refreshStore = as
	}
	return refreshStore
}

// seedFixtures seeds the fixture set and the rows the examples are answered
// on (fixtures.ExamplePlants) through the pinned image's test seed, in one
// seed: the read contract's relations are views, written only by the seed.
func seedFixtures() error {
	var buf bytes.Buffer
	if _, err := fixtures.Generate(&buf, profile, seed, dbcontract.ContractVersion); err != nil {
		return err
	}
	if err := fixtures.ExamplePlants(&buf, profile, seed, dbcontract.ContractVersion, now, freshReports); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), pgtest.SetupBound)
	defer cancel()
	var err error
	db, err = pgtest.Seeded(ctx, buf.String())
	return err
}

// plantFacts gives the documented car parks, filling station and station what
// their publishers state of them, which the fixtures hold none of, and every
// car park's record one time of reading: the seed stamps its own clock.
func plantFacts() error {
	ctx, cancel := context.WithTimeout(context.Background(), pgtest.SetupBound)
	defer cancel()
	conn, err := pgx.Connect(ctx, db.OwnerURL)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()
	read := now.AddDate(0, 0, -1)
	for _, q := range []string{
		`update public.parking_facilities set last_seen_at = $1`,
		`update public.parking_facilities set opening = '{"opening_hours": "Mo-Fr 06:00-22:00; Sa 08:00-20:00; PH off", "fees": "2 EUR", "max_stay": "13:00"}',
		   address = '{"text": "Marktweg 1, 10001 Kansilkamp"}', capacity_total = 120, capacity_disabled = 4, provider_updated_at = $1 where id in (9, 27)`,
		`update public.fuel_stations set opening_times = '[{"text": "Mo-Sa", "start": "06:00:00", "end": "22:00:00"}, {"text": "Sonntag, Feiertag", "start": "08:00:00", "end": "20:00:00"}]',
		   overrides = '["03.04.2026, 10:00:00 - 03.04.2026, 14:00:00: geöffnet"]', detail_refreshed_at = $1 where id = '00000000-0000-4000-8000-000000000002'`,
		`update public.db_stations set has_wifi = true, has_parking = true, has_car_rental = false, service_phone = '030/5550100', mobility_service = 'Nur nach Voranmeldung',
		   mobility_staff = '{"hours": {"monday1": ["06:00", "22:00"], "friday1": ["06:00", "22:00"]}, "staffOnSite": true, "meetingPoint": "Bahnsteig 1"}', last_seen_at = $1 where eva_no = '8001001'`,
	} {
		if _, err := conn.Exec(ctx, q, read); err != nil {
			return err
		}
	}
	return nil
}

// plantTown gives two charging sites and a filling station of the fixtures the
// address of the Gemeinde they lie in, the sites a price and a charging site
// list: the fixtures hold none of it, and the examples of a whole town are
// answered on it.
func plantTown() error {
	ctx, cancel := context.WithTimeout(context.Background(), pgtest.SetupBound)
	defer cancel()
	conn, err := pgx.Connect(ctx, db.OwnerURL)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()
	for _, q := range []string{
		`update public.charging_sites set city = 'Ditmoau' where site_id in ('cs-08-0021', 'cs-08-0023')`,
		`update public.fuel_stations set city = 'Ditmoau' where id = '00000000-0000-4000-8000-000000000022'`,
		`update public.charging_points set price_per_kwh = 0.49, price_tax_included = false, price_currency = 'EUR', price_last_updated = $1 where site_id = 'cs-08-0021'`,
		`update public.charging_points set price_per_kwh = 0.55, price_tax_included = true, price_currency = 'EUR', price_last_updated = $1 where site_id = 'cs-08-0023'`,
		`insert into public.energy_page_key_heads (kind, generation, total, feed_counts, content_md5, built_at, checked_at, build_ms)
 values ('charging', 1, 2, '{"charge_alpha": 1, "chargepool_gamma": 1}', 'x', $1, $1, 0)`,
		`insert into public.energy_page_keys (kind, generation, ord, source_feed, item_id, slug, day) select 'charging', 1, row_number() over (order by site_id), source_feed, site_id,
 'beispiel-ditmoau-' || right(site_id, 2), to_char($1::timestamptz, 'YYYY-MM-DD') from public.charging_sites where site_id in ('cs-08-0021', 'cs-08-0023')`,
	} {
		var args []any
		if strings.Contains(q, "$1") {
			args = append(args, now.AddDate(0, 0, -3))
		}
		if _, err := conn.Exec(ctx, q, args...); err != nil {
			return err
		}
	}
	return nil
}

// freshReports are, on the charging sites the examples document, reports
// made minutes before the examples' clock (now, the end of the fixture
// window): the fixtures' own reports are spread over whole days, so at that
// clock every one of them is older than the 30-minute status limit and the
// examples would show only stale points. With these, each documented site
// shows a live point beside its stale ones and a non-null availableNow.
var freshReports = []fixtures.Report{
	{Point: "DE*SYN*E000010", Age: 5 * time.Minute, State: "available"},
	{Point: "DE*SYN*E000011", Age: 12 * time.Minute, State: "occupied"},
	{Point: "DE*SYN*E000020", Age: 8 * time.Minute, State: "available"},
}

// startFake runs the fake live refresher over the examples' database with
// the repository's registry and script, and records the example key every
// example asks as, so a refresh can link its asker.
func startFake() (*fakelive.Fake, error) {
	ctx, cancel := context.WithTimeout(context.Background(), pgtest.SetupBound)
	defer cancel()
	conn, err := pgx.Connect(ctx, db.OwnerURL)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, `insert into access.plan (plan_name, use_class, tier, scopes, sources, changed_at, rate_per_second, burst, quota_day, quota_month)
		values ('example', 'commercial', 'standard', '{}', '{}', $1, 1, 1, 0, 0)`, now); err != nil {
		return nil, err
	}
	if _, err := conn.Exec(ctx, `insert into access.api_key (key_id, environment, plan_name, label, contact, mac, issued_at, expires_at, changed_at, audience)
		values ($2, 'live', 'example', 'examples', 'examples@example.test', decode(repeat('00', 32), 'hex'), $1, $1::timestamptz + interval '90 days', $1, 'own')`, now, keyID); err != nil {
		return nil, err
	}
	sc, err := fakelive.Load(filepath.Join(root, "test", "live", "registry.json"), filepath.Join(root, "test", "live", "fakelive.json"))
	if err != nil {
		return nil, err
	}
	return fakelive.Start(ctx, db.OwnerURL, sc)
}

// keyAuth admits every request as the example's key.
type keyAuth struct{ p auth.Principal }

func (k keyAuth) Authenticate(context.Context, string, string) (auth.Principal, error) {
	return k.p, nil
}

func principal(k *api.Key) auth.Principal {
	rec := access.Record{ID: keyID, Environment: access.Live, ExpiresAt: now.AddDate(0, 0, 90),
		Plan: access.Plan{Name: "example", Tier: "standard"}}
	if k != nil {
		rec.Plan.UseClass, rec.Plan.Sources = access.UseClass(k.UseClass), k.Sources
		rec.Audience = access.Audience(k.Audience)
		for _, s := range k.Scopes {
			rec.Plan.Scopes = append(rec.Plan.Scopes, access.Scope(s))
		}
	}
	return auth.Principal{Key: rec}
}

// exampleStatements are the plan statistics of the example: fixed figures,
// as the statement statistics of the database vary with every run (the
// operation reads them from memory, not from the fixtures).
type exampleStatements struct{}

func (exampleStatements) Window(time.Duration) (opsstats.Report, error) {
	lorryRules := int64(1312)
	return opsstats.Report{
		From: now.Add(-time.Minute), To: now,
		Rows: []opsstats.Row{
			{Name: "api_lookup_eva", Held: true, Since: now.Add(-time.Minute), Plan: &opsstats.Plan{QueryID: 4411982374410958301, Nodes: []opsstats.Node{
				{Type: "Limit"}, {Type: "Index Scan", Relation: "public.stops"}}},
				Delta: opsstats.Counters{Calls: 118, PlanMs: 0, ExecMs: 41.3, Rows: 118, SharedBlocksRead: 2}},
			{Name: "api_lorry_rules", Held: true, Since: now.Add(-30 * time.Second), Plan: &opsstats.Plan{QueryID: -2093845712093847561, Nodes: []opsstats.Node{
				{Type: "Sort"}, {Type: opsstats.SeqScan, Relation: "public.lorry_rules"}}},
				Delta: opsstats.Counters{Calls: 7, Plans: 1, PlanMs: 0.82, ExecMs: 3.5, Rows: 140}},
			{Name: "api_schema_facts", Since: now.Add(-time.Minute), Plan: &opsstats.Plan{QueryID: 7310428117254413312, Nodes: []opsstats.Node{{Type: "Result"}}}},
		},
		RelationSizes: map[string]opsstats.Size{"public.lorry_rules": {Bytes: 106496, Rows: &lorryRules}},
	}, nil
}

// exampleSettings are the service's settings with each part of a composed
// answer bounded by the test's own bound, not the service's sub-deadline: at
// 800 ms a part read on a loaded machine (a cold statement, a new
// connection) can miss it, and Germany now then answers that tile
// "timeout", a drift a loaded full run shows and the same example alone
// does not. An example documents the answer, not a race with the wall
// clock: a part slower than the test's bound fails the test anyway
// (TST-012), and the timeout outcome has its own tests in the features.
func exampleSettings(cfg *config.Config) features.Settings {
	set := wire.FeatureSettings(cfg)
	set.PartDeadline = testBound
	return set
}

// service is the real handler, use cases and store for a request of key k, its
// stored answers judged by versions when it is not nil.
func service(t *testing.T, cfg *config.Config, st *store.Store, k *api.Key, versions httpapi.VersionReader) http.Handler {
	t.Helper()
	clock := func() time.Time { return now }
	expected, err := health.ExpectedVersion(cfg.Contract.Expected, dbcontract.ContractVersion)
	if err != nil {
		t.Fatal(err)
	}
	svc := features.New(features.Repositories{Register: st, Charging: st, ChargingPlaces: st, Parking: st, Places: st, Resolver: st, Roads: st, Weather: st, Rules: st, Transit: st, Fuel: st, FuelBoards: st, Hydrogen: st, Speed: st, Sharing: st, Addresses: st, Pois: st, Locations: st, Disruptions: st, Nearby: st, Lorry: st, Catalogue: st, National: st, Affected: st, Coverage: st, States: st, TrainBoards: st, Bays: st, CityTraffic: st, RoadContext: st, Coaches: st, Pages: st, EnergyIndex: st, Now: st, Motorways: st, MapLayers: st, Spots: st, Translations: st}, exampleSettings(cfg), clock)
	refreshes, err := wire.Refreshes(cfg, writer(t, cfg), st.Lookup)
	if err != nil {
		t.Fatal(err)
	}
	svc.WithRefreshes(refreshes)
	// locateSpot is served as in production: only while the reader
	// session logs no bound value.
	unlogged := health.NewUnlogged(st)
	unlogged.Check(t.Context())
	h, err := httpapi.NewHandler(httpapi.Deps{
		Config: cfg, Build: build, ContractVersion: dbcontract.ContractVersion, Now: clock,
		Readiness: health.NewChecker(st, expected, cfg.Health.ReadyTimeout).WithUnlogged(unlogged),
		Auth:      keyAuth{principal(k)}, Sources: st, Versions: versions,
		Features: svc, Statements: exampleStatements{}, SpotGuard: unlogged,
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// ask answers one example through service.
func ask(t *testing.T, cfg *config.Config, st *store.Store, e api.Example) (int, []byte) {
	t.Helper()
	h := service(t, cfg, st, e.Key, nil)
	ctx, cancel := context.WithTimeout(context.Background(), testBound)
	defer cancel()
	var sent io.Reader
	if e.Body != nil {
		sent = bytes.NewReader(e.Body)
	}
	r := httptest.NewRequestWithContext(ctx, e.HTTPMethod(), e.Request, sent)
	if e.Body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	r.Header.Set(httpapi.RequestIDHeader, requestID)
	if e.Key != nil {
		r.Header.Set("Authorization", "Bearer example")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	body, _ := io.ReadAll(w.Body)
	if err := contractDoc(t).Check(e.HTTPMethod(), e.Request, w.Code, w.Header(), body); err != nil {
		t.Errorf("the answer to %s breaks the document: %v", e.Request, err)
	}
	if len(body) == 0 {
		body = []byte("null") // an answer without a body (204), as its example states it
	}
	return w.Code, body
}

// readDoc reads and parses api/openapi.json once: every answer is checked
// against it, and the document does not change during the run.
var readDoc = sync.OnceValues(func() (*oascheck.Document, error) {
	raw, err := os.ReadFile(filepath.Join(root, "api", "openapi.json"))
	if err != nil {
		return nil, err
	}
	return oascheck.Load(raw)
})

func contractDoc(t *testing.T) *oascheck.Document {
	t.Helper()
	d, err := readDoc()
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func equalJSON(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	return reflect.DeepEqual(x, y)
}

// TestExamplesRunAgainstFixtures: every example's request is answered with
// its documented status and exactly its documented body, and every operation
// of the document has an example that was run (DX-003). Each example is a
// test of its own, so the bound on one test (TST-012) judges one request,
// not the whole set; they run one after the other, as the refresh examples
// record into one shared store and fake refresher.
func TestExamplesRunAgainstFixtures(t *testing.T) {
	req.Covers(t, "DX-003", "TEST-003")
	examples, err := api.ReadExamples(os.DirFS(filepath.Join(root, "api")))
	if err != nil {
		t.Fatal(err)
	}
	cfg, st := load(t)
	ran := 0
	for _, id := range slices.Sorted(maps.Keys(examples)) {
		ran++
		t.Run(id, func(t *testing.T) { runExample(t, cfg, st, id, examples[id]) })
	}
	if ran == 0 {
		t.Fatal("no example was run")
	}
	var ops []string
	for _, op := range contractDoc(t).Operations() {
		ops = append(ops, op.ID)
		if _, ok := examples[op.ID]; !ok {
			t.Errorf("operation %s has no example in api/examples", op.ID)
		}
	}
	t.Logf("ran %d example(s) against fixture set %s/%d for %d operation(s): %s", ran, profile, seed, len(ops), strings.Join(ops, ", "))
}

// runExample asks example id's request and compares the answer with it, or,
// under -examples.record, rewrites the example from the answer.
func runExample(t *testing.T, cfg *config.Config, st *store.Store, id string, e api.Example) {
	status, body := ask(t, cfg, st, e)
	if *record {
		var pretty bytes.Buffer
		_ = json.Indent(&pretty, body, "", "  ")
		e.Status, e.Response = status, pretty.Bytes()
		out, err := e.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "api", "examples", id+".json"), out, 0o600); err != nil {
			t.Fatal(err)
		}
		t.Logf("recorded %s: %s answered %d", id, e.Request, status)
		return
	}
	if status != e.Status {
		t.Errorf("%s: %s answered %d, the example documents %d", id, e.Request, status, e.Status)
	}
	if !equalJSON(body, e.Response) {
		t.Errorf("%s: the answer to %s drifted from api/examples/%s.json; re-record (docs/examples.md):\n%s", id, e.Request, id, body)
	}
}

// TestADriftedExampleFails: an example whose body differs from the service's
// answer by one value is caught, so the comparison above can say no.
func TestADriftedExampleFails(t *testing.T) {
	req.Covers(t, "DX-003")
	examples, err := api.ReadExamples(os.DirFS(filepath.Join(root, "api")))
	if err != nil {
		t.Fatal(err)
	}
	e, ok := examples["getMeta"]
	if !ok {
		t.Fatal("no getMeta example")
	}
	cfg, st := load(t)
	_, body := ask(t, cfg, st, e)
	if !equalJSON(body, e.Response) {
		t.Fatalf("the committed getMeta example already differs: %s", body)
	}
	if equalJSON(body, []byte(`{"status":"degraded"}`)) || equalJSON(body, []byte(`not json`)) {
		t.Fatal("a changed body compared equal")
	}
}
