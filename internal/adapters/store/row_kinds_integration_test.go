//go:build integration

package store_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
)

const (
	manyRowsOfAKind = 4000
	manySources     = 300
)

// fillTable plants manyRowsOfAKind rows of two sources in the table, whatever
// its columns: the keys and the source are filled by their type, every other
// column is left empty, and the table's checks are dropped.
func fillTable(t *testing.T, ctx context.Context, conn *pgx.Conn, table string) {
	t.Helper()
	exec := func(sql string) {
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %s: %v", table, sql, err)
		}
	}
	rows, _ := conn.Query(ctx, `select a.attname, format_type(a.atttypid, null), a.attnotnull, coalesce(bool_or(i.indisprimary), false), a.attgenerated <> '' or a.attidentity <> ''
  from pg_attribute a left join pg_index i on i.indrelid = a.attrelid and a.attnum = any(i.indkey)
 where a.attrelid = $1::regclass and a.attnum > 0 and not a.attisdropped group by 1, 2, 3, 5, a.attnum order by a.attnum`, table)
	type column struct {
		Name, Type         string
		NotNull, Key, Made bool
	}
	columns, err := pgx.CollectRows(rows, pgx.RowToStructByPos[column])
	if err != nil {
		t.Fatal(err)
	}
	rows, _ = conn.Query(ctx, `select conname from pg_constraint where conrelid = $1::regclass and contype = 'c'`, table)
	checks, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range checks {
		exec(`alter table ` + table + ` drop constraint ` + pgx.Identifier{c}.Sanitize()) //nolint:misspell // the pgx method's name
	}
	var names, values []string
	for _, c := range columns {
		source := c.Name == "source_feed" || c.Name == "source_id" && table == "domains.road_works"
		if c.Made || !source && !c.NotNull {
			continue
		}
		if !source && !c.Key {
			exec(`alter table ` + table + ` alter column ` + pgx.Identifier{c.Name}.Sanitize() + ` drop not null`) //nolint:misspell // the pgx method's name
		}
		v := `'k' || g`
		switch {
		case source:
			v = `'many_' || g % 2`
		case strings.HasPrefix(c.Type, "timestamp"):
			v = `now()`
		case c.Type == "uuid":
			v = `gen_random_uuid()`
		case strings.Contains(c.Type, "int") || c.Type == "numeric":
			v = `g`
		case c.Type != "text" && c.Type != "character varying":
			v = `null`
		}
		names, values = append(names, pgx.Identifier{c.Name}.Sanitize()), append(values, `(`+v+`)::`+c.Type) //nolint:misspell // the pgx method's name
	}
	exec(fmt.Sprintf(`insert into %s (%s) select %s from generate_series(100000, %d) g`, table, strings.Join(names, ", "), strings.Join(values, ", "), 100000+manyRowsOfAKind-1))
	exec(`analyze ` + table) //nolint:misspell // the SQL keyword
}

// scansOf adds up, by table, the rows a plan's nodes read of it.
func scansOf(node map[string]any, read map[string]float64) {
	if table, ok := node["Relation Name"].(string); ok {
		if schema, _ := node["Schema"].(string); schema != "public" && schema != "" {
			table = schema + "." + table
		}
		rows := node["Actual Rows"].(float64)
		for _, removed := range []string{"Rows Removed by Filter", "Rows Removed by Index Recheck"} {
			if n, ok := node[removed].(float64); ok {
				rows += n
			}
		}
		read[table] += rows * node["Actual Loops"].(float64)
	}
	children, _ := node["Plans"].([]any)
	for _, c := range children {
		scansOf(c.(map[string]any), read)
	}
}

