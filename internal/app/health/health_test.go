package health_test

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

	"github.com/mavrovde/viafrei-api/internal/app/health"
	"github.com/mavrovde/viafrei-api/internal/domain/service"
	"github.com/mavrovde/viafrei-api/internal/testkit/pace"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

type reader struct {
	version string
	err     error
	delay   time.Duration
}

func (r reader) ContractVersion(ctx context.Context) (string, error) {
	select {
	case <-time.After(r.delay):
		return r.version, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

var want = service.ContractVersion{Major: 0, Minor: 1}

func TestReadyWhenStorageAnswersACompatibleContract(t *testing.T) {
	req.Covers(t, "FR-SVC-004")
	r := health.NewChecker(reader{version: "0.2"}, want, time.Second).Check(context.Background())
	if !r.Ready || r.Checks[health.CheckStorage] != health.Pass || r.Checks[health.CheckContract] != health.Pass {
		t.Fatalf("%+v", r)
	}
}

func TestNotReady(t *testing.T) {
	req.Covers(t, "FR-SVC-004")
	cases := map[string]struct {
		r        reader
		storage  string
		contract string
	}{
		"storage error":      {reader{err: errors.New("down")}, health.Fail, health.Fail},
		"incompatible major": {reader{version: "1.1"}, health.Pass, health.Fail},
		"older minor":        {reader{version: "0.0"}, health.Pass, health.Fail},
		"unparsable version": {reader{version: "x"}, health.Pass, health.Fail},
	}
	for name, c := range cases {
		r := health.NewChecker(c.r, want, time.Second).Check(context.Background())
		if r.Ready || r.Checks[health.CheckStorage] != c.storage || r.Checks[health.CheckContract] != c.contract {
			t.Errorf("%s: %+v", name, r)
		}
	}
}

func TestReadyTimeoutBoundsTheCheck(t *testing.T) {
	req.Covers(t, "FR-SVC-004", "CFG-006")
	slow := reader{version: "0.1", delay: 300 * time.Millisecond}
	if took, ok := pace.Within(200*time.Millisecond, func() time.Duration {
		start := time.Now()
		if r := health.NewChecker(slow, want, 50*time.Millisecond).Check(context.Background()); r.Ready {
			t.Fatalf("a 50ms ready_timeout let a 300ms answer through: %+v", r)
		}
		return time.Since(start)
	}); !ok {
		t.Fatalf("a 50ms ready_timeout ended the check after %s", took)
	}
	if r := health.NewChecker(slow, want, time.Second).Check(context.Background()); !r.Ready {
		t.Fatalf("a 1s ready_timeout refused a 300ms answer: %+v", r)
	}
}

func TestExpectedVersion(t *testing.T) {
	req.Covers(t, "CFG-006")
	if v, err := health.ExpectedVersion("", "0.1"); err != nil || v != want {
		t.Fatalf("built-in: %v %v", v, err)
	}
	if v, err := health.ExpectedVersion("0.3", "0.1"); err != nil || v.Minor != 3 {
		t.Fatalf("configured contract.expected ignored: %v %v", v, err)
	}
}

// countingReader answers the contract version after delay and counts the
// reads.
type countingReader struct {
	reads atomic.Int64
	delay time.Duration
}

func (c *countingReader) ContractVersion(ctx context.Context) (string, error) {
	c.reads.Add(1)
	time.Sleep(c.delay)
	return "0.1", ctx.Err()
}

// Any number of readiness calls, at once and one after another, read
// storage once per ttl (#155); one caller giving up fails no one.
func TestReadinessReadsStorageOncePerInterval(t *testing.T) {
	req.Covers(t, "FR-SVC-004")
	r := &countingReader{delay: 20 * time.Millisecond}
	var mu sync.Mutex
	at := time.Unix(0, 0)
	now := func() time.Time { mu.Lock(); defer mu.Unlock(); return at }
	m := health.Memoise(health.NewChecker(r, want, time.Second), time.Second, now)
	// The first caller has given up already: the check it starts still
	// answers every other caller.
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	m.Check(gone)
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			if !m.Check(context.Background()).Ready {
				t.Error("a concurrent call is not ready")
			}
		})
	}
	wg.Wait()
	for range 50 {
		if !m.Check(context.Background()).Ready {
			t.Fatal("a sequential call is not ready")
		}
	}
	if n := r.reads.Load(); n != 1 {
		t.Fatalf("%d storage reads inside the interval, want 1", n)
	}
	mu.Lock()
	at = at.Add(time.Second)
	mu.Unlock()
	m.Check(context.Background())
	m.Check(context.Background())
	if n := r.reads.Load(); n != 2 {
		t.Fatalf("%d storage reads after the interval, want 2", n)
	}
}

