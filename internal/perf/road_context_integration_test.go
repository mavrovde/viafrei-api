//go:build integration

package perf_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/dbcontract"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/fixtures"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/pgtest"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// crowdedBudget bounds one read of the road context at the most crowded
// place.
const crowdedBudget = 500 * time.Millisecond

// TestTheRoadContextOfACrowdedPlaceIsReadInTime: with every kind that has a
// rule and ten that have none, asked 10 km around, and 5,000 wide rows of
// each there (fixtures.CrowdedContext), the read of the surroundings is
// within its budget (-perf.assert; else it is reported). The rows are in a
// database of their own, away from the other measurements; how the read is
// planned is asserted beside the statement, in the store.
func TestTheRoadContextOfACrowdedPlaceIsReadInTime(t *testing.T) {
	req.Covers(t, "NFR-PERF-001", "FR-ROAD-002")
	q := roads.ContextQuery{At: geo.Point{Lat: 53.55, Lon: 9.99}, Now: time.Now(), Limit: 5, CameraM: 5000,
		Rules: roads.ContextNearRules(roads.ContextRadii{WinterService: 1000, LoadingZone: 300, PedestrianZone: 500, TrafficSignal: 500, BorderCrossing: 25000, WorksDetour: 1500, MotorwayDetour: 1500})}
	for i := range 10 {
		q.Rules = append(q.Rules, roads.ContextNearRule{Kind: fmt.Sprintf("open_%d", i), RadiusM: 10000, Nearest: true})
	}
	kinds := make([]string, len(q.Rules))
	for i, r := range q.Rules {
		kinds[i] = r.Kind
	}
	st, sent, conn := crowded(t, kinds)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	got, err := st.RoadContext(ctx, q, []string{fixtures.CrowdSource})
	if err != nil || len(got.Rows) != q.Limit*len(q.Rules) {
		t.Fatalf("%d rows of %d kinds: %v", len(got.Rows), len(q.Rules), err)
	}
	const name = "api_road_context_near"
	read, ok := sent.seen[name]
	if !ok {
		t.Fatal("the store did not send " + name)
	}
	t.Run("timed", func(t *testing.T) {
		req.Covers(t, "NFR-PERF-001", "FR-ROAD-002")
		best := time.Hour
		// twice, as the read before warmed another connection
		for range 2 {
			var raw []byte
			if err := conn.QueryRow(ctx, "explain (analyze, timing off, format json) "+read.sql, read.args...).Scan(&raw); err != nil { //nolint:misspell // the SQL keyword
				t.Fatal(err)
			}
			var plan []struct {
				Ms float64 `json:"Execution Time"`
			}
			if err := json.Unmarshal(raw, &plan); err != nil || len(plan) != 1 || plan[0].Ms <= 0 {
				t.Fatalf("no execution time in the plan: %v", err)
			}
			best = min(best, time.Duration(plan[0].Ms*float64(time.Millisecond)))
		}
		t.Logf("%d kinds of %s rows: %v", len(kinds), fixtures.Crowd, best.Round(time.Millisecond))
		if *assert && best > crowdedBudget {
			t.Errorf("the read took %v, over %v", best, crowdedBudget)
		}
	})
}

// crowded is a store on a database of its own with fixtures.CrowdedContext
// planted for the kinds, what it sends, and a reader's connection under the
// settings every read of the store begins with.
func crowded(t *testing.T, kinds []string) (*store.Store, *capture, *pgx.Conn) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), pgtest.SetupBound)
	defer cancel()
	var seed bytes.Buffer
	if _, err := fixtures.Generate(&seed, "tiny", 1, dbcontract.ContractVersion); err != nil {
		t.Fatal(err)
	}
	own, err := pgtest.Seeded(ctx, seed.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(own.Stop)
	owner, err := own.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = owner.Close(context.WithoutCancel(ctx)) }()
	for _, s := range fixtures.CrowdedContext(kinds) {
		if _, err := owner.Exec(ctx, s); err != nil {
			t.Fatalf("%.80s: %v", s, err)
		}
	}
	cfg, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_URL=" + own.ReaderURL}, RequireSecrets: true})
	if err != nil {
		t.Fatal(err)
	}
	pc, err := store.PoolConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	sent := &capture{seen: map[string]statement{}, count: map[string]*atomic.Int64{}}
	pc.ConnConfig.Tracer = sent
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	conn, err := pgx.Connect(ctx, own.ReaderURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	if _, err := conn.Exec(ctx, strings.ReplaceAll(store.ReadSettings, "set local", "set")); err != nil {
		t.Fatal(err)
	}
	return store.New(pool, cfg), sent, conn
}
