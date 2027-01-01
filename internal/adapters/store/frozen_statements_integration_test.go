//go:build integration

package store_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/testkit/pgtest"
)

// sameAsFrozen asserts that the named statement answers every one of cases
// as its text before it was made cheaper did (testdata/frozen), in one
// snapshot, and that enough of the cases hold rows for that to say anything.
//
// more are the arguments the statement has taken since after those of its
// frozen text, each stating nothing: a column it has gained since is then null.
func sameAsFrozen(t *testing.T, cp *pgtest.DB, name string, cases [][]any, atLeast int, more ...any) {
	t.Helper()
	columns := 0
	frozen, err := os.ReadFile(filepath.Join("testdata", "frozen", name+".sql"))
	if err != nil {
		t.Fatal(err)
	}
	reads := store.NamedReads()
	i := slices.IndexFunc(reads, func(r store.NamedRead) bool { return r.Name == name })
	if i < 0 {
		t.Fatalf("no statement %s", name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), pgtest.SetupBound)
	defer cancel()
	conn, err := pgx.Connect(ctx, cp.ReaderURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := tx.Exec(ctx, store.ReadSettings); err != nil {
		t.Fatal(err)
	}
	read := func(sql string, args []any) []string {
		t.Helper()
		rows, err := tx.Query(ctx, sql, args...)
		if err != nil {
			t.Fatalf("%s %v: %v", name, args, err)
		}
		out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (string, error) {
			v, err := r.Values()
			// Whether an announced entry states no start to read (situationInner's
			// c32): no frozen list has it, and none of its rows is one.
			if i := slices.IndexFunc(r.FieldDescriptions(), func(f pgconn.FieldDescription) bool { return f.Name == "c32" }); i >= 0 && err == nil {
				if v[i] != false {
					t.Errorf("%s %v: a start not known: %v", name, args, v[i])
				}
				v = slices.Delete(v, i, i+1)
			}
			if columns == 0 {
				columns = len(v) // the frozen text is read first
			}
			for _, gained := range v[min(columns, len(v)):] {
				if gained != nil {
					t.Errorf("%s %v: a column of its own holds %v", name, args, gained)
				}
			}
			v = v[:min(columns, len(v))]
			return fmt.Sprintf("%v", v), err
		})
		if err != nil {
			t.Fatalf("%s %v: %v", name, args, err)
		}
		return out
	}
	held := 0
	for _, args := range cases {
		want, got := read(string(frozen), args), read(reads[i].SQL, with(args, more...))
		if !slices.Equal(got, want) {
			t.Errorf("%s %v:\n got %v\nwant %v", name, args, got, want)
		}
		if len(want) > 0 && want[0] != "[[]]" && want[0] != "[<nil> <nil>]" { // one row of nothing
			held++
		}
	}
	if held < atLeast {
		t.Errorf("%s: %d of %d cases hold rows, want %d at least", name, held, len(cases), atLeast)
	}
}

