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
					args := []any{fams, road, at, at.Add(days), most, roads.StrategyFamilies}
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
