//go:build integration

package store_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// newMessage plants a message of the family fam changed at changed, begun at
// start, with more columns set (each "column = value").
func newMessage(id, fam, changed, start string, more ...string) string {
	return fmt.Sprintf(`with m as (insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, geom,
    overall_start, overall_end, source_feed, feed_ts, first_seen_at, updated_at, last_seen_at)
  values ('%[2]s', 'new', '%[1]s', 1,
    '{"situationRecord": [{"generalPublicComment": [{"comment": {"values": {"value": [{"#text": "Worte %[1]s"}]}}}]}]}',
    'MaintenanceWorks', st_setsrid(st_makepoint(10, 54), 4326), %[4]s, null, '%[2]s', now(), %[3]s, %[3]s, now()) returning id) select 1 from m`,
		id, fam, changed, start) + func() string {
		if len(more) == 0 {
			return ""
		}
		return fmt.Sprintf(`; update public.road_events set %s where source_id = 'new' and publication_id = '%s'`, strings.Join(more, ", "), id)
	}()
}

// TestTheNewMessagesAreThoseAnAnswerWouldList (#105 E1): a message that
// changed or came into force since is read, the newest first and at most as
// many as asked, with its words; one older, not begun, ended, closed,
// deleted, under a confidentiality or of a family not asked is not, nor
// a road operator's row.
func TestTheNewMessagesAreThoseAnAnswerWouldList(t *testing.T) {
	const ago = "now() - interval '%s'"
	at := func(d string) string { return fmt.Sprintf(ago, d) }
	st, _ := private(t,
		newMessage("changed", "plan", at("10 minutes"), at("3 days")),
		newMessage("begun", "plan", at("3 days"), at("5 minutes")),
		newMessage("old", "plan", at("3 days"), at("3 days")),
		newMessage("ahead", "plan", at("1 minute"), "now() + interval '1 day'"),
		newMessage("ended", "plan", at("1 minute"), at("3 days"), "overall_end = "+at("1 minute")),
		newMessage("closed", "plan", at("1 minute"), at("3 days"), "closed_at = now()"),
		newMessage("deleted", "plan", at("1 minute"), at("3 days"), "deleted_at = now()"),
		newMessage("secret", "plan", at("1 minute"), at("3 days"), "confidentiality = 'internalUse'"),
		newMessage("other", "elsewhere", at("1 minute"), at("3 days")),
	)
	ctx := access.WithAudience(bounded(t), access.AudienceOwn)
	now := time.Now()
	read := func(families []string, limit int) []string {
		t.Helper()
		got, err := st.NewMessages(ctx, families, now, now.Add(-30*time.Minute), limit)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, v := range got {
			words := ""
			if v.Description != nil {
				words = *v.Description
			}
			out = append(out, v.ID[strings.LastIndex(v.ID, ":")+1:]+" "+words)
		}
		return out
	}
	if got, want := read([]string{"plan", roads.MotorwayFamily}, 10), []string{"begun Worte begun", "changed Worte changed"}; !slices.Equal(got, want) {
		t.Errorf("read %q, want %q", got, want)
	}
	if got := read([]string{"plan"}, 1); !slices.Equal(got, []string{"begun Worte begun"}) {
		t.Errorf("one: %q", got)
	}
	if got := read([]string{}, 10); len(got) != 0 {
		t.Errorf("no family: %q", got)
	}
}

// TestTheNewMessagesAreReadByTheOpenMessagesIndex (#105 E1): among twenty
// thousand messages, all but a hundred closed, the generic plan reads the
// open ones by an index, never the table whole, and none of the road
// operator's rows.
func TestTheNewMessagesAreReadByTheOpenMessagesIndex(t *testing.T) {
	var sql string
	for _, s := range store.NamedReads() {
		if s.Name == "api_new_messages" {
			sql = s.SQL
		}
	}
	if sql == "" {
		t.Fatal("no api_new_messages")
	}
	_, pdb := private(t, `insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type,
    overall_start, source_feed, feed_ts, first_seen_at, updated_at, last_seen_at, closed_at)
  select 'plan', 'plan', 'p' || g, 1, '{}', 'MaintenanceWorks', now() - interval '1 day', 'plan', now(), now(), now(), now(),
    case when g > 100 then now() end
  from generate_series(1, 20000) g`, `analyse public.road_events`)
	ctx := bounded(t)
	conn, err := pgx.Connect(ctx, pdb.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var raw []byte
	err = pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		for _, q := range []string{store.ReadSettings, "set local plan_cache_mode = force_generic_plan", "prepare nm(text[], timestamptz, timestamptz, int8) as " + sql} {
			if _, err := tx.Exec(ctx, q); err != nil {
				return err
			}
		}
		return tx.QueryRow(ctx, "explain (format json) execute nm('{plan}', now(), now() - interval '30 minutes', 500)").Scan(&raw)
	})
	if err != nil {
		t.Fatal(err)
	}
	var plan any
	if err := json.Unmarshal(raw, &plan); err != nil {
		t.Fatal(err)
	}
	if s := string(raw); strings.Contains(s, "autobahn_") {
		t.Errorf("the road operator's rows are read: %s", raw)
	}
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case []any:
			for _, x := range v {
				walk(x)
			}
		case map[string]any:
			if v["Node Type"] == "Seq Scan" && v["Relation Name"] == "road_events" {
				t.Errorf("the messages are read whole: %s", raw)
			}
			for _, x := range v {
				walk(x)
			}
		}
	}
	walk(plan)
}
