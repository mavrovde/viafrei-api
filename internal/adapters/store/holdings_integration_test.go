//go:build integration

package store_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// holdingsMigration is the text viafrei-database 0.9.0 adds for #169
// (migration 0363), run here on a private copy; the datasets' reads and
// families are the database's own and stand in empty here.
const holdingsMigration = `create table control.family_holdings_datasets (
  dataset text primary key, reads regclass[] not null, families text not null);
insert into control.family_holdings_datasets (dataset, reads, families)
  select d, '{}'::regclass[], '' from unnest(array['alerts', 'events', 'fuel', 'lorry', 'sharing', 'speed_cameras', 'warnings', 'zones']) d;
create table control.family_holdings (
  dataset text not null references control.family_holdings_datasets on delete cascade,
  source_ref text not null, ruled text, checked_at timestamptz not null,
  primary key (dataset, source_ref));
grant select on control.family_holdings to api_reader`

// TestTheHoldingsCreditAsTheRowsDo (#169): without control.family_holdings
// the credits are read from each dataset's rows; once viafrei-database
// keeps the holdings they are read from them instead, taken without a
// restart, row for row the same, in a fraction of the time, and a family
// the holdings no longer name is no longer credited.
func TestTheHoldingsCreditAsTheRowsDo(t *testing.T) {
	st, pdb := private(t)
	st.WithReferenceVersions(0) // the schema read again on every read
	fromRows, err := store.FeedingRows(bounded(t), st)
	if err != nil {
		t.Fatal(err)
	}
	if len(fromRows) == 0 || store.HoldingsKept(st) {
		t.Fatalf("before the holdings: %d families, kept %v", len(fromRows), store.HoldingsKept(st))
	}
	ctx := bounded(t)
	conn, err := pdb.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	if _, err := conn.Exec(ctx, holdingsMigration); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, store.HoldingsFill()); err != nil {
		t.Fatal(err)
	}
	fromHoldings, err := store.FeedingRows(bounded(t), st)
	if err != nil {
		t.Fatal(err)
	}
	if !store.HoldingsKept(st) {
		t.Fatal("the holdings not taken")
	}
	if !slices.Equal(fromRows, fromHoldings) {
		t.Errorf("from the rows %v, from the holdings %v", fromRows, fromHoldings)
	}
	// AC1: the holdings' read, timed by the database.
	rowsSQL, holdingsSQL := store.FeedingTexts()
	ms := func(sql string) float64 {
		t.Helper()
		var plan []map[string]any
		if err := conn.QueryRow(ctx, "explain (analyze, format json) "+sql).Scan(&plan); err != nil {
			t.Fatal(err)
		}
		v, _ := plan[0]["Execution Time"].(float64)
		return v
	}
	rowsMs, holdingsMs := ms(rowsSQL), ms(holdingsSQL)
	t.Logf("the families' read: from the rows %.2f ms, from the holdings %.2f ms", rowsMs, holdingsMs)
	if holdingsMs >= 10 {
		t.Errorf("the holdings' read took %.2f ms, want < 10", holdingsMs)
	}
	// A family the holdings no longer name is not credited.
	ds, fam, _ := strings.Cut(fromHoldings[0], "/")
	if _, err := conn.Exec(ctx, `delete from control.family_holdings where dataset = $1 and source_ref = $2`, ds, fam); err != nil {
		t.Fatal(err)
	}
	got, err := st.Feeding(bounded(t), provenance.Dataset(ds), []string{fam})
	if err != nil || len(got) != 0 {
		t.Errorf("%s after its holding went: %v %v", fromHoldings[0], got, err)
	}
}
