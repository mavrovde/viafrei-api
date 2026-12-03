package store

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// clock is a settable now for the keeper's tests.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// syncBuf is a log buffer safe for the keeper's goroutines.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

var keptTestSet = keptSettings{refreshAt: 48 * time.Second, staleFor: 5 * time.Minute, idle: time.Hour, timeout: 400 * time.Millisecond}

func newTestKept(t *testing.T) (*kept[int], *clock, *syncBuf) {
	t.Helper()
	c := &clock{t: time.Date(2026, 12, 3, 17, 0, 0, 0, time.UTC)}
	buf := &syncBuf{}
	return newKept[int]("test", keptTestSet, c.now, slog.New(slog.NewTextHandler(buf, nil))), c, buf
}

// slowRead answers n after d, or the context's error first.
func slowRead(n int, d time.Duration, calls *atomic.Int32) func(context.Context) (int, error) {
	return func(ctx context.Context) (int, error) {
		calls.Add(1)
		select {
		case <-time.After(d):
			return n, nil
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
}

func TestKeptWarmUsesItsOwnTimeoutNotTheRequests(t *testing.T) {
	k, _, _ := newTestKept(t)
	var calls atomic.Int32
	// A read slower than a request's deadline (50 ms here, the API's 2 s) but
	// inside the keeper's (400 ms here, keep_timeout): the lap warms it.
	cold := k.warm(context.Background(), map[string]func(context.Context) (int, error){"05": slowRead(7, 120*time.Millisecond, &calls)})
	if len(cold) != 0 {
		t.Fatalf("cold after the lap: %v", cold)
	}
	req, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	v, _, err := k.get(req, "05", slowRead(0, time.Hour, &calls))
	if err != nil || v != 7 {
		t.Fatalf("a request after the lap: %d, %v", v, err)
	}
	if calls.Load() != 1 {
		t.Fatalf("reads: %d, want the lap's one", calls.Load())
	}
}

func TestKeptUnkeptKeyReadsLiveUnderTheRequestDeadline(t *testing.T) {
	k, _, _ := newTestKept(t)
	var calls atomic.Int32
	req, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, _, err := k.get(req, "09", slowRead(1, 120*time.Millisecond, &calls))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("an unkept key slower than the request: %v, want the request's deadline", err)
	}
}

func TestKeptFailedRefreshKeepsTheLastGoodAndLogsIt(t *testing.T) {
	k, c, buf := newTestKept(t)
	ok := true
	read := func(context.Context) (int, error) {
		if ok {
			return 3, nil
		}
		return 0, errors.New("storage refused")
	}
	if _, _, err := k.get(context.Background(), "08", read); err != nil {
		t.Fatal(err)
	}
	ok = false
	c.add(60 * time.Second)
	k.step(context.Background(), 10*time.Second)
	v, at, err := k.get(context.Background(), "08", read)
	if err != nil || v != 3 {
		t.Fatalf("after a failed refresh: %d, %v; want the last good answer", v, err)
	}
	if c.now().Sub(at) != 60*time.Second {
		t.Fatalf("served age %v, want the answer's own 60 s", c.now().Sub(at))
	}
	line := buf.String()
	for _, want := range []string{`msg="kept: refresh failed"`, "read=test", "key=08", "served_age_s=60", `err="storage refused"`, "took_ms="} {
		if !strings.Contains(line, want) {
			t.Fatalf("log %q lacks %q", line, want)
		}
	}
}

func TestKeptPastStaleForReadsLive(t *testing.T) {
	k, c, buf := newTestKept(t)
	var calls atomic.Int32
	n := 1
	read := func(context.Context) (int, error) { calls.Add(1); return n, nil }
	if _, _, err := k.get(context.Background(), "01", read); err != nil {
		t.Fatal(err)
	}
	n = 2
	c.add(keptTestSet.staleFor)
	v, _, err := k.get(context.Background(), "01", read)
	if err != nil || v != 2 || calls.Load() != 2 {
		t.Fatalf("past staleFor: %d (%d reads), %v; want a live read", v, calls.Load(), err)
	}
	// The keeper drops a stale entry it could not renew, and says so.
	k2, c2, buf2 := newTestKept(t)
	fail := false
	r2 := func(context.Context) (int, error) {
		if fail {
			return 0, errors.New("down")
		}
		return 1, nil
	}
	if _, _, err := k2.get(context.Background(), "02", r2); err != nil {
		t.Fatal(err)
	}
	fail = true
	c2.add(keptTestSet.staleFor)
	k2.step(context.Background(), 10*time.Second)
	if !strings.Contains(buf2.String(), `msg="kept: dropped stale"`) {
		t.Fatalf("no dropped-stale line: %q", buf2.String())
	}
	_ = buf
}

func TestKeptIdleKeyIsNotRefreshed(t *testing.T) {
	k, c, buf := newTestKept(t)
	var calls atomic.Int32
	read := func(context.Context) (int, error) { calls.Add(1); return 1, nil }
	if _, _, err := k.get(context.Background(), "11", read); err != nil {
		t.Fatal(err)
	}
	c.add(keptTestSet.idle)
	k.step(context.Background(), 10*time.Second)
	if calls.Load() != 1 {
		t.Fatalf("an idle key was read again: %d reads", calls.Load())
	}
	if !strings.Contains(buf.String(), `msg="kept: dropped idle"`) {
		t.Fatalf("no dropped-idle line: %q", buf.String())
	}
}

func TestKeptDueKeyIsRefreshedAndLaggingIsLogged(t *testing.T) {
	k, c, buf := newTestKept(t)
	var calls atomic.Int32
	read := func(context.Context) (int, error) { calls.Add(1); return int(calls.Load()), nil }
	if _, _, err := k.get(context.Background(), "12", read); err != nil {
		t.Fatal(err)
	}
	c.add(keptTestSet.refreshAt)
	k.step(context.Background(), 10*time.Second)
	if calls.Load() != 2 || strings.Contains(buf.String(), "lagging") {
		t.Fatalf("on time: %d reads, log %q", calls.Load(), buf.String())
	}
	c.add(keptTestSet.refreshAt + 30*time.Second)
	k.step(context.Background(), 10*time.Second)
	if !strings.Contains(buf.String(), `msg="kept: refresh lagging"`) || !strings.Contains(buf.String(), "behind_s=30") {
		t.Fatalf("no lagging line: %q", buf.String())
	}
	if !strings.Contains(buf.String(), `msg="kept: refreshed"`) {
		t.Fatalf("no refreshed line: %q", buf.String())
	}
}

func TestKeptConcurrentRequestsShareOneRead(t *testing.T) {
	k, _, _ := newTestKept(t)
	var calls atomic.Int32
	read := slowRead(5, 60*time.Millisecond, &calls)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Go(func() {
			v, _, err := k.get(context.Background(), "03", read)
			if err == nil && v != 5 {
				err = errors.New("wrong value")
			}
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("reads: %d, want one shared", calls.Load())
	}
}

func TestKeptWarmNamesTheKeysItCouldNotWarm(t *testing.T) {
	k, _, _ := newTestKept(t)
	var calls atomic.Int32
	cold := k.warm(context.Background(), map[string]func(context.Context) (int, error){
		"a": slowRead(1, time.Millisecond, &calls),
		"b": func(context.Context) (int, error) { return 0, errors.New("refused") },
	})
	if len(cold) != 1 || cold[0] != "b" {
		t.Fatalf("cold: %v, want [b]", cold)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cold = k.warm(ctx, map[string]func(context.Context) (int, error){"c": slowRead(1, time.Millisecond, &calls)})
	if len(cold) != 1 || cold[0] != "c" {
		t.Fatalf("cold after the deadline: %v, want [c]", cold)
	}
}
