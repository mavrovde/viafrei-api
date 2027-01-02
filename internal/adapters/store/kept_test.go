package store

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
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

// keptHeld registers key with read and lets one step read it, as a first
// request and the keeper's next tick do.
func keptHeld(t *testing.T, k *kept[int], key string, read func(context.Context) (int, error)) {
	t.Helper()
	if _, _, ok := k.lookup(key, read, false); ok {
		t.Fatalf("%s answered before any read", key)
	}
	k.step(context.Background(), 10*time.Second)
	if _, _, ok := k.lookup(key, read, false); !ok {
		t.Fatalf("%s not held after a step", key)
	}
}

func TestKeptWarmUsesItsOwnTimeoutNotTheRequests(t *testing.T) {
	k, _, _ := newTestKept(t)
	var calls atomic.Int32
	// A read slower than a request's deadline (2 s on prod) but inside the
	// keeper's (400 ms here, 120 ms read): the lap warms it.
	cold := warmKeys(context.Background(), k, map[string]func(context.Context) (int, error){"05": slowRead(7, 120*time.Millisecond, &calls)})
	if len(cold) != 0 {
		t.Fatalf("cold after the lap: %v", cold)
	}
	v, _, ok := k.lookup("05", slowRead(0, time.Hour, &calls), false)
	if !ok || v != 7 || calls.Load() != 1 {
		t.Fatalf("after the lap: %d, %t, %d reads; want 7 from the lap's one read", v, ok, calls.Load())
	}
}

func TestKeptRefreshPastItsTimeoutFailsAndIsLogged(t *testing.T) {
	k, _, buf := newTestKept(t)
	var calls atomic.Int32
	cold := warmKeys(context.Background(), k, map[string]func(context.Context) (int, error){"06": slowRead(1, 2*time.Second, &calls)})
	if len(cold) != 1 {
		t.Fatalf("a read past the keeper's timeout warmed: %v", cold)
	}
	if !strings.Contains(buf.String(), `msg="kept: refresh failed"`) || !strings.Contains(buf.String(), "served_age_s=-1") {
		t.Fatalf("no failed line: %q", buf.String())
	}
}

func TestKeptUnheldKeyAnswersNothingAndIsReadByTheNextStep(t *testing.T) {
	k, _, _ := newTestKept(t)
	var calls atomic.Int32
	read := slowRead(4, time.Millisecond, &calls)
	if _, _, ok := k.lookup("09", read, false); ok || calls.Load() != 0 {
		t.Fatalf("an unheld key: answered %t, %d reads; want none, the request reads live", ok, calls.Load())
	}
	k.step(context.Background(), 10*time.Second)
	if v, _, ok := k.lookup("09", read, false); !ok || v != 4 || calls.Load() != 1 {
		t.Fatalf("after a step: %d, %t, %d reads", v, ok, calls.Load())
	}
}

