package store

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
)

// waitersOf asks r n times at one moment, while the read of the first runs,
// and answers their errors; land ends that read.
func waitersOf(t *testing.T, r *snapshot[int], n int, read func(context.Context) ([]int, error), started <-chan struct{}, land func()) []error {
	t.Helper()
	var (
		wg   sync.WaitGroup
		errs = make([]error, n)
	)
	parked := make(chan struct{}, 2*n)
	r.waiting = func() { parked <- struct{}{} }
	ask := func(i int) { wg.Go(func() { _, errs[i] = r.get(t.Context(), time.Now, read) }) }
	ask(0)
	<-started
	for i := 1; i < n; i++ {
		ask(i)
	}
	for range n - 1 {
		<-parked
	}
	land()
	wg.Wait()
	return errs
}

// The read all wait for fails: they do not each read for themselves. One read
// of a kind runs at a time, and after the next one, which failed within the
// time of all of them, each is told so. Before, 200 who waited made 200 reads
// at once, whose load failed the next read too.
func TestThoseWhoWaitForAFailedReadMakeOne(t *testing.T) {
	const n = 200
	failed := errors.New("storage")
	for name, c := range map[string]struct {
		second error
		reads  int32
	}{"and the next fails": {failed, 2}, "and the next answers": {nil, 2}} {
		t.Run(name, func(t *testing.T) {
			var reads, running, most atomic.Int32
			started, landed := make(chan struct{}), make(chan struct{})
			r := &snapshot[int]{ttl: time.Second, staleFor: time.Second, limit: 5 * time.Second}
			errs := waitersOf(t, r, n, func(context.Context) ([]int, error) {
				defer running.Add(-1)
				if now := running.Add(1); now > most.Load() {
					most.Store(now)
				}
				if reads.Add(1) == 1 {
					close(started)
					<-landed
					return nil, failed
				}
				time.Sleep(50 * time.Millisecond) // all of them have come to wait again
				return []int{7}, c.second
			}, started, func() { close(landed) })
			if reads.Load() != c.reads || most.Load() != 1 {
				t.Errorf("%d reads for %d who waited, %d at once; want %d, 1 at once", reads.Load(), n, most.Load(), c.reads)
			}
			for i, err := range errs[1:] {
				if !errors.Is(err, c.second) || (err == nil) != (c.second == nil) {
					t.Fatalf("waiter %d: %v, want %v", i, err, c.second)
				}
			}
			if !errors.Is(errs[0], failed) {
				t.Errorf("who began the failed read: %v", errs[0])
			}
		})
	}
}