// A held instance is not ready, with the warm check failed and storage's
// own checks kept, until the start lap opens it (#365); the memoised result
// it wraps is never written to.
func TestAHeldInstanceIsNotReadyUntilOpened(t *testing.T) {
	m := health.Memoise(health.NewChecker(reader{version: "0.1"}, want, time.Second), time.Minute, time.Now)
	g := health.Hold(m)
	r := g.Check(context.Background())
	if r.Ready || r.Checks[health.CheckWarm] != health.Fail || r.Checks[health.CheckStorage] != health.Pass {
		t.Fatalf("held: %+v, want not ready, warm failed, storage passed", r)
	}
	if _, ok := m.Check(context.Background()).Checks[health.CheckWarm]; ok {
		t.Fatal("the hold wrote into the memoised result")
	}
	g.Open()
	if r := g.Check(context.Background()); !r.Ready {
		t.Fatalf("opened: %+v, want ready", r)
	}
}

// boundLog answers the reader session's two bound-value log limits.
type boundLog struct {
	onStatement, onError int
	err                  error
}

func (b *boundLog) BoundValueLog(context.Context) (int, int, error) {
	return b.onStatement, b.onError, b.err
}

// TestUnloggedHoldsOnlyWhenBothLimitsAreZero: locateSpot's guard holds
// only while both limits read 0; before its first check, after a failed
// read, or with either limit above 0 (-1 logs every value) it does not.
func TestUnloggedHoldsOnlyWhenBothLimitsAreZero(t *testing.T) {
	req.Covers(t, "NFR-SEC-002")
	b := &boundLog{}
	u := health.NewUnlogged(b)
	if u.BoundValuesUnlogged() {
		t.Fatal("holds before its first check")
	}
	for _, c := range []struct {
		onStatement, onError int
		err                  error
		want                 bool
	}{
		{0, 0, nil, true},
		{-1, 0, nil, false},
		{0, 64, nil, false},
		{0, -1, nil, false},
		{0, 0, errors.New("down"), false},
		{0, 0, nil, true},
	} {
		b.onStatement, b.onError, b.err = c.onStatement, c.onError, c.err
		if got := u.Check(context.Background()); got != c.want || u.BoundValuesUnlogged() != c.want {
			t.Errorf("%+v: check %v, holds %v, want %v", c, got, u.BoundValuesUnlogged(), c.want)
		}
	}
}

// TestUnloggedIsAReadinessDetail: the checker reports the guard as a
// detail once storage answers, and the guard's failing never makes the
// instance not ready.
func TestUnloggedIsAReadinessDetail(t *testing.T) {
	req.Covers(t, "FR-SVC-004")
	expected, err := health.ExpectedVersion("", "0.1")
	if err != nil {
		t.Fatal(err)
	}
	b := &boundLog{onStatement: -1}
	u := health.NewUnlogged(b)
	c := health.NewChecker(&reader{version: "0.1"}, expected, time.Second).WithUnlogged(u)
	r := c.Check(context.Background())
	if !r.Ready || r.Checks[health.CheckBoundValuesUnlogged] != health.Fail || u.BoundValuesUnlogged() {
		t.Fatalf("logging: %+v", r)
	}
	b.onStatement = 0
	if r := c.Check(context.Background()); !r.Ready || r.Checks[health.CheckBoundValuesUnlogged] != health.Pass || !u.BoundValuesUnlogged() {
		t.Fatalf("unlogged: %+v", r)
	}
	// Storage down: the detail is not read, nor reported.
	down := health.NewChecker(&reader{err: errors.New("down")}, expected, time.Second).WithUnlogged(u)
	if r := down.Check(context.Background()); r.Ready || r.Checks[health.CheckBoundValuesUnlogged] != "" {
		t.Fatalf("down: %+v", r)
	}
}

// snapshot is a punctuality snapshot port with a set answer.
type snapshot struct {
	fresh bool
	err   error
	asked int
}

func (s *snapshot) PunctualitySnapshot(context.Context) (bool, time.Duration, error) {
	s.asked++
	return s.fresh, 4 * time.Minute, s.err
}

