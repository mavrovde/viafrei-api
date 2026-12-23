//go:build integration

package perf_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// conditionalOps reads api/openapi.json: every GET operation by id, and
// whether it documents a 304 answer.
func conditionalOps(t *testing.T) map[string]bool {
	t.Helper()
	raw, err := os.ReadFile("../../api/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			OperationID string                     `json:"operationId"`
			Responses   map[string]json.RawMessage `json:"responses"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, item := range doc.Paths {
		if op, ok := item["get"]; ok {
			_, documented := op.Responses["304"]
			out[op.OperationID] = documented
		}
	}
	return out
}

// noETagOnFixture are the operations documenting 304 whose every fixture
// target answers with no ETag by design, each with why: an answer no family
// contributed to (an empty list) has no version to validate, and a partial
// answer (a family withheld from the key) is never stored. An entry that
// answers with an ETag fails the walk, so the list only shrinks.
var noETagOnFixture = map[string]string{
	"listCityTraffic":          "the fixture measures no city street: every target answers no state and no count",
	"listRoadContext":          "the fixture holds no road context near a target: every one answers none",
	"listCoachDepartures":      "the fixture holds no coach timetable: every target answers none",
	"getMapMotorways":          "the fixture draws no motorway line: every target answers an empty layer",
	"getMapRailStations":       "the fixture holds no station the layer draws: every target answers an empty layer",
	"getMapStreets":            "the fixture holds no street the layer draws: every band's frame answers an empty layer",
	"getMapRailDelays":         "the fixture holds no station the layer draws (getMapRailStations): both targets answer an empty layer",
	"listMotorwayCarParks":     "the fixture holds no car park along a motorway it lists: every target answers none",
	"listMotorwayCharging":     "the fixture holds no charging site along a motorway it lists: every target answers none",
	"listMotorwayFuelOptions":  "the fixture holds no filling station along a motorway it lists: every target answers none",
	"listMotorwayRoadWeather":  "the fixture holds no road-weather station along a motorway it lists: every target answers none",
	"listMotorwayStates":       "the fixture holds no motorway state hour: every target answers no road",
	"listRoadSituations":       "the fixture holds no road event on a federal or Land road the targets name: every target answers none",
	"listMotorwayAlong":        "the messages and bridges parts' families are withheld from both of the rig's keys: every answer is partial",
	"listMotorwayCrossings":    "an answering family is withheld from both of the rig's keys: every answer is partial",
	"listMotorwaySpeedCameras": "an answering family is withheld from both of the rig's keys: every answer is partial",
	"listParkingBays":          "an answering family is withheld from both of the rig's keys: every answer is partial",
}

// TestEveryConditionalOperationAnswersNotModified is the ETag walk (#154):
// every GET operation that documents 304 answers one of its fixture targets
// with an ETag, and the repeat with If-None-Match is a 304 with no body, no
// Age and the same ETag. It asks with the own key, every family's status
// row present (statusEveryFamily). A partial answer (a family withheld from
// the key) carries no ETag by design, so the walk takes the first target
// that carries one; an operation none of whose targets does fails, unless
// noETagOnFixture names it, as does one with no target. Every GET operation that documents no 304 sends no ETag on any of
// its targets.
func TestEveryConditionalOperationAnswersNotModified(t *testing.T) {
	req.Covers(t, "NFR-PERF-005")
	r := open(t)
	h := r.handler(t, true)
	ops := conditionalOps(t)
	ids := make([]string, 0, len(ops))
	for id := range ops {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	statusEveryFamily(t, r.now)
	walked := 0
	for _, id := range ids {
		t.Run(id, func(t *testing.T) {
			targets := slices.DeleteFunc(slices.Clone(r.targetsOf(id)), func(s string) bool { return strings.HasPrefix(s, http.MethodPost+" ") })
			if len(targets) == 0 {
				t.Fatalf("%s has no fixture target", id)
			}
			if !ops[id] {
				for _, target := range targets {
					if code, etag := ownCall(t, h, target, ""); etag != "" {
						t.Errorf("%s documents no 304 but answered %s %d with ETag %s", id, target, code, etag)
					}
				}
				return
			}
			var target, etag string
			for _, c := range targets {
				if code, e := ownCall(t, h, c, ""); code == http.StatusOK && e != "" {
					target, etag = c, e
					break
				}
			}
			if reason, ok := noETagOnFixture[id]; ok {
				if etag != "" {
					t.Errorf("%s answered %s with an ETag: remove it from noETagOnFixture (%s)", id, target, reason)
				}
				return
			}
			if etag == "" {
				t.Fatalf("%s documents 304, but none of its %d targets was answered 200 with an ETag", id, len(targets))
			}
			w := httptest.NewRecorder()
			q := request(t.Context(), target)
			q.Header.Set("Authorization", "Bearer "+ownBearer)
			q.Header.Set("If-None-Match", etag)
			h.ServeHTTP(w, q)
			if w.Code != http.StatusNotModified || w.Body.Len() != 0 || w.Header().Get("Age") != "" || w.Header().Get("ETag") != etag {
				t.Fatalf("%s repeat of %s: %d, ETag %q (want %q), Age %q, %d body bytes", id, target, w.Code, w.Header().Get("ETag"), etag, w.Header().Get("Age"), w.Body.Len())
			}
			walked++
		})
	}
	t.Logf("%d operations answered 304 of %d that document it; %d answer no ETag on the fixture by design", walked, countTrue(ops), len(noETagOnFixture))
	if walked+len(noETagOnFixture) != countTrue(ops) {
		t.Errorf("walked %d and %d listed of %d documenting 304", walked, len(noETagOnFixture), countTrue(ops))
	}
}

// ownCall asks target with the own key, which every family answers (the
// benchmark key is refused some, and a partial answer carries no ETag), and
// returns the status and the ETag.
func ownCall(t *testing.T, h http.Handler, target, ifNoneMatch string) (int, string) {
	t.Helper()
	q := request(t.Context(), target)
	q.Header.Set("Authorization", "Bearer "+ownBearer)
	if ifNoneMatch != "" {
		q.Header.Set("If-None-Match", ifNoneMatch)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, q)
	return w.Code, w.Header().Get("ETag")
}

// statusEveryFamily gives every registered family without a status row one,
// as production keeps for every source it loads (the reference loads too):
// the fixture writes status rows for its live families only, and an answer
// from a family with no freshness version is unversioned, so it carries no
// ETag. The rows go when the test ends.
func statusEveryFamily(t *testing.T, now time.Time) {
	t.Helper()
	conn, err := db.Owner(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(t.Context())) }()
	rows, err := conn.Query(t.Context(), `insert into control.feed_state (ledger, key, updated_at, last_changed_at, last_success_at)
select 'feed', s.source_ref, $1::timestamptz, $1::timestamptz - interval '1 day', $1::timestamptz
from contract_sources s
where not exists (select from control.data_status d where d.key = s.source_ref)
returning key`, now)
	if err != nil {
		t.Fatal(err)
	}
	added, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("status rows added for %d families", len(added))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		conn, err := db.Owner(ctx)
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = conn.Close(ctx) }()
		if _, err := conn.Exec(ctx, `delete from control.feed_state where ledger = 'feed' and key = any($1::text[])`, added); err != nil {
			t.Error(err)
		}
	})
}

func countTrue(m map[string]bool) int {
	n := 0
	for _, v := range m {
		if v {
			n++
		}
	}
	return n
}
