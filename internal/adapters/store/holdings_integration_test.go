//go:build integration

package store_test

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// TestTheHoldingsCreditAsTheRowsDo (#169): where the reader cannot read
// control.family_holdings the credits are read from each dataset's rows;
// where it can (viafrei-database 0363, which the pinned release runs) they
// are read from the holdings instead, taken without a restart, row for row
// the same as the rows, in a fraction of the time. The database's own family
// queries count the holdings, so the credits from them are compared with the
// API's rows, not with themselves. A dataset counted longer ago than
// db.feeding_stale_for, or never counted, answers from its rows; a missing
// grant or table falls back to the rows and says so.
func TestTheHoldingsCreditAsTheRowsDo(t *testing.T) {
	st, pdb := private(t)
	var logs syncBuffer
	st.WithRegisterSnapshot(0, 0).WithReferenceVersions(0).WithLogger(slog.New(slog.NewTextHandler(&logs, nil)))
	st.WithFeedingSnapshot(0, time.Hour) // read every time; holdings answer for an hour
	read := func() []string {
		t.Helper()
		got, err := store.FeedingRows(bounded(t), st)
		if err != nil {
			t.Fatal(err)
		}
		return got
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
	// The holdings are counted over the seed's rows (baseseed, as a loader
	// counts them after it writes); the reader's grant on them taken away,
	// the first read answers from the rows and says why.
	exec(`revoke select on control.family_holdings from api_reader`)
	fromRows := read()
	if len(fromRows) == 0 || store.HoldingsKept(st) {
		t.Fatalf("without the holdings' grant: %d families, kept %v", len(fromRows), store.HoldingsKept(st))
	}
	if l := logs.String(); !strings.Contains(l, "holdings_granted=false") {
		t.Errorf("the missing holdings' grant not logged:\n%s", l)
	}
	exec(`grant select on control.family_holdings to api_reader`)
	// Without the grant on when each dataset was counted (0363 makes it,
	// revoked here), the holdings are not taken, and the log says why.
	exec(`revoke select (dataset, checked_at) on control.family_holdings_datasets from api_reader`)
	if got := read(); store.HoldingsKept(st) || !slices.Equal(got, fromRows) {
		t.Fatalf("without the counts' grant: kept %v, %v", store.HoldingsKept(st), got)
	}
	if l := logs.String(); !strings.Contains(l, "holdings_granted=true checked_at_readable=false") {
		t.Errorf("the missing grant not logged:\n%s", l)
	}
	exec(`grant select (dataset, checked_at) on control.family_holdings_datasets to api_reader`)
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
		if err := conn.QueryRow(ctx, "explain (analyze, format json) "+sql, args...).Scan(&plan); err != nil { //nolint:misspell // the SQL keyword
			t.Fatal(err)
		}
		v, _ := plan[0]["Execution Time"].(float64)
		return v
	}
	rowsMs, holdingsMs := ms(rowsSQL, "{}"), ms(holdingsSQL, time.Now().Add(-time.Hour), "{}")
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
	// The holdings gone, as before 0363: the rows answer.
	exec(`drop table control.family_holdings`)
	if got := read(); store.HoldingsKept(st) || !slices.Equal(got, fromRows) {
		t.Errorf("without the holdings' table: kept %v, %v", store.HoldingsKept(st), got)
	}
}