// TestAStalePunctualitySnapshotIsARedDetail (#507): the checker reports the
// areas' punctuality snapshot as a detail once storage answers, stale while
// it is old or missing, and never makes the instance not ready.
func TestAStalePunctualitySnapshotIsARedDetail(t *testing.T) {
	req.Covers(t, "FR-SVC-004")
	expected, err := health.ExpectedVersion("", "0.1")
	if err != nil {
		t.Fatal(err)
	}
	var logged bytes.Buffer
	s := &snapshot{}
	c := health.NewChecker(&reader{version: "0.1"}, expected, time.Second).WithPunctuality(s, slog.New(slog.NewTextHandler(&logged, nil)))
	if r := c.Check(context.Background()); !r.Ready || r.Checks[health.CheckPunctualitySnapshot] != health.Stale {
		t.Fatalf("stale: %+v", r)
	}
	s.fresh = true
	if r := c.Check(context.Background()); !r.Ready || r.Checks[health.CheckPunctualitySnapshot] != health.Pass {
		t.Fatalf("fresh: %+v", r)
	}
	if logged.Len() != 0 {
		t.Fatalf("a stale or fresh snapshot logged: %s", logged.String())
	}
	down := health.NewChecker(&reader{err: errors.New("down")}, expected, time.Second).WithPunctuality(s, slog.New(slog.NewTextHandler(&logged, nil)))
	asked := s.asked
	if r := down.Check(context.Background()); r.Ready || r.Checks[health.CheckPunctualitySnapshot] != "" || s.asked != asked {
		t.Fatalf("down: %+v", r)
	}
}

// TestAnUnreadablePunctualitySnapshotIsLoggedAndToldApart (#507): a failed
// read of the snapshot's age is its own detail, unreadable, not stale, and
// is logged with the error's text; the instance stays ready.
func TestAnUnreadablePunctualitySnapshotIsLoggedAndToldApart(t *testing.T) {
	req.Covers(t, "FR-SVC-004")
	expected, err := health.ExpectedVersion("", "0.1")
	if err != nil {
		t.Fatal(err)
	}
	var logged bytes.Buffer
	s := &snapshot{fresh: true, err: errors.New("relation is gone")}
	c := health.NewChecker(&reader{version: "0.1"}, expected, time.Second).WithPunctuality(s, slog.New(slog.NewTextHandler(&logged, nil)))
	if r := c.Check(context.Background()); !r.Ready || r.Checks[health.CheckPunctualitySnapshot] != health.Unreadable {
		t.Fatalf("unreadable: %+v", r)
	}
	if line := logged.String(); !strings.Contains(line, "level=WARN") || !strings.Contains(line, "could not be read") ||
		!strings.Contains(line, `error="relation is gone"`) {
		t.Fatalf("the failed read is not logged with its error: %s", line)
	}
}

type registerState struct{ read, refreshed, stated bool }

func (r *registerState) RegisterRead() bool      { return r.read }
func (r *registerState) RegisterRefreshed() bool { return r.refreshed }
func (r *registerState) AnswersStated() bool     { return r.stated }

// Without one read of the source register no key is answered: the instance
// is not ready, however long it waited. How the sources are answered is
// waited for until health.answers_wait is over; then, and after it was found
// once, its loss is a detail, as a register that could not be read again is.
func TestReadinessWaitsForTheRegisterAndForTheAnswersAWhile(t *testing.T) {
	at := time.Unix(1000, 0)
	r := &registerState{}
	c := health.NewChecker(&reader{version: "0.1"}, mustExpect(t), time.Second).WithRegister(r, time.Minute, func() time.Time { return at })
	check := func(what string, ready bool, register, answers string) {
		t.Helper()
		res := c.Check(context.Background())
		if res.Ready != ready || res.Checks[health.CheckSourceRegister] != register || res.Checks[health.CheckSourceAnswers] != answers {
			t.Errorf("%s: %+v", what, res)
		}
	}
	check("at the start", false, health.Fail, health.Fail)
	at = at.Add(time.Hour)
	check("never read, an hour later", false, health.Fail, health.Fail)
	at = at.Add(-time.Hour)
	r.read, r.refreshed = true, true
	check("read, no answers", false, health.Pass, health.Fail)
	at = at.Add(time.Minute)
	check("the wait is over", true, health.Pass, health.Fail)
	at = at.Add(-time.Minute)
	r.stated = true
	check("whole", true, health.Pass, health.Pass)
	r.stated, r.refreshed = false, false
	check("lost after it served", true, health.Fail, health.Fail)
}

func mustExpect(t *testing.T) service.ContractVersion {
	t.Helper()
	v, err := health.ExpectedVersion("", "0.1")
	if err != nil {
		t.Fatal(err)
	}
	return v
}