// The lamps of the junctions asked are the same whether a message or a road's
// point is placed once or once an asked junction near it: messages every
// kilometre of two roads, warnings that hold many points, one or none, a
// message and a road's point with a warning of its own at 0.95 of a reach, and
// the junctions asked alone, together, twice and none.
func TestTheJunctionLampsAreTheSameWithEachMessagePlacedOnce(t *testing.T) {
	// Each message has words of its own: a lamp's list folds those that say the same.
	event := func(id, road, lon string) string {
		return strings.Replace(crossingEvent(id, road, lon), "'Vollsperrung'", "'Vollsperrung "+id+"'", 1)
	}
	// 4750 metres west of the A97's point 970001, the only one near it.
	const edge = "8.93545"
	seed := append(slices.Clone(crossingsSeed), event("edge", "A97", edge),
		`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, pos_off_lcd, geom) values `+
			crossingPoint("A97", "3", "970009", "null", edge, "null"))
	for i := range 60 {
		for _, road := range []string{"A96", "A97"} {
			seed = append(seed, event(fmt.Sprintf("many-%s-%d", road, i), road, fmt.Sprintf("%.4f", 8.95+0.0137*float64(i))))
		}
	}
	for i, w := range [][2]string{{"9.15", "0.2"}, {"9.3", "0.004"}, {"9.4", "0.02"}, {"9.6", "0.05"}, {edge, "0.002"}} {
		seed = append(seed, crossingWarning(fmt.Sprint(10+i), w[0], w[1]))
	}
	_, cp := private(t, seed...)
	owner, err := cp.Owner(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = owner.Close(context.Background()) }()
	weather := column(t, context.Background(), owner, `select distinct source_id from domains.weather_warnings`)
	type at struct {
		roads []string
		codes []int32
	}
	var messages, warnings [][]any
	for _, q := range []at{
		{[]string{"A97"}, []int32{970001}}, {[]string{"A97"}, []int32{970002}}, {[]string{"A97"}, []int32{970003}}, {[]string{"A97"}, []int32{970004}},
		{[]string{"A97", "A97", "A97", "A97"}, []int32{970001, 970002, 970003, 970004}},
		{[]string{"A96", "A96", "A96", "A96"}, []int32{960001, 960005, 960007, 960008}},
		{[]string{"A96", "A97", "A95", "A97"}, []int32{960001, 970002, 950003, 970004}},
		{[]string{"A97", "A97"}, []int32{970002, 970002}}, {[]string{"A97", "A97"}, []int32{970005, 960001}},
		{[]string{"A91"}, []int32{910001}}, {[]string{}, []int32{}},
	} {
		for _, reach := range []float64{15000, 5000, 900, 0} {
			messages = append(messages, []any{[]string{"autobahn"}, crossingsNow, q.roads, q.codes, reach}, []any{[]string{}, crossingsNow, q.roads, q.codes, reach})
			warnings = append(warnings, []any{weather, crossingsNow, q.roads, q.codes, reach, "{}"}, []any{[]string{}, crossingsNow, q.roads, q.codes, reach, "{}"})
		}
	}
	t.Run("messages", func(t *testing.T) { sameAsFrozen(t, cp, "api_crossing_lamp_messages", messages, 20) })
	t.Run("warnings", func(t *testing.T) { sameAsFrozen(t, cp, "api_crossing_lamp_warnings", warnings, 20) })
}

// The junction nodes near a place are the same when the index's own walk
// bounds how far they are looked for: more nodes than asked, fewer, none,
// several at one distance around the last one answered, and a radius that
// cuts the walk short.
func TestTheNearestJunctionNodesAreTheSameWithinTheWalksReach(t *testing.T) {
	node := `insert into public.osm_pois (osm_type, osm_id, name, name_norm, category, category_value, geom, source_id, extract_date, first_seen_at, last_seen_at)
		select 'node', `
	_, cp := private(t, `delete from public.osm_pois where category_value = 'motorway_junction'`,
		node+`980000 + g, 'Kreuz ' || g, 'x', 'highway', 'motorway_junction', st_setsrid(st_makepoint(-19.5 + 0.013 * (g % 9), 74.1 + 0.007 * (g / 9)), 4326)::geography,
		'osm', current_date, now(), now() from generate_series(0, 80) g`,
		// nine nodes at three points, each three at one distance
		node+`981000 + g, 'Dreieck ' || g, 'x', 'highway', 'motorway_junction', st_setsrid(st_makepoint(-17 + 0.02 * (g % 3), 74.1), 4326)::geography,
		'osm', current_date, now(), now() from generate_series(0, 8) g`)
	var cases [][]any
	for _, at := range [][2]float64{{-19.5, 74.1}, {-19.45, 74.13}, {-19.448, 74.128}, {-19.3, 74.2}, {-17, 74.1}, {-16.98, 74.1}, {-16.99, 74.1}, {-18.2, 74.1}, {0, 0}} {
		for _, radius := range []float64{0, 700, 5000, 50000} {
			for _, most := range []int64{0, 1, 2, 4, 12, 200} {
				cases = append(cases, []any{at[0], at[1], radius, []string{"osm"}, most})
			}
		}
		cases = append(cases, []any{at[0], at[1], 50000.0, []string{}, int64(12)})
	}
	sameAsFrozen(t, cp, "api_nearby_junctions_osm", cases, 80)
}