func TestKeptDueKeyIsReadAgainAtTheNextStepWhateverItsAge(t *testing.T) {
	k, _, _ := newTestKept(t)
	var calls atomic.Int32
	read := func(context.Context) (int, error) { calls.Add(1); return int(calls.Load()), nil }
	keptHeld(t, k, "10", read)
	k.step(context.Background(), 10*time.Second)
	if calls.Load() != 1 {
		t.Fatalf("a young key was read again: %d reads", calls.Load())
	}
	k.lookup("10", read, true)
	k.step(context.Background(), 10*time.Second)
	if v, _, _ := k.lookup("10", read, false); v != 2 {
		t.Fatalf("a due key: %d, want the second read", v)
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
	keptHeld(t, k, "08", read)
	ok = false
	c.add(60 * time.Second)
	k.step(context.Background(), 10*time.Second)
	v, at, has := k.lookup("08", read, false)
	if !has || v != 3 {
		t.Fatalf("after a failed refresh: %d, %t; want the last good answer", v, has)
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

func TestKeptPastStaleForAnswersNothingAndIsDropped(t *testing.T) {
	k, c, buf := newTestKept(t)
	fail := false
	read := func(context.Context) (int, error) {
		if fail {
			return 0, errors.New("down")
		}
		return 1, nil
	}
	keptHeld(t, k, "02", read)
	fail = true
	c.add(keptTestSet.staleFor)
	if _, _, ok := k.lookup("02", read, false); ok {
		t.Fatal("an answer staleFor old was served")
	}
	k.step(context.Background(), 10*time.Second)
	if !strings.Contains(buf.String(), `msg="kept: dropped stale"`) {
		t.Fatalf("no dropped-stale line: %q", buf.String())
	}
}

func TestKeptIdleKeyIsNotRefreshed(t *testing.T) {
	k, c, buf := newTestKept(t)
	var calls atomic.Int32
	read := func(context.Context) (int, error) { calls.Add(1); return 1, nil }
	keptHeld(t, k, "11", read)
	c.add(keptTestSet.idle)
	k.step(context.Background(), 10*time.Second)
	if calls.Load() != 1 {
		t.Fatalf("an idle key was read again: %d reads", calls.Load())
	}
	if !strings.Contains(buf.String(), `msg="kept: dropped idle"`) {
		t.Fatalf("no dropped-idle line: %q", buf.String())
	}
	if _, _, ok := k.lookup("11", read, false); ok {
		t.Fatal("a dropped key answered")
	}
}

func TestKeptDueKeyIsRefreshedAndLaggingIsLogged(t *testing.T) {
	k, c, buf := newTestKept(t)
	var calls atomic.Int32
	read := func(context.Context) (int, error) { calls.Add(1); return int(calls.Load()), nil }
	keptHeld(t, k, "12", read)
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

func TestKeptWarmNamesTheKeysItCouldNotWarm(t *testing.T) {
	k, _, _ := newTestKept(t)
	var calls atomic.Int32
	cold := warmKeys(context.Background(), k, map[string]func(context.Context) (int, error){
		"a": slowRead(1, time.Millisecond, &calls),
		"b": func(context.Context) (int, error) { return 0, errors.New("refused") },
	})
	if len(cold) != 1 || cold[0] != "b" {
		t.Fatalf("cold: %v, want [b]", cold)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cold = warmKeys(ctx, k, map[string]func(context.Context) (int, error){"c": slowRead(1, time.Millisecond, &calls)})
	// b, registered and still unread, is cold too: the lap names every key
	// without an answer.
	if !slices.Equal(cold, []string{"b", "c"}) {
		t.Fatalf("cold after the deadline: %v, want [b c]", cold)
	}
}

// The lap waits for a read the keeper's step already has in flight: the key
// is not read twice, and not named cold while that read runs (#365, the first
// prod lap of 2.2.4). A lap whose time ends first names it cold.
func TestKeptWarmWaitsForTheStepsReadInFlight(t *testing.T) {
	for _, c := range []struct {
		name string
		lap  time.Duration
		cold []string
	}{{"the read answers first", time.Second, nil}, {"the lap ends first", 20 * time.Millisecond, []string{"06"}}} {
		t.Run(c.name, func(t *testing.T) {
			k, _, _ := newTestKept(t)
			var calls atomic.Int32
			k.lookup("06", slowRead(6, 150*time.Millisecond, &calls), false)
			stepped := make(chan struct{})
			go func() { k.step(context.Background(), 10*time.Second); close(stepped) }()
			for calls.Load() == 0 {
				time.Sleep(time.Millisecond)
			}
			ctx, cancel := context.WithTimeout(context.Background(), c.lap)
			defer cancel()
			if cold := k.warm(ctx); !slices.Equal(cold, c.cold) {
				t.Fatalf("cold %v, want %v", cold, c.cold)
			}
			<-stepped
			if calls.Load() != 1 {
				t.Fatalf("%d reads of the key, want the step's one", calls.Load())
			}
		})
	}
}

func TestKeptKeepStepsEveryTickUntilItsContextEnds(t *testing.T) {
	k, _, _ := newTestKept(t)
	var calls atomic.Int32
	k.lookup("13", func(context.Context) (int, error) { calls.Add(1); return 1, nil }, false)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { k.keep(ctx, time.Millisecond); close(done) }()
	for calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
}

func TestKeptRefreshOfAKeyNotHeldOrInFlightReadsNothing(t *testing.T) {
	k, _, buf := newTestKept(t)
	k.refresh(context.Background(), "nobody")
	var calls atomic.Int32
	k.lookup("14", func(context.Context) (int, error) { calls.Add(1); return 1, nil }, false)
	k.entries["14"].flight = make(chan struct{})
	k.refresh(context.Background(), "14")
	if calls.Load() != 0 || buf.String() != "" {
		t.Fatalf("read %d times, logged %q; want nothing", calls.Load(), buf.String())
	}
}

func TestKeptStepStopsWhenItsContextEnds(t *testing.T) {
	k, _, _ := newTestKept(t)
	var calls atomic.Int32
	k.lookup("15", func(context.Context) (int, error) { calls.Add(1); return 1, nil }, false)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	k.step(ctx, 10*time.Second)
	if calls.Load() != 0 {
		t.Fatalf("a step after its context ended read %d times", calls.Load())
	}
}

// stamped is an answer that carries its own read instant.
type stamped struct{ at time.Time }

func (s stamped) readAt() time.Time { return s.at }

// A kept answer's instant is the one its read filtered at, not the one its
// refresh started at: a read whose clock moved on between the two answers
// as of the later (#365 review, Should 3).
func TestKeptAnswerIsAsOfItsOwnReadInstant(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 3, 18, 0, 0, 0, time.UTC)}
	k := newKept[stamped]("test", keptTestSet, c.now, nil)
	start := c.now()
	read := func(context.Context) (stamped, error) {
		c.add(700 * time.Millisecond) // a cold shapes read before the rows
		return stamped{at: c.now()}, nil
	}
	k.lookup("09", read, false)
	k.step(context.Background(), 10*time.Second)
	_, at, ok := k.lookup("09", read, false)
	if !ok || !at.Equal(start.Add(700*time.Millisecond)) {
		t.Fatalf("kept as of %v (held %t), want the read's own %v, not the refresh start %v", at, ok, start.Add(700*time.Millisecond), start)
	}
	// A value without its instant is kept as of the read's start, and
	// answers: never as of the zero instant, stale at once.
	k.lookup("10", func(context.Context) (stamped, error) { return stamped{}, nil }, false)
	k.step(context.Background(), 10*time.Second)
	if _, at, ok := k.lookup("10", read, false); !ok || at.IsZero() {
		t.Fatalf("a value without its instant: kept as of %v (held %t)", at, ok)
	}
}

// warmKeys registers each key of keys with its read, as a first request
// does, and runs the start lap over them.
func warmKeys[V any](ctx context.Context, k *kept[V], keys map[string]func(context.Context) (V, error)) []string {
	for key, read := range keys {
		k.lookup(key, read, false)
	}
	return k.warm(ctx)
}

// #402: the keepers of a store share their read slots: with every slot
// taken, another keeper's read waits for one, and no more reads run at once
// than there are slots; a read whose step ends while it waits is not made.
func TestKeptReadsWaitForTheKeepersSharedSlots(t *testing.T) {
	set := keptTestSet
	set.slots = make(chan struct{}, 1)
	c := &clock{t: time.Date(2026, 12, 3, 17, 0, 0, 0, time.UTC)}
	log := slog.New(slog.NewTextHandler(&syncBuf{}, nil))
	a, b := newKept[int]("a", set, c.now, log), newKept[int]("b", set, c.now, log)
	var running, most atomic.Int32
	read := func(n int) func(context.Context) (int, error) {
		return func(context.Context) (int, error) {
			now := running.Add(1)
			for m := most.Load(); now > m && !most.CompareAndSwap(m, now); m = most.Load() {
			}
			time.Sleep(30 * time.Millisecond)
			running.Add(-1)
			return n, nil
		}
	}
	a.lookup("x", read(1), false)
	b.lookup("y", read(2), false)
	done := make(chan struct{})
	go func() { a.step(context.Background(), 10*time.Second); done <- struct{}{} }()
	go func() { b.step(context.Background(), 10*time.Second); done <- struct{}{} }()
	<-done
	<-done
	if most.Load() != 1 {
		t.Fatalf("%d reads at once, want the one slot's", most.Load())
	}
	for _, k := range []*kept[int]{a, b} {
		if _, _, ok := k.lookup(map[*kept[int]]string{a: "x", b: "y"}[k], nil, false); !ok {
			t.Fatalf("%s: not read after its slot", k.name)
		}
	}
	// A step that ends while its read waits for a slot reads nothing, and the
	// key is read by a later step.
	set.slots <- struct{}{}
	var calls atomic.Int32
	cold := newKept[int]("c", set, c.now, log)
	cold.lookup("z", slowRead(3, 0, &calls), false)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	cold.step(ctx, 10*time.Second)
	if calls.Load() != 0 {
		t.Fatal("a read ran without a slot")
	}
	<-set.slots
	cold.step(context.Background(), 10*time.Second)
	if _, _, ok := cold.lookup("z", nil, false); !ok || calls.Load() != 1 {
		t.Fatalf("not read once a slot was free: %t, %d reads", ok, calls.Load())
	}
}

// Every keeper of a store shares one set of the configured number of
// slots (db.kept_reads_at_once); fewer than one runs one.
func TestTheStoresKeepersShareTheirSlots(t *testing.T) {
	s := keptStore(time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC))
	if s.landKept.kept.set.slots == nil || cap(s.landKept.kept.set.slots) != 2 ||
		s.provKept.set.slots != s.landKept.kept.set.slots || s.exitsKept.set.slots != s.landKept.kept.set.slots {
		t.Fatal("the keepers do not share one set of slots")
	}
	if three := (&Store{}).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 3); cap(three.motorwaysKept.set.slots) != 3 {
		t.Fatalf("%d slots, want the 3 configured", cap(three.motorwaysKept.set.slots))
	}
	if none := (&Store{}).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 0); cap(none.alertsKept.set.slots) != 1 {
		t.Fatalf("%d slots for 0 configured, want 1", cap(none.alertsKept.set.slots))
	}
}

