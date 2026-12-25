package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/app/opsstats"
)

// The reads of the per-statement plan statistics (issue 340).
//
// stmtCounters reads the statement statistics of the service's own role in
// this database, top-level executions only, for the query identifiers of its
// named statements. The function, not the view, and without the query text:
// the text file is not read.
var stmtCounters = named("api_ops_statement_counters", `
select s.queryid, s.calls, s.plans, s.total_plan_time, s.total_exec_time, s.rows,
       s.shared_blks_read, s.temp_blks_read, s.temp_blks_written
  from public.pg_stat_statements(false) s
 where s.userid = (select r.oid from pg_catalog.pg_roles r where r.rolname = current_user)
   and s.dbid = (select d.oid from pg_catalog.pg_database d where d.datname = current_database())
   and s.toplevel
   and s.queryid = any($1::int8[])`, "int8[]")

// relationSizes reads the size on disk of each named relation and the
// planner's estimate of its rows (pg_class.reltuples; null for -1, a
// relation never analysed); a name that resolves to none answers no row.
// pg_class is asked once per name, by its oid index, in a scalar subquery.
// The names are unnested from array(select ...), whose length no plan can
// read: a custom plan read the length of the asked array, a generic one
// assumes ten names, so with pg_class asked per name the generic plan was
// dearer than the custom one for fewer names and the plan cache never
// settled on it. Both plans now cost the same rows.
var relationSizes = named("api_ops_relation_sizes", `
select r.rel, pg_catalog.pg_table_size(pg_catalog.to_regclass(r.rel)),
       (select case when c.reltuples >= 0 then c.reltuples::int8 end
          from pg_catalog.pg_class c
         where c.oid = pg_catalog.to_regclass(r.rel))
  from unnest(array(select pg_catalog.unnest($1::text[]))) r(rel)
 where pg_catalog.to_regclass(r.rel) is not null`, "text[]")

// Statements is every named statement the store runs on this database,
// ordered by name: of a twin a newer viafrei-database release serves and the
// statement it stands for (schemaFacts), the one the schema's fact picks, so
// a twin over an object the database lacks is not explained.
func (s *Store) Statements(ctx context.Context) ([]opsstats.Statement, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]opsstats.Statement, error) {
		if err := s.readFacts(ctx, tx); err != nil {
			return nil, err
		}
		return servedStatements(namedList(), map[string]bool{
			twinSuffixes[0]: s.facts.folded.Load(), twinSuffixes[1]: s.facts.bigrams.Load(), twinSuffixes[2]: s.facts.holdings.Load(),
		}), nil
	})
}

// NamedStatement is a named statement as the plan check's list knows it: its
// text, its parameters' types and, for a twin, the statement it stands for.
type NamedStatement struct {
	Name, SQL, TwinOf string
	Types             []string
}

// twinSuffixes end the names of the twins, one for each fact of the schema.
var twinSuffixes = []string{"_folded", "_bigrams", "_holdings"}

// NamedStatements is every named statement of this build, ordered by name.
func NamedStatements() []NamedStatement {
	list := namedList()
	names := map[string]bool{}
	for _, st := range list {
		names[st.Name] = true
	}
	out := make([]NamedStatement, 0, len(list))
	for _, st := range list {
		n := NamedStatement{Name: st.Name, SQL: st.SQL, Types: st.Types}
		for _, suffix := range twinSuffixes {
			if of, ok := strings.CutSuffix(st.Name, suffix); ok && names[of] {
				n.TwinOf = of
			}
		}
		out = append(out, n)
	}
	return out
}

// servedStatements are the statements of list a schema whose facts are
// twins (by the suffix of a twin's name) runs: a twin when its fact holds,
// the statement it stands for when it does not.
func servedStatements(list []stmt, twins map[string]bool) []opsstats.Statement {
	names := map[string]bool{}
	for _, st := range list {
		names[st.Name] = true
	}
	out := []opsstats.Statement{}
next:
	for _, st := range list {
		for suffix, holds := range twins {
			if (strings.HasSuffix(st.Name, suffix) && !holds) || (names[st.Name+suffix] && holds) {
				continue next
			}
		}
		out = append(out, opsstats.Statement{Name: st.Name, SQL: st.SQL})
	}
	return out
}

// planNode is a node of EXPLAIN's JSON form.
type planNode struct {
	Type     string     `json:"Node Type"`
	Relation string     `json:"Relation Name"`
	Schema   string     `json:"Schema"`
	Plans    []planNode `json:"Plans"`
}

// explained is EXPLAIN's JSON answer: one element.
type explained []struct {
	Plan    planNode `json:"Plan"`
	QueryID int64    `json:"Query Identifier"`
}

// flatten lists n and its children in the plan's order.
func flatten(n planNode, out []opsstats.Node) []opsstats.Node {
	node := opsstats.Node{Type: n.Type}
	if n.Relation != "" {
		node.Relation = n.Schema + "." + n.Relation
	}
	out = append(out, node)
	for _, c := range n.Plans {
		out = flatten(c, out)
	}
	return out
}

// Explain answers the statement's query identifier and its generic plan:
// EXPLAIN (VERBOSE, GENERIC_PLAN) of its text, which plans it with its
// parameters unknown, as a prepared statement's generic plan is, and runs
// nothing. The identifier is the one the statement statistics hold the
// statement's executions under. It is sent as a simple query: a utility
// statement cannot be prepared.
func (s *Store) Explain(ctx context.Context, st opsstats.Statement) (opsstats.Plan, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (opsstats.Plan, error) {
		res, err := tx.Conn().PgConn().Exec(ctx, "explain (verbose, generic_plan, format json) "+st.SQL).ReadAll()
		if err != nil {
			return opsstats.Plan{}, fmt.Errorf("store: explain %s: %w", st.Name, err)
		}
		var e explained
		if len(res) != 1 || len(res[0].Rows) != 1 || json.Unmarshal(res[0].Rows[0][0], &e) != nil || len(e) != 1 || e[0].QueryID == 0 {
			return opsstats.Plan{}, fmt.Errorf("store: explain %s: no plan with a query identifier", st.Name)
		}
		return opsstats.Plan{QueryID: e[0].QueryID, Nodes: flatten(e[0].Plan, nil)}, nil
	})
}

// Counters answers the statement statistics of ids for the service's role.
func (s *Store) Counters(ctx context.Context, ids []int64) (map[int64]opsstats.Counters, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[int64]opsstats.Counters, error) {
		rows, _ := run(ctx, tx, stmtCounters, ids)
		out := map[int64]opsstats.Counters{}
		var id int64
		var c opsstats.Counters
		_, err := pgx.ForEachRow(rows, []any{&id, &c.Calls, &c.Plans, &c.PlanMs, &c.ExecMs, &c.Rows, &c.SharedBlocksRead, &c.TempBlocksRead, &c.TempBlocksWritten}, func() error {
			out[id] = c
			return nil
		})
		return out, err
	})
}

// RelationSizes answers the size of each relation named.
func (s *Store) RelationSizes(ctx context.Context, relations []string) (map[string]opsstats.Size, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[string]opsstats.Size, error) {
		rows, _ := run(ctx, tx, relationSizes, relations)
		out := map[string]opsstats.Size{}
		var rel string
		var sz opsstats.Size
		_, err := pgx.ForEachRow(rows, []any{&rel, &sz.Bytes, &sz.Rows}, func() error {
			out[rel] = sz
			sz.Rows = nil
			return nil
		})
		return out, err
	})
}
