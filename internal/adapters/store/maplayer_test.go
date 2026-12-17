package store

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

func berlinAt(t *testing.T, d, h, m int) time.Time {
	t.Helper()
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	return time.Date(2026, 12, d, h, m, 0, 0, berlin)
}

// frameFreshFor is the bound the caches of these tests are built with:
// db.map_frame_fresh_for's default.
const frameFreshFor = time.Minute

var frameCounts = map[string]roads.SituationCounts{"A1": {Jams: 1}}

// A frame read once its hour had ended answers from then on; the frame of
// the hour it was read in answers for frameFreshFor after its read. Every
// frame before the Berlin day of now is dropped when a frame is kept, all
// of them at midnight exactly.
func TestFrameCacheKeepsSettledFramesOfToday(t *testing.T) {
	c := frameCache{freshFor: frameFreshFor}
	if _, ok := c.get("x", berlinAt(t, 5, 3, 20)); ok {
		t.Fatal("an empty cache answered")
	}
	now := berlinAt(t, 5, 3, 20)
	c.put("current", berlinAt(t, 5, 3, 0), now, frameCounts)
	if _, ok := c.get("current", now.Add(frameFreshFor-time.Nanosecond)); !ok {
		t.Error("the current hour's frame did not answer inside its bound")
	}
	if _, ok := c.get("current", now.Add(frameFreshFor)); ok {
		t.Error("the current hour's frame answered past its bound")
	}
	// Just before the hour it was read in began: settled.
	c.put("settled", berlinAt(t, 5, 3, 0).Add(-time.Nanosecond), now, frameCounts)
	c.put("first", berlinAt(t, 5, 0, 0), now, frameCounts)
	if got, ok := c.get("settled", now.Add(time.Hour)); !ok || got["A1"] != frameCounts["A1"] {
		t.Errorf("settled: %v %v", got, ok)
	}
	// Yesterday's last hour, kept from yesterday's now, is dropped by today's
	// next put; today's first hour stays.
	c.put("yesterday", berlinAt(t, 4, 23, 0), berlinAt(t, 5, 0, 30), frameCounts)
	if _, ok := c.get("yesterday", now); !ok {
		t.Fatal("yesterday's frame was not kept at its own day's end")
	}
	c.put("today", berlinAt(t, 5, 1, 0), now, frameCounts)
	if _, ok := c.get("yesterday", now); ok {
		t.Error("yesterday's frame stayed")
	}
	if _, ok := c.get("first", now); !ok {
		t.Error("today's first hour was dropped")
	}
	// At midnight exactly no hour is on offer: every frame is dropped but
	// the one put.
	c.put("late", berlinAt(t, 5, 23, 0), berlinAt(t, 6, 0, 0), frameCounts)
	if _, ok := c.get("today", now); ok {
		t.Error("a frame stayed with no hour on offer")
	}
	if _, ok := c.get("late", berlinAt(t, 6, 0, 0)); !ok {
		t.Error("the frame put was dropped")
	}
}

// inFlight waits, at most two seconds, until c has one read in flight.
func inFlight(t *testing.T, c *frameCache) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		c.mu.Lock()
		n := len(c.flights)
		c.mu.Unlock()
		if n == 1 {
			return
		}
	}
	t.Fatal("no read in flight after 2 s")
}

// within takes the next value of ch, failing the test after two seconds,
// so a caller left waiting fails fast rather than hanging the run.
func within[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(2 * time.Second):
		t.Fatalf("%s: still waiting after 2 s", what)
	}
	var zero T
	return zero
}

// Concurrent misses of one frame read it once; the current hour's frame is
// read again only past its bound.
func TestFrameCacheReadsAFrameOnceAtATime(t *testing.T) {
	c := frameCache{freshFor: frameFreshFor}
	var mu sync.Mutex
	clock := berlinAt(t, 5, 3, 20)
	now := func() time.Time { mu.Lock(); defer mu.Unlock(); return clock }
	var reads atomic.Int32
	release := make(chan struct{})
	read := func(context.Context) (map[string]roads.SituationCounts, error) {
		reads.Add(1)
		<-release
		return frameCounts, nil
	}
	at := berlinAt(t, 5, 3, 0)
	errs := make(chan error, 4)
	for range 4 {
		go func() {
			got, err := c.frame(context.Background(), "k", at, now, read)
			if err == nil && got["A1"] != frameCounts["A1"] {
				err = errors.New("another frame")
			}
			errs <- err
		}()
	}
	inFlight(t, &c)
	time.Sleep(10 * time.Millisecond)
	close(release)
	for range 4 {
		if err := within(t, errs, "a caller"); err != nil {
			t.Error(err)
		}
	}
	if n := reads.Load(); n != 1 {
		t.Fatalf("%d reads of one frame", n)
	}
	// Inside the bound: no read; past it: one more.
	mu.Lock()
	clock = clock.Add(frameFreshFor - time.Second)
	mu.Unlock()
	if _, err := c.frame(context.Background(), "k", at, now, read); err != nil || reads.Load() != 1 {
		t.Errorf("inside the bound: %v after %d reads", err, reads.Load())
	}
	mu.Lock()
	clock = clock.Add(time.Second)
	mu.Unlock()
	if _, err := c.frame(context.Background(), "k", at, now, read); err != nil || reads.Load() != 2 {
		t.Errorf("past the bound: %v after %d reads", err, reads.Load())
	}
}

