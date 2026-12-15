//go:build integration

package store_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestTheSituationsByIDTakeTheEventIDIndex: the batched read of the around
// block's situations (api_situations, up to ListMax ids) finds each
// traffic message through its id's index (road_events_contract_event_id),
// as the read of one (api_situation) does, never by measuring every message
// of the country. Three thousand messages are planted and only their table
// is analysed; the read asks for thirty of them under the generic plan the
// cache settles on (EXECUTE after five custom runs). Three thousand is
// enough: from a thousand the plan takes the index, and a predicate that
// cannot use it (event_id concatenated with an empty string) fails at any
// size; the plant's row
// triggers cost about 0.1 ms a row, so ten thousand put the test at the 2 s
// bound (TST-012).
func TestTheSituationsByIDTakeTheEventIDIndex(t *testing.T) {
	req.Covers(t, "NFR-PERF-001")
	var sql string
	for _, s := range store.NamedReads() {
		if s.Name == "api_situations" {
			sql = s.SQL
		}
	}
	if sql == "" {
		t.Fatal("no api_situations")
	}
	_, pdb := private(t, `insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, geom,
    overall_start, overall_end, source_feed, feed_ts, first_seen_at, updated_at, last_seen_at)
  select 'plan', 'plan', 'p' || g, 1, '{}', 'MaintenanceWorks', 'A ' || (g % 90),
    st_setsrid(st_makepoint(6 + (g % 10) * 0.9, 47.5 + (g / 1000) * 0.7), 4326),
    now() - interval '1 day', now() + interval '1 day', 'plan', now(), now(), now(), now()
  from generate_series(1, 3000) g`, `analyse public.road_events`)
	ctx := bounded(t)
	conn, err := pgx.Connect(ctx, pdb.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	ids := make([]string, 30)
	for i := range ids {
		ids[i] = fmt.Sprintf("datex:plan:p%d", 1+i*100)
	}
	call := fmt.Sprintf("execute sp('{%s}', '{plan}', now())", strings.Join(ids, ","))
	var raw []byte
	err = pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "prepare sp(text[], text[], timestamptz) as "+sql); err != nil {
			return err
		}
		for range 5 {
			if _, err := tx.Exec(ctx, call); err != nil {
				return err
			}
		}
		return tx.QueryRow(ctx, "explain (format json) "+call).Scan(&raw)
	})
	if err != nil {
		t.Fatal(err)
	}
	var plan any
	if err := json.Unmarshal(raw, &plan); err != nil {
		t.Fatal(err)
	}
	if !planIndex(plan, "road_events_contract_event_id") {
		t.Errorf("the situations by id do not take the messages' id index:\n%s", raw)
	}
}
