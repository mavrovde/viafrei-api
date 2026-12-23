//go:build integration

package store_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// The road's switched strategies and plans (api_road_status_strategies)
// read their parameters opaquely since #338: as sent they answer the rows
// the statement as written answers, in order, over the plans seed and a
// spread of roads, sources and instants; and run as the named statement,
// past the plan cache's five custom plans onto the plan it keeps, the same
// rows every run.
func TestTheOpaqueStrategiesAnswerAsWritten(t *testing.T) {
	_, pdb := private(t, plansSeed...)
	ctx := bounded(t)
	conn, err := pgx.Connect(ctx, pdb.ReaderURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	var sent, written string
	for _, n := range store.NamedReads() {
		if n.Name == "api_road_status_strategies" {
			sent = n.SQL
		}
	}
	for _, r := range store.OpaqueReads() {
		if r.Sent == sent {
			written = r.SQL
		}
	}
	if sent == "" || written == "" || written == sent {
		t.Fatalf("api_road_status_strategies is not read opaquely (sent %d bytes, written %d)", len(sent), len(written))
	}
	rowsOf := func(sql string, args []any) []string {
		t.Helper()
		rows, _ := conn.Query(ctx, sql, args...)
		out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (string, error) {
			v, err := r.Values()
			return store.RowText(v), err
		})
		if err != nil {
			t.Fatalf("%v (%v)", err, args)
		}
		return out
	}
	if _, err := conn.Prepare(ctx, "api_road_status_strategies", sent); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	days := time.Duration(roads.StrategyPlanDays) * 24 * time.Hour
	all := []string{"routing_bab", "routing_bayern", "roadworks_akd"}
	answered := 0
	for _, fams := range [][]string{all, {"routing_bab"}, {"roadworks_akd"}, {}} {
		for _, road := range [][]string{{"A101"}, {"A99"}, {"A99", "A101"}} {
			for _, at := range []time.Time{now, now.Add(30 * time.Hour), now.Add(-2 * time.Hour)} {
				for _, most := range []int{roads.StrategyPlanMax, 1} {
					args := []any{fams, road, at, at.Add(days), most, roads.StrategyFamilies()}
					want := rowsOf(written, args)
					answered += len(want)
					if got := rowsOf(sent, args); !reflect.DeepEqual(got, want) {
						t.Errorf("%v: sent %v, written %v", args, got, want)
					}
					// Six runs of the named statement: five custom plans,
					// then the plan the cache settles on.
					for range 6 {
						if got := rowsOf("api_road_status_strategies", args); !reflect.DeepEqual(got, want) {
							t.Fatalf("%v: named %v, written %v", args, got, want)
						}
					}
				}
			}
		}
	}
	if answered == 0 {
		t.Error("no case answered a row: the parity proves nothing")
	}
}

// The checks of a road's plan sources (api_road_status_plan_checks) read
// their families opaquely: with the few a request asks for, the plan cache
// left to choose settles on the generic plan, and the statement answers the
// rows the statement as written answers.
func TestThePlanChecksKeepTheirPlan(t *testing.T) {
	ctx := bounded(t)
	conn, err := pgx.Connect(ctx, db.ReaderURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	const name = "api_road_status_plan_checks"
	var sent string
	for _, n := range store.NamedReads() {
		if n.Name == name {
			sent = n.SQL
		}
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var all []string
	if err := tx.QueryRow(ctx, "select array_agg(source_ref order by source_ref) from public.contract_sources").Scan(&all); err != nil || len(all) < 3 {
		t.Fatalf("%d sources: %v", len(all), err)
	}
	if _, err := tx.Conn().Prepare(ctx, name, sent); err != nil {
		t.Fatal(err)
	}
	if err := settlesGeneric(ctx, tx, name, []any{all[:3]}); err != nil {
		t.Error(err)
	}
	answered := 0
	for _, fams := range [][]string{all, all[:3], all[1:2], {all[0], all[0], "nope"}, {}} {
		want := collect(t, ctx, tx, store.LegacyRead(name), []any{fams})
		answered += len(want)
		if got := collect(t, ctx, tx, name, []any{fams}); !reflect.DeepEqual(got, want) {
			t.Errorf("%v: %q, as written %q", fams, got, want)
		}
	}
	if answered == 0 {
		t.Error("no case answered a row: the parity proves nothing")
	}
}
