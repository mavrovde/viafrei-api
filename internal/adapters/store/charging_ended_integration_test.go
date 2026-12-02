//go:build integration

package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
)

// lastBodiesSeed: ended_alpha read a body on 2102-01-01 and 2102-01-02,
// then only unchanged on 2102-01-03; ended_beta never read one (a degraded
// read only).
var lastBodiesSeed = []string{
	`insert into public.feed_runs (feed_key, started_at, finished_at, status) values
	   ('ended_alpha', '2102-01-01T08:00:00Z', '2102-01-01T08:01:00Z', 'ok'),
	   ('ended_alpha', '2102-01-02T08:00:00Z', '2102-01-02T08:01:00Z', 'ok'),
	   ('ended_alpha', '2102-01-03T08:00:00Z', '2102-01-03T08:01:00Z', 'unchanged'),
	   ('ended_beta', '2102-01-03T08:00:00Z', '2102-01-03T08:01:00Z', 'degraded')`,
}

// An ended source's last publication is its newest ok run, as the
// platform's ended-source line dates it: an unchanged or degraded read
// brought no body, and a source of none has no date.
func TestAnEndedSourceLastPublishedAtItsNewestBody(t *testing.T) {
	st, cp := private(t, lastBodiesSeed...)
	got, err := st.ChargingLastBodies(bounded(t), []string{"ended_alpha", "ended_beta", "never_read"})
	want := time.Date(2102, 1, 2, 8, 0, 0, 0, time.UTC)
	if err != nil || len(got) != 1 || !got["ended_alpha"].Equal(want) || got["ended_alpha"].Location() != time.UTC {
		t.Fatalf("last bodies %v %v", got, err)
	}
	fst, f := faultyOn(t, cp.ReaderURL)
	failEnds(t, fst, f, "ChargingLastBodies", func(ctx context.Context, s *store.Store) error {
		_, err := s.ChargingLastBodies(ctx, []string{"ended_alpha"})
		return err
	})
}