// A request that leaves, or whose time is short, does not end the read others
// wait for; the read ends at its own limit.
func TestASharedReadOutlivesTheRequestThatBeganIt(t *testing.T) {
	r := &snapshot[int]{ttl: time.Second, staleFor: time.Second, limit: 5 * time.Second}
	started, land := make(chan struct{}), make(chan struct{})
	read := func(ctx context.Context) ([]int, error) {
		close(started)
		select {
		case <-land:
			return []int{7}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	short, cancel := context.WithCancel(t.Context())
	first := make(chan error, 1)
	go func() { _, err := r.get(short, time.Now, read); first <- err }()
	<-started
	cancel()
	if err := <-first; !errors.Is(err, ErrClientGone) {
		t.Fatalf("who left: %v", err)
	}
	parked := make(chan struct{})
	r.waiting = func() { close(parked) }
	got := make(chan []int, 1)
	go func() { v, _ := r.get(t.Context(), time.Now, read); got <- v }()
	<-parked
	close(land)
	if v := <-got; len(v) != 1 || v[0] != 7 {
		t.Errorf("who waited on: %v", v)
	}

	slow := &snapshot[int]{ttl: time.Second, staleFor: time.Second, limit: 20 * time.Millisecond}
	if _, err := slow.get(t.Context(), time.Now, func(ctx context.Context) ([]int, error) { <-ctx.Done(); return nil, ctx.Err() }); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a read past its limit: %v", err)
	}
}

// Rows that change alone are read with the next probe; rows that keep changing
// are read again once the last read is gather old, never later.
func TestManyChangesInARowAreReadTogether(t *testing.T) {
	r := &references{ttl: 5 * time.Minute, gather: 10 * time.Second}
	for _, c := range []struct {
		same bool
		age  time.Duration
		want bool
	}{
		{true, 5*time.Minute - 1, true}, {true, 5 * time.Minute, false},
		{false, 10*time.Second - 1, true}, {false, 10 * time.Second, false}, {false, time.Minute, false},
	} {
		if got := r.stillRead(c.same, c.age); got != c.want {
			t.Errorf("same %v, %s old: still read is %v", c.same, c.age, got)
		}
	}
	// An import of 424 sources, one a second: a probe a second finds it moved.
	reads, last := 0, -time.Hour
	for at := time.Duration(0); at < 424*time.Second; at += time.Second {
		if !r.stillRead(false, at-last) {
			reads, last = reads+1, at
		}
	}
	if reads != 43 {
		t.Errorf("%d reads during an import, want 43", reads)
	}
}

// An instance is ready once the register, the attribution of the languages
// named and the versions were read, and stays so.
func TestAnInstanceIsReadyOnceItsSharedReadsAreMade(t *testing.T) {
	s := &Store{nowFn: time.Now}
	s.reg.ttl, s.provSnap.ttl = time.Second, time.Second
	s.HoldForStart([]string{"de"})
	for _, step := range []func(){
		func() { s.regRead.Store(true) },
		func() {
			_ = s.provSnap.of("de").refresh(t.Context(), time.Now, func(context.Context) ([]staticFamily, error) { return []staticFamily{{}}, nil })
		},
		func() { s.refs.read = true },
	} {
		if s.RegisterRead() {
			t.Fatal("ready before every read was made")
		}
		step()
	}
	if !s.RegisterRead() {
		t.Fatal("not ready after every read")
	}
	s.provSnap.of("en") // a language asked later does not take it back
	if !s.RegisterRead() {
		t.Error("ready no more")
	}
}

// Rows known to have changed at an instant are answered by no read that began
// before it, however young, nor by one that was running then.
func TestNoReadFromBeforeAChangeAnswersAfterIt(t *testing.T) {
	var n atomic.Int32
	started, land := make(chan struct{}, 4), make(chan struct{})
	read := func(context.Context) ([]int, error) {
		v := int(n.Add(1))
		started <- struct{}{}
		if v == 2 {
			<-land
		}
		return []int{v}, nil
	}
	r := &snapshot[int]{ttl: time.Second, staleFor: time.Hour}
	get := func() int {
		v, err := r.get(t.Context(), time.Now, read)
		if err != nil {
			t.Fatal(err)
		}
		return v[0]
	}
	for range 2 { // the first reads, the second is answered by that read
		if v := get(); v != 1 {
			t.Fatalf("answered by read %d while the first is young", v)
		}
	}
	r.since(time.Now())
	if _, ok := r.trusted(time.Now); ok {
		t.Error("a read from before the change is trusted")
	}
	got := make(chan int, 1)
	go func() { got <- get() }()
	<-started // the first
	<-started // the second, which began before the next change
	r.since(time.Now())
	parked := make(chan struct{})
	r.waiting = func() { close(parked) }
	late := make(chan int, 1)
	go func() { late <- get() }()
	<-parked
	r.since(time.Time{}) // an older one changes nothing
	close(land)
	if v := <-late; v != 3 {
		t.Errorf("answered by read %d, want the third", v)
	}
	if v := <-got; v != 2 {
		t.Errorf("who asked before the change: read %d", v)
	}
	if get() != 3 {
		t.Error("read again without a change")
	}
}

// The new fingerprint is told at once when something is taken back, and the
// copies from before answer no more; any other change is told once the copies
// were read again, or are db.register_stale_for old, and they answer meanwhile.
func TestOnlyWhatIsTakenBackEndsTheCopiesAtOnce(t *testing.T) {
	const open = "consumer,commercial,public,shown,free,"
	for name, c := range map[string]struct {
		permits map[string]string
		ends    bool
	}{
		"the same terms, another credit": {map[string]string{"a": open, "b": "consumer,shown,free,"}, false},
		"a new source":                   {map[string]string{"a": open, "b": "consumer,shown,free,", "c": open}, false},
		"more is permitted":              {map[string]string{"a": open, "b": open}, false},
		"a hold":                         {map[string]string{"a": "consumer,commercial,public,free,", "b": "consumer,shown,free,"}, true},
		"a use class withdrawn":          {map[string]string{"a": "consumer,public,shown,free,", "b": "consumer,shown,free,"}, true},
		"for own keys alone":             {map[string]string{"a": "consumer,commercial,shown,free,", "b": "consumer,shown,free,"}, true},
		"terms to accept":                {map[string]string{"a": "consumer,commercial,public,shown,terms x,", "b": "consumer,shown,free,"}, true},
		"a source gone":                  {map[string]string{"a": open}, true},
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
			s := &Store{nowFn: func() time.Time { return now }}
			s.reg.ttl, s.reg.staleFor, s.provSnap.staleFor = time.Second, 5*time.Second, 5*time.Second
			attribution := s.provSnap.of("de")
			readAgain := func() {
				s.reg.items, s.reg.at = []access.Terms{{}}, now
				attribution.items, attribution.at = []staticFamily{{}}, now
			}
			readAgain()
			if got := s.registerMoved(t.Context(), "1", map[string]string{"a": open, "b": "consumer,shown,free,"}); got != "1" {
				t.Fatalf("the first: %q", got)
			}
			now = now.Add(time.Second)
			if c.ends {
				// The register is not read again in time: a read is in progress
				// and does not end.
				s.reg.flight = &flight[access.Terms]{done: make(chan struct{})}
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				if got := s.registerMoved(ctx, "2", c.permits); got != "2" || s.reg.answers(now) || attribution.answers(now) {
					t.Errorf("told %q, the register answers: %v, the attribution: %v", got, s.reg.answers(now), attribution.answers(now))
				}
				return
			}
			if got := s.registerMoved(t.Context(), "2", c.permits); got != "1" || !s.reg.answers(now) || !attribution.answers(now) {
				t.Fatalf("told %q before the copies are as new", got)
			}
			now = now.Add(time.Second)
			s.reg.at = now // the attribution is still from before
			if got := s.registerMoved(t.Context(), "3", c.permits); got != "1" {
				t.Errorf("told %q with the old attribution", got)
			}
			now = now.Add(time.Second)
			readAgain()
			if got := s.registerMoved(t.Context(), "3", c.permits); got != "2" {
				t.Errorf("told %q, want the one the copies are as new as", got)
			}
			now = now.Add(5 * time.Second)
			if got := s.registerMoved(t.Context(), "3", c.permits); got != "3" || s.reg.answers(now) {
				t.Errorf("told %q after db.register_stale_for, the old register answers: %v", got, s.reg.answers(now))
			}
		})
	}
}