// A kept read that panics fails its refresh, logged as an error with the
// panic and its stack; the keeper goes on and the last good answer is
// served. The keeper's goroutine is no request's: left there, the panic
// would end the process. A read's panic reaches the keeper as ReadValue
// raises it again (a ReadPanic), or as itself.
func TestKeptRefreshThatPanicsFailsAndIsLogged(t *testing.T) {
	for name, raised := range map[string]any{"a read's": &ReadPanic{Value: "index out of range [2] with length 0", Stack: []byte("collate.go:249")}, "its own": "index out of range [2] with length 0"} {
		k, c, buf := newTestKept(t)
		ok := true
		read := func(context.Context) (int, error) {
			if ok {
				return 3, nil
			}
			panic(raised)
		}
		keptHeld(t, k, "08", read)
		ok = false
		c.add(60 * time.Second)
		k.step(context.Background(), 10*time.Second)
		if v, _, has := k.lookup("08", read, false); !has || v != 3 {
			t.Fatalf("%s panic: %d, %t; want the last good answer", name, v, has)
		}
		line := buf.String()
		for _, want := range []string{`level=ERROR msg="kept: refresh panicked"`, "read=test", "key=08", "served_age_s=60", `panic="index out of range [2] with length 0"`, "stack="} {
			if !strings.Contains(line, want) {
				t.Fatalf("%s panic: log %q lacks %q", name, line, want)
			}
		}
		k.mu.Lock()
		inFlight := k.entries["08"].flight != nil
		k.mu.Unlock()
		if inFlight {
			t.Fatalf("%s panic left the read in flight", name)
		}
	}
}

