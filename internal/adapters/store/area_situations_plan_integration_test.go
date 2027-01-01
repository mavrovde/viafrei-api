//go:build integration

package store_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestTheSituationsNearAPointTakeTheLocationIndex: the list near a point
// finds the traffic messages within its radius through their location's
// GiST index (road_events_contract_location), with the city roadworks read
// beside them. The asked point is named once for the traffic messages, so
// it is inlined there; the city rows measure to the point themselves. Named
// by both halves it was materialised and every open message of the country
// was measured (Hamburg and Berlin at 3 km: from 11-20 ms to 430-955 ms on
// prod). A hundred messages are planted, spread over the country, in one
// statement, and only their table is analysed: the planner then takes the
// index for the inlined point, and the materialised one cannot (the seed
// alone already shows it; the planted rows keep that independent of the
// seed's size, at a tenth of a second).
func TestTheSituationsNearAPointTakeTheLocationIndex(t *testing.T) {
	req.Covers(t, "NFR-PERF-001")
	var sql string
	for _, s := range store.NamedReads() {
		if s.Name == "api_area_situations" {
			sql = s.SQL
		}
	}
	if sql == "" {
		t.Fatal("no api_area_situations")
	}
	_, pdb := private(t, `insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, geom,
    overall_start, overall_end, source_feed, feed_ts, first_seen_at, updated_at, last_seen_at)
  select 'plan', 'plan', 'p' || g, 1, '{}', 'MaintenanceWorks', 'L ' || g,
    st_setsrid(st_makepoint(6 + (g % 10) * 0.9, 47.5 + (g / 10) * 0.7), 4326),
    now() - interval '1 day', now() + interval '1 day', 'plan', now(), now(), now(), now()
  from generate_series(1, 100) g`, `analyse public.road_events`)
	ctx := bounded(t)
	conn, err := pgx.Connect(ctx, pdb.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	arr := func(l []string) string { return `'{` + strings.Join(l, ",") + `}'` }
	strsOf := func(l []roads.Kind) []string { return strs(l) }
	var raw []byte
	err = pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "prepare ap(text[], timestamptz, text[], bool, text[], text[], int8, float8, float8, float8, text[], bool, text[], int8, timestamptz, timestamptz, int8, text[], text[], text[], text[], text[], text[], float8, text[], text[], text[], text[], text[]) as "+sql); err != nil {
			return err
		}
		// EXECUTE takes no bound parameters: the arguments are literals,
		// Hamburg's centre at 3 km.
		return tx.QueryRow(ctx, fmt.Sprintf("explain (format json) execute ap('{plan,hh_bauweiser,kiel_baustellen}', now(), %s, true, %s, %s, 0, 53.5508, 10.0013, 3000, %s, true, %s, 50, now(), now(), 0, '{}', '{}', '{}', '{}', '{}', '{}', 100, '{}', '{ald_14d}', '{roadworks_bast}', '{node}', '{}')",
			arr(strsOf(roads.Kinds)), arr(strsOf(roads.Kinds[:len(roads.Kinds)-1])), arr(strs(roads.Ordered())),
			arr(strs(roads.Classes)), arr(strs(roads.Classes[:len(roads.Classes)-1])))).Scan(&raw)
	})
	if err != nil {
		t.Fatal(err)
	}
	var plan any
	if err := json.Unmarshal(raw, &plan); err != nil {
		t.Fatal(err)
	}
	if !planIndex(plan, "road_events_contract_location") {
		t.Errorf("the list near a point does not take the messages' location index:\n%s", raw)
	}
}

// planIndex tells whether some node of a JSON plan scans the index.
func planIndex(n any, index string) bool {
	switch v := n.(type) {
	case []any:
		for _, e := range v {
			if planIndex(e, index) {
				return true
			}
		}
	case map[string]any:
		if v["Index Name"] == index {
			return true
		}
		for _, e := range v {
			if planIndex(e, index) {
				return true
			}
		}
	}
	return false
}
