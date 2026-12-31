//go:build integration

package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/app/breaker"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// A read that is nobody's request ends with the store: a shutdown waits for no
// read that all have left (db.snapshot_timeout).
func TestAReadEndsWithTheStore(t *testing.T) {
	req.Covers(t, "CFG-004")
	st := storeWith(t, db.ReaderURL)
	began, ended := make(chan struct{}), make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 20*time.Second)
		defer cancel()
		_, err := store.ReadValue(ctx, st, func(ctx context.Context, tx pgx.Tx) (struct{}, error) {
			close(began)
			_, err := tx.Exec(ctx, "select pg_sleep(15)")
			return struct{}{}, err
		})
		ended <- err
	}()
	<-began
	from := time.Now()
	st.Close()
	if err := <-ended; err == nil || time.Since(from) > 5*time.Second {
		t.Errorf("the read ended with %v, %s after the store was closed", err, time.Since(from))
	}
}

// A wait behind the service's own status reads says nothing of storage: it is
// refused like a wait for a permit, and does not count against the breaker.
func TestAWaitForTheStatusConnectionIsNoStorageFailure(t *testing.T) {
	req.Covers(t, "ENV-003")
	st, _, _ := statusStore(t, "1")
	b := breaker.New(breaker.Settings{FailureThreshold: 1, Window: time.Minute, OpenFor: time.Minute, HalfOpenProbes: 1}, nil, nil)
	st.WithBreaker(b)
	held, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := store.ReadValue(store.OnStatus(bounded(t)), st, func(ctx context.Context, tx pgx.Tx) (struct{}, error) {
			_, err := tx.Exec(ctx, "select 1")
			close(held)
			<-release
			return struct{}{}, err
		})
		done <- err
	}()
	<-held
	short, cancel := context.WithTimeout(bounded(t), 400*time.Millisecond)
	defer cancel()
	if _, err := st.FreshnessVersions(short); !store.IsDeadline(err) {
		t.Errorf("a read behind another on the one status connection: %v", err)
	}
	if b.State() != breaker.Closed {
		t.Error("the wait opened the breaker")
	}
	close(release)
	if err := <-done; err != nil {
		t.Error(err)
	}
}
