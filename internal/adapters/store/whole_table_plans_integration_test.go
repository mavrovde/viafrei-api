//go:build integration

package store_test

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// genericPlan is the generic plan of the named statement as the service's role
// has it (which refuses a column that role may not read), as text, one line a
// node, with sequential scans priced out: one that is left is a read no index
// serves.
func genericPlan(t *testing.T, name string) string {
	t.Helper()
	all := store.NamedStatements()
	i := slices.IndexFunc(all, func(s store.NamedStatement) bool { return s.Name == name })
	if i < 0 {
		t.Fatalf("no %s", name)
	}
	ctx := bounded(t)
	conn, err := db.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var lines []string
	err = pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		for _, set := range []string{"set local role api_reader", store.ReadSettings, "set local enable_seqscan = off"} {
			if _, err := tx.Exec(ctx, set); err != nil {
				return err
			}
		}
		// the simple protocol: the text's parameters stay unknown
		res, err := tx.Conn().PgConn().Exec(ctx, "explain (generic_plan, costs off) "+all[i].SQL).ReadAll()
		if err != nil {
			return err
		}
		for _, row := range res[0].Rows {
			lines = append(lines, string(row[0]))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(lines, "\n")
}

// Three statements had a sequential scan of a large table in their plan on
// prod, found when the plan check began to judge every statement (#581). Two
// ended at the first open row and so rested on where that lies; the rows of a
// road were looked for in every row of the two lorry tables that name one.
func TestNoAnswerReadsAWholeLargeTable(t *testing.T) {
	req.Covers(t, "NFR-PERF-001")
	for name, c := range map[string]struct{ table, index string }{
		"api_place_addresses_loaded": {"osm_addresses", "osm_addresses_street"},
		"api_place_poi_place_words":  {"gazetteer_places", "gazetteer_places_kind_rank"},
	} {
		plan := genericPlan(t, name)
		if strings.Contains(plan, "Seq Scan on "+c.table) || !strings.Contains(plan, c.index) {
			t.Errorf("%s: want %s read by %s\n%s", name, c.table, c.index, plan)
		}
	}
	// The rows of a road: of the five lorry tables three name none, so only
	// the branch around a position reads them, by their area index.
	plan := genericPlan(t, "api_lorry_rules")
	for table, reads := range map[string]int{"lorry_long_network": 2, "lorry_city": 2, "lorry_sevas": 1, "lorry_ivm": 1, "lorry_hb": 1} {
		if got := len(regexp.MustCompile(` on `+table+`\b`).FindAllString(plan, -1)); got != reads {
			t.Errorf("api_lorry_rules reads %s %d times, want %d\n%s", table, got, reads, plan)
		}
	}
}

// The gazetteer is loaded when it holds an open place of any of the three
// kinds, and the addresses when one is open: what the statements before
// answered, asked of an empty table, of one with closed rows alone and of one
// row of each kind.
func TestWhatLoadedMeansHasNotChanged(t *testing.T) {
	req.Covers(t, "NFR-PERF-001")
	all := store.NamedStatements()
	sql := func(name string) string {
		return all[slices.IndexFunc(all, func(s store.NamedStatement) bool { return s.Name == name })].SQL
	}
	ctx := bounded(t)
	conn, err := db.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	exec := func(q string) {
		t.Helper()
		if _, err := tx.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	// asked as the service's role, which may read less than the owner
	same := func(step string, want bool) {
		t.Helper()
		exec("set local role api_reader")
		defer exec("reset role")
		var now, before bool
		var a, b []string
		if err := tx.QueryRow(ctx, sql("api_place_poi_place_words"), []string{"x"}).Scan(&a, &now); err != nil {
			t.Fatal(err)
		}
		if err := tx.QueryRow(ctx, store.LegacyRead("api_place_poi_place_words"), []string{"x"}).Scan(&b, &before); err != nil {
			t.Fatal(err)
		}
		if now != want || before != want || !slices.Equal(a, b) {
			t.Errorf("%s: loaded %v, before %v, want %v (words %v, before %v)", step, now, before, want, a, b)
		}
	}
	exec("set local session_replication_role = replica")
	exec("create temp table held on commit drop as select * from gazetteer_places where kind in ('city', 'district', 'admin') and closed_at is null order by id limit 1")
	exec("delete from gazetteer_places")
	same("an empty gazetteer", false)
	for _, kind := range []string{"city", "district", "admin"} {
		exec(fmt.Sprintf("update held set kind = '%s', closed_at = null", kind))
		exec("insert into gazetteer_places overriding system value select * from held")
		same(kind, true)
		exec("update gazetteer_places set closed_at = now()")
		same("a closed "+kind, false)
		exec("delete from gazetteer_places")
	}
	var loaded, before bool
	for _, q := range []string{"", "update osm_addresses set closed_at = now()", "delete from osm_addresses"} {
		if q != "" {
			exec(q)
		}
		exec("set local role api_reader")
		if err := tx.QueryRow(ctx, sql("api_place_addresses_loaded")).Scan(&loaded); err != nil {
			t.Fatal(err)
		}
		exec("reset role")
		if err := tx.QueryRow(ctx, store.LegacyRead("api_place_addresses_loaded")).Scan(&before); err != nil {
			t.Fatal(err)
		}
		if loaded != before || loaded != (q == "") {
			t.Errorf("after %q: loaded %v, before %v", q, loaded, before)
		}
	}
}
