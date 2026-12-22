package features

import (
	"context"
	"errors"
	"testing"
)

// TestAReadOfAnEndedRequestBeginsNothing: begun runs its read for a request
// that is live and hands its answer on; for one that has ended it reads
// nothing and answers the request's error.
func TestAReadOfAnEndedRequestBeginsNothing(t *testing.T) {
	calls, want := 0, errors.New("the read's own")
	read := begun(func(context.Context) error {
		calls++
		return want
	})
	if err := read(context.Background()); !errors.Is(err, want) || calls != 1 {
		t.Errorf("a live request: %v after %d reads", err, calls)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := read(ctx); !errors.Is(err, context.Canceled) || calls != 1 {
		t.Errorf("an ended request: %v after %d reads", err, calls)
	}
}