// Every table of the kinds of rows is read once for all sources, or by an
// index for each, however many rows few sources have in it: one scanned whole
// for every source that has none took the whole of the register's time.
func TestNoTableOfTheKindsIsScannedForEachSource(t *testing.T) {
	_, cp := private(t)
	ctx := bounded(t)
	tables := store.RowTableNames()
	if len(tables) < 18 {
		t.Fatalf("%d tables", len(tables))
	}
	conn, err := cp.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	write := func(sql string) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	write(`set session_replication_role = replica`) // no trigger, no foreign key
	for i := range manySources {
		write(strings.Join(factsOf(fmt.Sprintf("none_%d", i), "{page}", `"https://source.example/"`), "; "))
	}
	for _, table := range tables {
		fillTable(t, ctx, conn, table)
	}
	// Little memory stands for many rows: what a table is asked for is its
	// sources, which fit, and not its rows, which do not.
	write(`set work_mem = '64kB'`)
	write(`set jit = off`)
	read := rowsRead(t, ctx, conn, store.RowKindsSQL())
	for _, table := range tables {
		n, ok := read[table]
		if !ok {
			t.Errorf("%s is not in the plan: %v", table, read)
		}
		// Once, and a row for each source an index is asked for.
		if n > 2*manyRowsOfAKind {
			t.Errorf("%s: %.0f rows read of %d", table, n, manyRowsOfAKind)
		}
	}
	// The same statement with an exists for each source: the test sees its scans.
	i := slices.IndexFunc(tables, func(name string) bool { return strings.HasSuffix(name, "_stops") })
	asked := `s.source_ref in (select distinct r.source_feed from ` + tables[i] + ` r)`
	if !strings.Contains(store.RowKindsSQL(), asked) {
		t.Fatalf("%s is asked otherwise", tables[i])
	}
	was := rowsRead(t, ctx, conn, strings.Replace(store.RowKindsSQL(), asked, `exists (select from `+tables[i]+` r where r.source_feed = s.source_ref)`, 1))
	if was[tables[i]] <= 2*manyRowsOfAKind {
		t.Errorf("a scan for each source is not seen: %v", was)
	}
}

func rowsRead(t *testing.T, ctx context.Context, conn *pgx.Conn, sql string) map[string]float64 {
	t.Helper()
	var plan []byte
	if err := conn.QueryRow(ctx, `explain (analyze, verbose, timing off, format json) `+sql).Scan(&plan); err != nil { //nolint:misspell // the SQL keyword
		t.Fatal(err)
	}
	var out []struct{ Plan map[string]any }
	if err := json.Unmarshal(plan, &out); err != nil {
		t.Fatal(err)
	}
	read := map[string]float64{}
	scansOf(out[0].Plan, read)
	return read
}

// Kinds of rows that changed reach the register at the keeper's next step, and
// a read of them that fails is said and leaves the last ones.
func TestChangedKindsReachTheRegister(t *testing.T) {
	_, cp := private(t, contextNearSeed...)
	st := storeWith(t, cp.ReaderURL, "VFAPI_DB_REGISTER_SNAPSHOT_TTL=1s").WithReferenceVersions(0) // read at every step
	has := func() bool {
		t.Helper()
		reg, err := st.Register(bounded(t))
		i := slices.IndexFunc(reg, func(r access.Terms) bool { return r.Family == "ctx_near" })
		if err != nil || i < 0 {
			t.Fatalf("the source is not in the register: %v", err)
		}
		return slices.Contains(reg[i].Rows, access.RowsRoadContext)
	}
	step := func(ctx context.Context) error { return store.RefreshRegister(ctx, st) }
	if err := step(bounded(t)); err != nil {
		t.Fatal(err)
	}
	if !has() {
		t.Fatal("no row of the source: the check proves nothing")
	}
	tables := store.RowTableNames()
	i := slices.IndexFunc(tables, func(name string) bool { return strings.HasSuffix(name, "_context_features") })
	ownerExec(t, cp, `update `+tables[i]+` set closed_at = now() where source_feed = 'ctx_near'`)
	gone, cancel := context.WithDeadline(bounded(t), time.Now())
	defer cancel()
	if err := step(gone); err == nil {
		t.Error("a read that did not run is no error")
	}
	if !has() {
		t.Error("a failed read took the kinds away")
	}
	for range 2 {
		if err := step(bounded(t)); err != nil {
			t.Fatal(err)
		}
	}
	if has() {
		t.Error("the kinds are the old ones after two steps")
	}
}