// A read is due up to its spread before refreshAt, by the part that chance
// picked, so that two instances do not read together for good.
func TestAKeptReadIsDueWithinItsSpread(t *testing.T) {
	if spreadOf(time.Hour, 0) != 0 || spreadOf(time.Hour, 0.5) != 30*time.Minute || spreadOf(0, 0.9) != 0 {
		t.Error("the spread is not the part picked")
	}
	c := &clock{t: time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)}
	set := keptTestSet
	set.refreshAt, set.staleFor, set.spread = time.Hour, 5*time.Hour, 30*time.Minute
	k := newKept[int]("test", set, c.now, nil)
	reads := 0
	k.lookup("a", func(context.Context) (int, error) { reads++; return reads, nil }, false)
	k.step(t.Context(), time.Second)
	e := k.entries["a"]
	if e.early < 0 || e.early >= 30*time.Minute {
		t.Fatalf("early by %v", e.early)
	}
	e.early = 20 * time.Minute
	e.at = c.now()
	c.add(40*time.Minute - time.Second)
	if k.step(t.Context(), time.Second); reads != 1 {
		t.Error("read before it was due")
	}
	c.add(time.Second)
	if k.step(t.Context(), time.Second); reads != 2 {
		t.Error("not read when due")
	}
}

// A read that fails is tried again one tick later, then after twice as long each
// time, up to the most and never more than half its cadence; one that succeeds
// is read at its cadence again. The last answer goes on meanwhile.
func TestAFailedReadIsTriedLessAndLessOften(t *testing.T) {
	const tick = 10 * time.Second
	for _, tc := range []struct {
		name          string
		refresh, most time.Duration
		held          bool
		want          []int
	}{
		{"never read", 2 * time.Hour, 5 * time.Minute, false, []int{0, 1, 3, 7, 15, 31, 61, 91}},
		{"answered before", 2 * time.Hour, 2 * time.Minute, true, []int{0, 1, 3, 7, 15, 27, 39}},
		{"half the cadence", time.Minute, 5 * time.Minute, true, []int{0, 1, 3, 6, 9, 12}},
		{"no wait", 2 * time.Hour, 0, false, []int{0, 1, 2, 3, 4}},
	} {
		c := &clock{t: time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)}
		set := keptTestSet
		set.refreshAt, set.staleFor, set.idle = tc.refresh, 24*time.Hour, 48*time.Hour
		k := newKept[int]("test", set, c.now, nil)
		if tc.most > 0 {
			k.setRetry(tick, tc.most)
		}
		failing, reads := !tc.held, 0
		k.lookup("a", func(context.Context) (int, error) {
			reads++
			// A read begins a little after its tick.
			c.add(3 * time.Millisecond)
			if failing {
				return 0, context.DeadlineExceeded
			}
			return 7, nil
		}, false)
		if tc.held {
			k.step(t.Context(), tick)
			failing = true
			c.add(tc.refresh)
		}
		reads = 0
		begin := c.now()
		var at []int
		for n := 0; len(at) < len(tc.want); n++ {
			c.add(begin.Add(time.Duration(n) * tick).Sub(c.now()))
			before := reads
			if k.step(t.Context(), tick); reads > before {
				at = append(at, n)
			}
			if n > 500 {
				t.Fatalf("%s: read at the ticks %v only", tc.name, at)
			}
		}
		if !slices.Equal(at, tc.want) {
			t.Errorf("%s: read at the ticks %v, want %v", tc.name, at, tc.want)
		}
		if v, _, ok := k.lookup("a", nil, false); ok != tc.held || ok && v != 7 {
			t.Errorf("%s: the last answer is %v, %v", tc.name, v, ok)
		}
		// One good read, and the count begins anew.
		failing = false
		k.refresh(t.Context(), "a")
		if e := k.entries["a"]; e.fails != 0 || !e.wait.IsZero() || !e.has {
			t.Errorf("%s: after a good read %+v", tc.name, e)
		}
	}
}