// A read that fails is not kept, and a caller that waited for it reads
// itself; one whose own context ends while it waits stops with it.
func TestFrameCacheWaitersReadWhenTheReadFails(t *testing.T) {
	now := func() time.Time { return berlinAt(t, 5, 3, 20) }
	at := berlinAt(t, 5, 2, 0)
	errRead := errors.New("lost")
	run := func(t *testing.T, wait func(c *frameCache, read func(context.Context) (map[string]roads.SituationCounts, error)) error, want error, reads int32) {
		c := frameCache{freshFor: frameFreshFor}
		release := make(chan struct{})
		var n atomic.Int32
		read := func(context.Context) (map[string]roads.SituationCounts, error) {
			if n.Add(1) == 1 {
				<-release
				return nil, errRead
			}
			return frameCounts, nil
		}
		first := make(chan error, 1)
		go func() { _, err := c.frame(context.Background(), "k", at, now, read); first <- err }()
		inFlight(t, &c)
		waited := make(chan error, 1)
		go func() { waited <- wait(&c, read) }()
		time.Sleep(10 * time.Millisecond)
		close(release)
		if err := within(t, first, "the failed read"); !errors.Is(err, errRead) {
			t.Errorf("the failed read: %v", err)
		}
		if err := within(t, waited, "the waiter"); !errors.Is(err, want) || n.Load() != reads {
			t.Errorf("the waiter: %v after %d reads", err, n.Load())
		}
		if _, ok := c.get("k", now()); ok != (reads == 2) {
			t.Errorf("kept %v", ok)
		}
	}
	t.Run("reads itself", func(t *testing.T) {
		run(t, func(c *frameCache, read func(context.Context) (map[string]roads.SituationCounts, error)) error {
			_, err := c.frame(context.Background(), "k", at, now, read)
			return err
		}, nil, 2)
	})
	t.Run("ended while waiting", func(t *testing.T) {
		run(t, func(c *frameCache, read func(context.Context) (map[string]roads.SituationCounts, error)) error {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			c.mu.Lock()
			f := c.flights["k"]
			c.mu.Unlock()
			_, err := c.frame(ctx, "k", at, now, read)
			select {
			case <-f.done:
				return errors.New("returned only once the read ended")
			default:
				return err
			}
		}, context.Canceled, 1)
	})
	t.Run("ended by the failure", func(t *testing.T) {
		run(t, func(c *frameCache, read func(context.Context) (map[string]roads.SituationCounts, error)) error {
			ctx, cancel := context.WithCancel(context.Background())
			// Ends after the failed read was taken up: the waiter sees the
			// failure with its own context ended, whichever comes first.
			c.mu.Lock()
			f := c.flights["k"]
			c.mu.Unlock()
			go func() { <-f.done; cancel() }()
			_, err := c.frame(ctx, "k", at, now, func(ctx context.Context) (map[string]roads.SituationCounts, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			})
			return err
		}, context.Canceled, 1)
	})
}

// The live map's lines answer as long as the road shapes they are kept with.
func TestTheMapLinesAnswerAsLongAsTheRoadShapes(t *testing.T) {
	s := (&Store{nowFn: time.Now}).WithRoadSnapshot(time.Minute, time.Hour)
	if s.mapLines.staleFor != time.Hour || s.mapLines.staleFor != s.roads.staleFor {
		t.Errorf("lines answer %v, the shapes %v", s.mapLines.staleFor, s.roads.staleFor)
	}
}

// The current hour's frame answers for the cache's own bound
// (db.map_frame_fresh_for), whatever it is set to.
func TestFrameCacheKeepsTheCurrentFrameForItsBound(t *testing.T) {
	c := frameCache{freshFor: 10 * time.Second}
	now := berlinAt(t, 5, 3, 20)
	c.put("current", berlinAt(t, 5, 3, 0), now, frameCounts)
	if _, ok := c.get("current", now.Add(10*time.Second-time.Nanosecond)); !ok {
		t.Error("the frame did not answer inside its bound")
	}
	if _, ok := c.get("current", now.Add(10*time.Second)); ok {
		t.Error("the frame answered past its bound of 10s")
	}
}
