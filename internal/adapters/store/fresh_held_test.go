package store

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// heldClock is a clock a test moves.
type heldClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *heldClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *heldClock) move(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

// heldStorage is a data-status table a test changes: by family, the rows a
// read answers, and how many times each family was read.
type heldStorage struct {
	mu    sync.Mutex
	rows  map[string]freshRow
	reads map[string]int
	calls int
	fail  error
}

func (s *heldStorage) read(_ context.Context, refs []string) (map[string][]freshRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if s.fail != nil {
		return nil, s.fail
	}
	out := map[string][]freshRow{}
	for _, f := range refs {
		s.reads[f]++
		if r, ok := s.rows[f]; ok {
			out[f] = []freshRow{r}
		}
	}
	return out, nil
}

// versions is what the answer cache tags a request with while s holds its
// rows: each family's data and confirmation versions.
func (s *heldStorage) versions(register string) provenance.Versions {
	s.mu.Lock()
	defer s.mu.Unlock()
	vs := provenance.Versions{Register: register, Families: map[string]string{}, Confirmations: map[string]string{}}
	for f, r := range s.rows {
		vs.Families[f], vs.Confirmations[f] = r.version, r.confirmation
	}
	return vs
}

func newHeldStorage() *heldStorage {
	return &heldStorage{reads: map[string]int{}, rows: map[string]freshRow{
		"a": {version: "1@1", confirmation: "10@60@false"},
		"b": {version: "2@2", confirmation: "20@60@false"},
		"c": {version: "3@3", confirmation: "30@60@false"},
	}}
}

// TestTheDataStatusIsReadOncePerFamilyPerIntervalWhateverTheRequestRate
// (#339 AC1): a thousand requests of overlapping family sets within one
// db.provenance_status_ttl, two hundred at a time, read each family once;
// once the interval has passed each family is read once more.
func TestTheDataStatusIsReadOncePerFamilyPerIntervalWhateverTheRequestRate(t *testing.T) {
	clock := &heldClock{at: time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)}
	st := newHeldStorage()
	h := newFreshHeld(2 * time.Second)
	vs := st.versions("r")
	sets := [][]string{{"a", "b"}, {"b", "c"}, {"c"}, {"a", "b", "c", "a"}, {"d"}}
	round := func() {
		var wg sync.WaitGroup
		for i := range 1000 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				refs := sets[i%len(sets)]
				got, err := h.get(context.Background(), refs, vs, clock.now, st.read)
				if err != nil {
					t.Error(err)
					return
				}
				for _, f := range refs {
					if want, ok := st.rows[f]; ok && (len(got[f]) != 1 || got[f][0] != want) {
						t.Errorf("%v: %s answered %+v, want %+v", refs, f, got[f], want)
					}
				}
			}()
			if i%200 == 199 {
				wg.Wait()
			}
		}
		wg.Wait()
	}
	round()
	for _, f := range []string{"a", "b", "c", "d"} {
		if st.reads[f] != 1 {
			t.Errorf("%s read %d times in one interval, want 1", f, st.reads[f])
		}
	}
	if st.calls > 4 {
		t.Errorf("%d statements for four families", st.calls)
	}
	clock.move(2*time.Second - time.Nanosecond)
	round()
	clock.move(time.Nanosecond)
	round()
	for _, f := range []string{"a", "b", "c", "d"} {
		if st.reads[f] != 2 {
			t.Errorf("%s read %d times in two intervals, want 2", f, st.reads[f])
		}
	}
	if h.size() != 4 {
		t.Errorf("%d families held, want 4", h.size())
	}
}

// TestAStaleSourceIsReportedWithinTheIntervalPlusOneRead (#339 AC2): a
// family's status that moves without new versions (its interval) answers
// the held rows until the interval has passed and the next request reads
// it; one whose versions moved (it turned stale: no new data, a newer
// confirmation) is read by the first request tagged with them, however
// young the held read, and so is one for another register.
func TestAStaleSourceIsReportedWithinTheIntervalPlusOneRead(t *testing.T) {
	clock := &heldClock{at: time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)}
	st := newHeldStorage()
	h := newFreshHeld(2 * time.Second)
	ctx := context.Background()
	before := st.versions("r")
	ask := func(vs provenance.Versions) freshRow {
		t.Helper()
		got, err := h.get(ctx, []string{"a"}, vs, clock.now, st.read)
		if err != nil || len(got["a"]) != 1 {
			t.Fatalf("%+v %v", got, err)
		}
		return got["a"][0]
	}
	first := ask(before)
	interval := int64(600)
	st.rows["a"] = freshRow{cadence: &interval, version: "1@1", confirmation: "10@60@false"}
	clock.move(time.Second)
	if got := ask(before); got != first {
		t.Errorf("within the interval: %+v, want the held %+v", got, first)
	}
	clock.move(time.Second)
	if got := ask(before); got.cadence == nil || *got.cadence != interval || st.reads["a"] != 2 {
		t.Errorf("once the interval passed: %+v after %d reads, want the new interval after 2", got, st.reads["a"])
	}
	stale := freshRow{version: "1@1", confirmation: "99@60@false"}
	st.rows["a"] = stale
	after := st.versions("r")
	if got := ask(after); got != stale || st.reads["a"] != 3 {
		t.Errorf("under the versions it turned stale at: %+v after %d reads, want %+v after 3", got, st.reads["a"], stale)
	}
	if got := ask(after); got != stale || st.reads["a"] != 3 {
		t.Errorf("held again: %+v after %d reads", got, st.reads["a"])
	}
	if ask(st.versions("r2")); st.reads["a"] != 4 {
		t.Errorf("another register read %d times, want 4", st.reads["a"])
	}
}

