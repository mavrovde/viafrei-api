package roads

import (
	"strings"
	"sync"
	"testing"
	"time"
)

type lockedBuilder struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedBuilder) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuilder) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// The watchdog ends a run that outlives its deadline with exit status 1
// (Gremlins' killed, not its not viable) and says why, with the stacks; a
// run stopped in time is left alone.
func TestWatchEndsARunThatOutlivesItsDeadline(t *testing.T) {
	var out lockedBuilder
	codes := make(chan int, 1)
	watch(10*time.Millisecond, &out, func(code int) { codes <- code })
	select {
	case code := <-codes:
		if code != 1 {
			t.Errorf("exit status %d, want 1", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the watchdog did not end the run")
	}
	if s := out.String(); !strings.Contains(s, "did not finish within 10ms: a loop that never ends") || !strings.Contains(s, "goroutine ") {
		t.Errorf("the watchdog wrote %q", s)
	}

	stopped := make(chan int, 1)
	stop := watch(10*time.Millisecond, &out, func(code int) { stopped <- code })
	stop()
	select {
	case code := <-stopped:
		t.Errorf("a stopped watchdog ended the run with %d", code)
	case <-time.After(100 * time.Millisecond):
	}
	if watchdog < 10*time.Second || watchdog > 30*time.Second {
		t.Errorf("watchdog %s: between 10 s (many times the -race run) and 30 s (a looping mutant's memory)", watchdog)
	}
}
