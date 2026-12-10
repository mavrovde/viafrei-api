//go:build integration

package store_test

import (
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestTheReaderLogsNoBoundValue: the read-only role the service runs as
// writes no bound value of a statement to the server log, neither for a
// logged statement nor for a failed one, as the database release sets it
// for that role; the store's own read (health.Unlogged's) answers the
// same, so locateSpot is served.
func TestTheReaderLogsNoBoundValue(t *testing.T) {
	req.Covers(t, "NFR-SEC-002")
	ctx := bounded(t)
	conn, err := pgx.Connect(ctx, db.ReaderURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	for _, setting := range []string{"log_parameter_max_length", "log_parameter_max_length_on_error"} {
		var v string
		if err := conn.QueryRow(ctx, "show "+setting).Scan(&v); err != nil {
			t.Fatal(err)
		}
		if v != "0" {
			t.Errorf("as the reader, %s is %s, want 0", setting, v)
		}
	}
	onStatement, onError, err := openStore(t, ctx).BoundValueLog(ctx)
	if err != nil || onStatement != 0 || onError != 0 {
		t.Errorf("the store reads %d, %d (%v), want 0, 0", onStatement, onError, err)
	}
}
