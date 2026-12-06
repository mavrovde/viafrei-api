//go:build integration

package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/app/opsstats"
)

// explainRecorder is the store as the keeper reads it, keeping each plan
// the keeper's explain answered, so the test checks the keeper's own plans
// and never explains a statement a second time.
type explainRecorder struct {
	opsstats.Reader
	plans map[string]opsstats.Plan
}

func (r *explainRecorder) Explain(ctx context.Context, s opsstats.Statement) (opsstats.Plan, error) {
	p, err := r.Reader.Explain(ctx, s)
	if err == nil {
		r.plans[s.Name] = p
	}
	return p, err
}

// TestTheStatementStatisticsAreTheDatabases (#340): every named statement
// explains to a query identifier and a generic plan (AC1); the identifier of
// the explain is the one the database keeps the prepared statement's
// executions under, and the counters the store reads are the database's own
// for the reader's role, top level (AC2); the sizes are the relations'.
func TestTheStatementStatisticsAreTheDatabases(t *testing.T) {
	// The pinned release keeps the holdings (0363) and grants the reader the
	// statement statistics (0369), so every statement explains.
	st, pdb := private(t)
	// Each read is bounded on its own, as the store bounds it; the test's
	// bound covers the explain of every statement, once.
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	ctx = store.WithTest(ctx, t)
	rec := &explainRecorder{Reader: st, plans: map[string]opsstats.Plan{}}
	k := opsstats.New(opsstats.Settings{SampleInterval: 1, PlanRefresh: 1, MaxWindow: 1 << 40}, rec, nil, nil)
	if err := k.ExplainAll(ctx); err != nil {
		t.Fatal(err)
	}
	stmts, err := st.Statements(ctx)
	if err != nil {
		t.Fatal(err)
	}
	plans := rec.plans
	conn, err := pgx.Connect(ctx, pdb.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	// The checks are subtests over the one setup and the one explain, so
	// each one's time is its own.
	t.Run("explained", func(t *testing.T) {
		// Of each twin, the one this schema serves: the pinned release
		// carries the holdings (0363) and the stops' stored fold (0359).
		served := map[string]bool{}
		for _, s := range stmts {
			served[s.Name] = true
		}
		if !served["api_feeding_holdings"] || served["api_feeding"] || !served["api_lookup_eva_folded"] || served["api_lookup_eva"] {
			t.Fatalf("the twins served: holdings %v, feeding %v, eva folded %v, eva %v", served["api_feeding_holdings"], served["api_feeding"], served["api_lookup_eva_folded"], served["api_lookup_eva"])
		}
		// A statement that does not parse, and one that is two.
		if _, err := st.Explain(ctx, opsstats.Statement{Name: "broken", SQL: "select from nowhere_at_all"}); err == nil {
			t.Fatal("a broken statement explained")
		}
		if _, err := st.Explain(ctx, opsstats.Statement{Name: "two", SQL: "select 1; select 2"}); err == nil {
			t.Fatal("two statements explained as one")
		}
		// Every statement's plan, as the keeper's one explain answered it.
		for _, s := range stmts {
			if p, ok := plans[s.Name]; !ok || p.QueryID == 0 || len(p.Nodes) == 0 {
				t.Fatalf("%s: %+v explained %v", s.Name, p, ok)
			}
		}
		if len(plans) < 100 {
			t.Fatalf("%d named statements explained", len(plans))
		}
	})
	id := plans["api_ops_statement_counters"].QueryID
	var after map[int64]opsstats.Counters
	t.Run("counters", func(t *testing.T) {
		// The counters' own statement, run three times as the store runs every
		// named statement (prepared on its connection): its identifier is the
		// explain's, and its calls grew by the three runs.
		before, err := st.Counters(ctx, []int64{id})
		if err != nil {
			t.Fatal(err)
		}
		for range 3 {
			if _, err := st.Counters(ctx, []int64{id}); err != nil {
				t.Fatal(err)
			}
		}
		got, err := st.Counters(ctx, []int64{id, 0})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := got[0]; ok || len(got) != 1 {
			t.Fatalf("an identifier no statement has answered: %v", got)
		}
		if n := got[id].Calls - before[id].Calls; n != 4 {
			t.Fatalf("the counters' calls grew by %d over 4 runs (before %+v, after %+v)", n, before[id], got[id])
		}
		after = got
	})
	t.Run("owner row", func(t *testing.T) {
		if after == nil {
			t.Fatal("no counters read: the counters subtest failed")
		}
		// The database's own row, read by its owner: the same counters, under
		// the reader's role and the explain's identifier, of this database
		// (the statistics are the cluster's: another test's database runs
		// the same statement under its own row).
		var calls, plansN int64
		if err := conn.QueryRow(ctx, `select s.calls, s.plans from public.pg_stat_statements(false) s
 where s.userid = 'api_reader'::regrole and s.toplevel and s.queryid = $1
   and s.dbid = (select d.oid from pg_catalog.pg_database d where d.datname = current_database())`, id).Scan(&calls, &plansN); err != nil {
			t.Fatal(err)
		}
		// The owner's read follows the store's last one, which it counted too.
		if calls != after[id].Calls+1 {
			t.Fatalf("the database counts %d calls, the store read %d before its last run", calls, after[id].Calls)
		}
		t.Logf("api_ops_statement_counters: %d calls, %d plans", calls, plansN)
	})
	t.Run("sizes", func(t *testing.T) {
		// The sizes of the relations: a real one, a catalogue, none; the rows
		// are the planner's estimate, none before a relation is analysed.
		if _, err := conn.Exec(ctx, `create table public.ops_sizes_probe as select g from generate_series(1, 3) g`); err != nil {
			t.Fatal(err)
		}
		sizesOf := func() (map[string]opsstats.Size, float32) {
			t.Helper()
			sizes, err := st.RelationSizes(ctx, []string{"public.stops", "pg_catalog.pg_class", "public.ops_sizes_probe", "public.none"})
			if err != nil {
				t.Fatal(err)
			}
			var stops int64
			var tuples float32
			if err := conn.QueryRow(ctx, `select pg_table_size('public.stops'), (select reltuples from pg_class where oid = 'public.ops_sizes_probe'::regclass)`).Scan(&stops, &tuples); err != nil {
				t.Fatal(err)
			}
			if len(sizes) != 3 || sizes["public.stops"].Bytes != stops || sizes["pg_catalog.pg_class"].Bytes <= 0 || sizes["pg_catalog.pg_class"].Rows == nil {
				t.Fatalf("sizes %v, stops %d", sizes, stops)
			}
			return sizes, tuples
		}
		if sizes, tuples := sizesOf(); tuples != -1 || sizes["public.ops_sizes_probe"].Rows != nil {
			t.Fatalf("a relation never analysed: %v rows, reltuples %v", sizes["public.ops_sizes_probe"].Rows, tuples)
		}
		if _, err := conn.Exec(ctx, `analyse public.ops_sizes_probe`); err != nil {
			t.Fatal(err)
		}
		if sizes, tuples := sizesOf(); tuples != 3 || sizes["public.ops_sizes_probe"].Rows == nil || *sizes["public.ops_sizes_probe"].Rows != 3 {
			t.Fatalf("an analysed relation: %v rows, reltuples %v", sizes["public.ops_sizes_probe"].Rows, tuples)
		}
	})
	t.Run("window", func(t *testing.T) {
		// Two samples make a window of every statement, the counters' own held.
		for range 2 {
			if err := k.Sample(ctx); err != nil {
				t.Fatal(err)
			}
		}
		rep, err := k.Window(1 << 40)
		if err != nil {
			t.Fatal(err)
		}
		if len(rep.Rows) != len(plans) {
			t.Fatalf("%d rows for %d statements", len(rep.Rows), len(plans))
		}
		found := false
		for _, r := range rep.Rows {
			if r.Plan == nil || r.ExplainError != "" {
				t.Errorf("%s: no plan (%s)", r.Name, r.ExplainError)
			}
			if r.Name == "api_ops_statement_counters" {
				found = true
				if !r.Held || r.Delta.Calls != 1 {
					t.Errorf("the counters' own statement over the window: %+v", r)
				}
			}
		}
		// An empty plan set gives 0 rows for 0 statements; the counters'
		// own row must be there for the window to have been read at all.
		if !found {
			t.Fatalf("no api_ops_statement_counters row among %d", len(rep.Rows))
		}
	})
}