// TestAFamilyWithoutAStatusRowIsHeldUnderEmptyVersions: a family the
// status read answers no row for carries no versions, as the versions
// read has none for it, and is held as such.
func TestAFamilyWithoutAStatusRowIsHeldUnderEmptyVersions(t *testing.T) {
	clock := &heldClock{at: time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)}
	st := newHeldStorage()
	h := newFreshHeld(time.Second)
	for range 3 {
		got, err := h.get(context.Background(), []string{"none"}, st.versions("r"), clock.now, st.read)
		if err != nil || len(got["none"]) != 0 {
			t.Fatalf("%+v %v", got, err)
		}
	}
	if st.reads["none"] != 1 {
		t.Errorf("read %d times, want 1", st.reads["none"])
	}
}

// TestTheDataStatusWithoutAnIntervalIsReadOnEveryAsk: ttl 0 holds nothing.
func TestTheDataStatusWithoutAnIntervalIsReadOnEveryAsk(t *testing.T) {
	clock := &heldClock{at: time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)}
	st := newHeldStorage()
	h := newFreshHeld(0)
	for range 3 {
		if _, err := h.get(context.Background(), []string{"a"}, st.versions("r"), clock.now, st.read); err != nil {
			t.Fatal(err)
		}
	}
	if st.reads["a"] != 3 || h.size() != 0 {
		t.Errorf("%d reads, %d held; want 3 and 0", st.reads["a"], h.size())
	}
}

// TestAFailedStatusReadIsNotHeld: a read that fails answers its error and
// holds nothing, so the next request reads again.
func TestAFailedStatusReadIsNotHeld(t *testing.T) {
	clock := &heldClock{at: time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)}
	st := newHeldStorage()
	st.fail = errors.New("down")
	h := newFreshHeld(time.Second)
	if _, err := h.get(context.Background(), []string{"a"}, st.versions("r"), clock.now, st.read); !errors.Is(err, st.fail) {
		t.Fatalf("err %v", err)
	}
	st.fail = nil
	if _, err := h.get(context.Background(), []string{"a"}, st.versions("r"), clock.now, st.read); err != nil || st.calls != 2 || h.size() != 1 {
		t.Errorf("err %v, %d calls, %d held; want a second read held", err, st.calls, h.size())
	}
}

// TestARequestWaitingForTheStatusReadEndsWithItsContext: a request whose
// family is being read by another waits for that read, and ends when its
// context does; once the read is done a waiter takes what it held.
func TestARequestWaitingForTheStatusReadEndsWithItsContext(t *testing.T) {
	clock := &heldClock{at: time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)}
	st := newHeldStorage()
	h := newFreshHeld(time.Second)
	vs := st.versions("r")
	reading, release := make(chan struct{}), make(chan struct{})
	slow := func(ctx context.Context, refs []string) (map[string][]freshRow, error) {
		close(reading)
		<-release
		return st.read(ctx, refs)
	}
	done := make(chan error)
	go func() {
		_, err := h.get(context.Background(), []string{"a"}, vs, clock.now, slow)
		done <- err
	}()
	<-reading
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.get(ctx, []string{"a"}, vs, clock.now, st.read); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled waiter: %v", err)
	}
	waiter := make(chan error)
	go func() {
		_, err := h.get(context.Background(), []string{"a"}, vs, clock.now, st.read)
		waiter <- err
	}()
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := <-waiter; err != nil || st.reads["a"] != 1 {
		t.Errorf("the waiter: %v after %d reads, want the held read", err, st.reads["a"])
	}
}

// TestAWaitingReadTakesWhatTheOneBeforeItHeld: what was read while a request
// waited for its turn is its answer, without a read of its own. The clock is
// asked before each look at the held rows, so the second time is its turn.
func TestAWaitingReadTakesWhatTheOneBeforeItHeld(t *testing.T) {
	at := time.Date(2026, 12, 27, 6, 0, 0, 0, time.UTC)
	st := newHeldStorage()
	h := newFreshHeld(2 * time.Second)
	vs := st.versions("r")
	looks := 0
	now := func() time.Time {
		if looks++; looks == 2 {
			h.keep([]string{"a"}, map[string][]freshRow{"a": {st.rows["a"]}}, at, "r")
		}
		return at
	}
	got, err := h.get(context.Background(), []string{"a"}, vs, now, st.read)
	if err != nil || len(got["a"]) != 1 || got["a"][0] != st.rows["a"] || st.calls != 0 {
		t.Errorf("%+v, %v after %d reads", got, err, st.calls)
	}
}

// TestAWaiterForAPlacesReadEndsWithItsContext: a request that waits for the
// read another asked first ends with its own context, and reads nothing.
func TestAWaiterForAPlacesReadEndsWithItsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	h := &heldAsk[int]{flight: &placeFlight{done: make(chan struct{})}}
	if got, err := heldOf(ctx, &Store{nowFn: time.Now, request: time.Second}, h, func() ([]int, error) { return []int{1}, nil }); !errors.Is(err, context.Canceled) || got != nil {
		t.Errorf("%v, %v; want the end of its context", got, err)
	}
}
