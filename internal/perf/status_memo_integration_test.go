//go:build integration

package perf_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// requestID is the request id an answer's meta carries.
var requestID = regexp.MustCompile(`"requestId":"[^"]*"`)

// TestAConfirmationReadAfterAKeptStatusReachesTheNextAnswer: the answer
// cache reads the versions before an operation and tags the answer with
// them, so the data status the operation reads must be no older than they
// are. A service that answered a family set's status just now
// (db.provenance_status_ttl keeps it) and then reads new versions, the
// families confirmed again in between, answers the new confirmation under
// a new ETag: the status kept under the earlier versions is not reused.
func TestAConfirmationReadAfterAKeptStatusReachesTheNextAnswer(t *testing.T) {
	req.Covers(t, "NFR-PERF-001")
	r := open(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := db.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	// Every family has a status row, so a data answer carries an ETag
	// (statusEveryFamily), and the own key reads every family.
	statusEveryFamily(t, r.now)
	target := r.targets["/v1/charging-options"][0]
	get := func(h http.Handler) (string, string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), testBound)
		defer cancel()
		w := httptest.NewRecorder()
		q := request(ctx, target)
		q.Header.Set("Authorization", "Bearer "+ownBearer)
		h.ServeHTTP(w, q)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d", w.Code)
		}
		body, err := io.ReadAll(w.Result().Body)
		if err != nil {
			t.Fatal(err)
		}
		// Each answer has its own request id; the rest is the data's.
		return w.Header().Get("ETag"), requestID.ReplaceAllString(string(body), "")
	}
	// Each handler is a service just started: its versions are read on its
	// first request; the store, and its kept status, is the one service's.
	tag0, body0 := get(r.handler(t, true))
	confirm := func(d string) {
		t.Helper()
		if _, err := conn.Exec(ctx, `update control.feed_state set last_success_at = last_success_at + interval '`+d+`'
 where last_success_at is not null`); err != nil {
			t.Fatal(err)
		}
	}
	confirm("1 day")
	defer confirm("-1 day")
	tag1, body1 := get(r.handler(t, true))
	if tag1 == tag0 {
		t.Fatalf("the confirmations moved and the ETag did not: %s", tag1)
	}
	if body1 == body0 {
		t.Errorf("the answer under the new ETag %s is the one read before the confirmations moved", tag1)
	}
}
