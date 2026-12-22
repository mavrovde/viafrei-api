package features_test

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
)

var quiet = slog.New(slog.DiscardHandler)

// atOnce bounds the reads that run together; 0, and more than there are,
// run all of them.
func TestSideBySideRunsAtMostAtOnceReads(t *testing.T) {
	for _, c := range []struct {
		atOnce int
		most   int32
	}{{1, 1}, {2, 2}, {0, 5}, {9, 5}} {
		synctest.Test(t, func(t *testing.T) {
			var running, most, done atomic.Int32
			read := features.SideRead{Name: "read", Read: func(context.Context) error {
				n := running.Add(1)
				for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
				}
				time.Sleep(time.Second)
				running.Add(-1)
				done.Add(1)
				return nil
			}}
			if err := features.SideBySide(t.Context(), quiet, "a", c.atOnce, read, read, read, read, read); err != nil {
				t.Fatal(err)
			}
			if most.Load() != c.most || done.Load() != 5 {
				t.Errorf("at once %d: %d together of %d read, want %d of 5", c.atOnce, most.Load(), done.Load(), c.most)
			}
		})
	}
}

// waits is a read that ends after d with err, or at once with its ctx's
// error when it is cancelled.
func waits(d time.Duration, err error) features.SideRead {
	return features.SideRead{Name: "waits", Read: func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d):
			return err
		}
	}}
}

// A failure ends the reads after it at once and none before it: an earlier
// read's failure is still the answer's.
func TestAFailureEndsOnlyTheReadsAfterIt(t *testing.T) {
	first, second := errors.New("first"), errors.New("second")
	for name, c := range map[string]struct {
		reads []features.SideRead
		want  error
		took  time.Duration
	}{
		"the later one ends":              {[]features.SideRead{waits(time.Second, first), waits(time.Hour, nil)}, first, time.Second},
		"the earlier one runs on":         {[]features.SideRead{waits(time.Minute, nil), waits(time.Second, second)}, second, time.Minute},
		"the earlier one's failure leads": {[]features.SideRead{waits(time.Minute, first), waits(time.Second, second), waits(time.Hour, nil)}, first, time.Minute},
	} {
		synctest.Test(t, func(t *testing.T) {
			start := time.Now()
			err := features.SideBySide(t.Context(), quiet, "a", 0, c.reads...)
			if took := time.Since(start); !errors.Is(err, c.want) || took != c.took {
				t.Errorf("%s: %v after %v, want %v after %v", name, err, took, c.want, c.took)
			}
		})
	}
}

// A read cancelled while it waits for its turn is not read.
func TestAReadCancelledBeforeItsTurnIsNotRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		var read atomic.Int32
		r := features.SideRead{Name: "read", Read: func(ctx context.Context) error {
			read.Add(1)
			<-ctx.Done()
			// It keeps its turn until the reads waiting have seen the end too.
			time.Sleep(time.Second)
			return ctx.Err()
		}}
		time.AfterFunc(time.Second, cancel)
		if err := features.SideBySide(ctx, quiet, "a", 1, r, r, r); !errors.Is(err, context.Canceled) || read.Load() != 1 {
			t.Errorf("%v, %d reads", err, read.Load())
		}
	})
}

// A read of a request that has ended begins nothing, though its turn is
// free: every one answers the request's error.
func TestAReadOfAnEndedRequestBeginsNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var read atomic.Int32
	reads := make([]features.SideRead, 64) // turn and end both ready: a race either way for each
	for i := range reads {
		reads[i] = features.SideRead{Name: "read", Read: func(context.Context) error {
			read.Add(1)
			return nil
		}}
	}
	if err := features.SideBySide(ctx, quiet, "a", 0, reads...); !errors.Is(err, context.Canceled) || read.Load() != 0 {
		t.Errorf("%v, %d reads", err, read.Load())
	}
}

// A read's panic ends the reads after it and is raised on the caller's
// goroutine.
func TestAPanicOfASideReadIsTheCallers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		defer func() {
			p, ok := recover().(*features.PartPanic)
			if !ok || p.Value != "boom" || time.Since(start) != time.Second {
				t.Errorf("recovered %v after %v", p, time.Since(start))
			}
		}()
		_ = features.SideBySide(t.Context(), quiet, "a", 0, features.SideRead{Name: "panics", Read: func(context.Context) error {
			time.Sleep(time.Second)
			panic("boom")
		}}, waits(time.Hour, nil))
	})
}
