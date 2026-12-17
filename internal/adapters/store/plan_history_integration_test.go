//go:build integration

package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
)

// TestADriftedOpaqueStatementIsPreparedAfreshAndSettlesGeneric (#338): on
// Postgres, a connection's statement read wholly opaque that was planned
// custom after its first five is deallocated, a statement with a bare
// parameter is kept, and the renewed statement settles on its generic plan
// under plan_cache_mode auto.
func TestADriftedOpaqueStatementIsPreparedAfreshAndSettlesGeneric(t *testing.T) {
	ctx := bounded(t)
	c, err := pgx.Connect(ctx, db.ReaderURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(context.WithoutCancel(ctx)) }()
	// api_kreis_names reads its parameters opaque, api_place_candidates
	// bare; each is planned custom here, as a drifted statement is.
	opaque, bare := "select (select $1::int)::int", "select $1::int"
	exec := func(name string, n int) {
		t.Helper()
		for i := range n {
			if _, err := c.Exec(ctx, name, i); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := c.Exec(ctx, "set plan_cache_mode = force_custom_plan"); err != nil {
		t.Fatal(err)
	}
	for name, sql := range map[string]string{"api_kreis_names": opaque, "api_place_candidates": bare} {
		if _, err := c.Prepare(ctx, name, sql); err != nil {
			t.Fatal(err)
		}
		exec(name, 7)
	}
	tx, err := c.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := store.RenewPlans(ctx, tx, time.Minute); n != 1 || err != nil {
		t.Fatalf("renewed %d %v, want 1", n, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	rows, _ := c.Query(ctx, "select name from pg_prepared_statements", pgx.QueryExecModeSimpleProtocol)
	left, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || slices.Contains(left, "api_kreis_names") || !slices.Contains(left, "api_place_candidates") || !slices.Contains(left, "api_plan_drifted") {
		t.Fatalf("left %v %v", left, err)
	}
	if _, err := c.Exec(ctx, "set plan_cache_mode = auto"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Prepare(ctx, "api_kreis_names", opaque); err != nil {
		t.Fatal(err)
	}
	exec("api_kreis_names", 10)
	var generic, custom int64
	if err := c.QueryRow(ctx, "select generic_plans, custom_plans from pg_prepared_statements where name = 'api_kreis_names'", pgx.QueryExecModeSimpleProtocol).Scan(&generic, &custom); err != nil || generic == 0 || custom > 5 {
		t.Errorf("renewed: %d generic, %d custom, %v; want generic after at most five custom", generic, custom, err)
	}
}