// Every keeper of a store waits after a read that failed; none without
// WithKeeper.
func TestWithKeptRetryReachesEveryKeeper(t *testing.T) {
	if s := (&Store{}).WithKeptRetry(time.Second, time.Minute); s.landKept != nil {
		t.Fatal("a wait made keepers")
	}
	s := (&Store{nowFn: time.Now}).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2).WithKeptRetry(time.Second, time.Minute)
	if set := s.nowKept.set; set.retryFirst != time.Second || set.retryMost != time.Minute {
		t.Errorf("without an index: %+v", set)
	}
	s = (&Store{nowFn: time.Now}).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2).WithMotorwayKeeper(5*time.Minute, 10*time.Minute).
		WithIndexKeeper(IndexKeeper{RefreshAt: time.Hour, MaxBytes: 1}).WithKeptRetry(time.Second, time.Minute)
	for name, set := range map[string]keptSettings{"land": s.landKept.kept.set, "stops": s.stopsKept.set, "motorway": s.motorwayKept.set, "index": s.indexKept.set} {
		if set.retryFirst != time.Second || set.retryMost != time.Minute {
			t.Errorf("%s: %+v", name, set)
		}
	}
}

// A request's own read that failed is noted once, rests as long as a failed
// read of the keeper, and is a first failure again when it was due; where
// nothing can be noted every failure is a first.
func TestAFailedReadOfARequestRestsAsTheKeepersDo(t *testing.T) {
	k, c, _ := newTestKept(t)
	k.setRetry(10*time.Second, time.Minute)
	if !k.failed("a") || k.resting("a") {
		t.Error("a key nobody asked rests")
	}
	k.lookup("a", func(context.Context) (int, error) { return 1, nil }, false)
	if k.resting("a") || !k.failed("a") || !k.resting("a") || k.failed("a") {
		t.Error("the first failure is not noted once")
	}
	c.add(5 * time.Second)
	if k.resting("a") || !k.failed("a") {
		t.Error("the read is not due after its rest")
	}
	c.add(5 * time.Second)
	if !k.resting("a") {
		t.Error("the second failure does not rest longer")
	}
	var none *kept[int]
	if none.resting("a") || !none.failed("a") {
		t.Error("without a keeper something rests")
	}
}
