package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func TestClassify(t *testing.T) {
	req.Covers(t, "NFR-PERF-004")
	done, cancel := context.WithCancel(context.Background())
	cancel()
	past, stop := context.WithDeadline(context.Background(), time.Unix(0, 0))
	defer stop()
	cases := []struct {
		name string
		ctx  context.Context
		err  error
		want error
	}{
		{"context cancelled: client gone (#105)", done, errors.New("x"), ErrClientGone},
		{"context past its deadline", past, errors.New("x"), ErrDeadlineExhausted},
		{"deadline error", context.Background(), context.DeadlineExceeded, ErrDeadlineExhausted},
		{"statement timeout", context.Background(), &pgconn.PgError{Code: "57014"}, ErrDeadlineExhausted},
		{"other server error", context.Background(), &pgconn.PgError{Code: "42501"}, ErrUnavailable},
		{"connection error", context.Background(), errors.New("refused"), ErrUnavailable},
	}
	for _, c := range cases {
		if got := classify(c.ctx, c.err); !errors.Is(got, c.want) || !errors.Is(got, c.err) {
			t.Errorf("%s: classify = %v, want %v wrapping the cause", c.name, got, c.want)
		}
	}
}

// TestEndedNamesItsCause: a context that ended is a client gone when it was
// cancelled, a deadline exhausted when its deadline passed, and the error
// wraps the cause either way; a shed read keeps its overload (#105).
func TestEndedNamesItsCause(t *testing.T) {
	req.Covers(t, "NFR-PERF-004")
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	past, stop := context.WithDeadline(context.Background(), time.Unix(0, 0))
	defer stop()
	if err := ended(gone, context.Canceled); !errors.Is(err, ErrClientGone) || errors.Is(err, ErrDeadlineExhausted) || !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	if err := ended(past, context.DeadlineExceeded); !errors.Is(err, ErrDeadlineExhausted) || errors.Is(err, ErrClientGone) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("deadline: %v", err)
	}
	if err := shed(gone, context.Canceled); !IsClientGone(err) || IsDeadline(err) {
		t.Errorf("shed, cancelled: %v", err)
	}
	if err := shed(past, context.DeadlineExceeded); !IsDeadline(err) || IsClientGone(err) {
		t.Errorf("shed, deadline: %v", err)
	}
}
