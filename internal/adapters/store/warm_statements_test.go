package store_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// A new connection prepares the place page's statements unless
// db.warm_statements names others; a name that is no statement refuses the
// pool, and so boot.
func TestTheWarmStatementsAreStatementsOfTheService(t *testing.T) {
	req.Covers(t, "CFG-003", "FR-PLACE-009")
	hot := store.PlacePageStatements()
	if !slices.Contains(hot, "api_provenance_all") || !slices.Contains(hot, "api_provenance") {
		t.Fatalf("%v", hot)
	}
	for env, bad := range map[string]bool{"": false, "VFAPI_DB_WARM_STATEMENTS=api_provenance,api_zones_at": false, "VFAPI_DB_WARM_STATEMENTS=api_provenance,nope": true} {
		environ := []string{"VFAPI_DB_URL=postgres://reader:pw@db.invalid:6000/x"}
		if env != "" {
			environ = append(environ, env)
		}
		cfg, err := config.Load(config.Options{Environ: environ})
		if err != nil {
			t.Fatal(err)
		}
		pc, err := store.PoolConfig(cfg)
		if bad != (err != nil) || bad && !strings.Contains(err.Error(), `"nope" is not a statement`) || !bad && pc.AfterConnect == nil {
			t.Errorf("%q: %v", env, err)
		}
	}
}

// A start warm-up that cannot open a connection says so, and the instance
// is made ready all the same by its caller.
func TestAStartWarmUpWithoutStorageEndsWithItsError(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	cfg, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_URL=postgres://reader:pw@127.0.0.1:1/x", "VFAPI_DB_CONNECT_TIMEOUT=100ms",
		"VFAPI_DB_WARM_CONNECTIONS=2"}})
	if err != nil {
		t.Fatal(err)
	}
	pc, err := store.PoolConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), pc)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	start := time.Now()
	w, err := store.New(pool, cfg).WarmPool(context.Background())
	if err == nil || w.Conns != 0 || w.Stmts != len(store.PlacePageStatements()) || time.Since(start) > 2*time.Second {
		t.Fatalf("%+v %v after %s", w, err, time.Since(start))
	}
}

// The place page's stops card reads the bike sharing around (listStopBoards
// with include=sharing), so a new connection prepares the sharing reads
// with the page's other statements.
func TestTheWarmStatementsHoldThePlacePagesSharingReads(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	hot := store.PlacePageStatements()
	for _, name := range []string{"api_sharing_stations_near", "api_sharing_vehicles_near", "api_sharing_nearest"} {
		if !slices.Contains(hot, name) {
			t.Errorf("a new connection does not prepare %s", name)
		}
	}
	if !slices.IsSorted(hot) || len(slices.Compact(slices.Clone(hot))) != len(hot) {
		t.Errorf("the place page's statements are not sorted once each: %v", hot)
	}
}
