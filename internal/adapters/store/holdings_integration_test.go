//go:build integration

package store_test

import (
	"context"
	_ "embed"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// holdingsMigration is viafrei-database's migration 0363 (testdata names
// what was cut from it), run on a private copy until viafrei-database
// 0.9.0 is pinned: the database's own family queries count the holdings,
// so the credits from them are compared with the API's rows, not with
// themselves.
//
//go:embed testdata/0363_family_holdings.sql
var holdingsMigration string

// holdingsGrant is what the reader needs of the datasets' counts beside
// the grant 0363 makes on the holdings: when each dataset was counted.
const holdingsGrant = `grant select (dataset, checked_at) on control.family_holdings_datasets to api_reader`

// TestTheHoldingsCreditAsTheRowsDo (#169): without control.family_holdings
// the credits are read from each dataset's rows; once viafrei-database
// keeps the holdings (0363, its refresh run at the migration's end) they are
// read from them instead, taken without a restart, row for row the same as
// the rows, in a fraction of the time. A dataset counted longer ago than
// db.feeding_stale_for, or never counted, answers from its rows; a missing
// grant falls back to the rows and says so.
func TestTheHoldingsCreditAsTheRowsDo(t *testing.T) {
	st, pdb := private(t)
	var logs syncBuffer
	st.WithReferenceVersions(0).WithLogger(slog.New(slog.NewTextHandler(&logs, nil)))
	st.WithFeedingSnapshot(0, time.Hour) // read every time; holdings answer for an hour
	read := func() []string {
		t.Helper()
		got, err := store.FeedingRows(bounded(t), st)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	fromRows := read()
	if len(fromRows) == 0 || store.HoldingsKept(st) {
		t.Fatalf("before the holdings: %d families, kept %v", len(fromRows), store.HoldingsKept(st))
	}
	ctx := bounded(t)
	conn, err := pdb.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%.60s: %v", sql, err)
		}
	}
	exec(holdingsMigration)
	// Without the grant on when each dataset was counted, the holdings are
	// not taken, and the log says why.
	if got := read(); store.HoldingsKept(st) || !slices.Equal(got, fromRows) {
		t.Fatalf("without the counts' grant: kept %v, %v", store.HoldingsKept(st), got)
	}
	if l := logs.String(); !strings.Contains(l, "holdings_granted=true checked_at_readable=false") {
		t.Errorf("the missing grant not logged:\n%s", l)
	}
	exec(holdingsGrant)
	fromHoldings := read()
	if !store.HoldingsKept(st) {
		t.Fatal("the holdings not taken")
	}
	if !slices.Equal(fromRows, fromHoldings) {
		t.Errorf("from the rows %v, from the holdings %v", fromRows, fromHoldings)
	}
	// AC1: the holdings' read, timed by the database, every dataset fresh.
	rowsSQL, holdingsSQL := store.FeedingTexts()
	ms := func(sql string, args ...any) float64 {
		t.Helper()
		var plan []map[string]any
		if err := conn.QueryRow(ctx, "explain (analyze, format json) "+sql, args...).Scan(&plan); err != nil {
			t.Fatal(err)
		}
		v, _ := plan[0]["Execution Time"].(float64)
		return v
	}
	rowsMs, holdingsMs := ms(rowsSQL), ms(holdingsSQL, time.Now().Add(-time.Hour))
	t.Logf("the families' read: from the rows %.2f ms, from the holdings %.2f ms", rowsMs, holdingsMs)
	if holdingsMs >= 10 {
		t.Errorf("the holdings' read took %.2f ms, want < 10", holdingsMs)
	}
	// A fresh dataset answers from its holdings: a family they no longer
	// name is not credited.
	ds, fam, _ := strings.Cut(fromHoldings[0], "/")
	exec(`delete from control.family_holdings where dataset = $1 and source_ref = $2`, ds, fam)
	if got, err := st.Feeding(bounded(t), provenance.Dataset(ds), []string{fam}); err != nil || len(got) != 0 {
		t.Errorf("%s after its holding went: %v %v", fromHoldings[0], got, err)
	}
	// A dataset counted longer ago than db.feeding_stale_for answers from
	// its rows, holdings or none.
	exec(`update control.family_holdings_datasets set checked_at = now() - interval '2 hours' where dataset = $1`, ds)
	if got := read(); !slices.Equal(got, fromRows) {
		t.Errorf("%s stale: %v, want the rows %v", ds, got, fromRows)
	}
	// A dataset never counted answers from its rows.
	exec(`update control.family_holdings_datasets set checked_at = null where dataset = $1`, ds)
	exec(`delete from control.family_holdings_datasets where dataset = 'zones'`)
	if got := read(); !slices.Equal(got, fromRows) {
		t.Errorf("uncounted: %v, want the rows %v", got, fromRows)
	}
	// The holdings' grant revoked: the rows answer, and the log says so.
	exec(`revoke select on control.family_holdings from api_reader`)
	if got := read(); store.HoldingsKept(st) || !slices.Equal(got, fromRows) {
		t.Errorf("revoked: kept %v, %v", store.HoldingsKept(st), got)
	}
	if l := logs.String(); !strings.Contains(l, "holdings_granted=false") {
		t.Errorf("the revoked grant not logged:\n%s", l)
	}
}
