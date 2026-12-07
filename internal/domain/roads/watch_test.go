package roads

import (
	"flag"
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

// A fuzz run, its coordinator or a worker, is left without a watchdog: it
// runs as long as -fuzztime asks. Any other run gets the deadline once per
// -count pass. The flags read are those of package testing.
func TestWatchdogIsArmedForTestRunsOnly(t *testing.T) {
	for _, name := range []string{"test.fuzz", "test.fuzzworker", "test.count"} {
		if flag.Lookup(name) == nil {
			t.Fatalf("package testing has no flag %s", name)
		}
	}
	run := func(args ...string) (time.Duration, bool) {
		fs := flag.NewFlagSet("run", flag.ContinueOnError)
		fs.String("test.fuzz", "", "")
		fs.Bool("test.fuzzworker", false, "")
		fs.String("test.count", "1", "")
		if err := fs.Parse(args); err != nil {
			t.Fatal(err)
		}
		return watchdogFor(fs.Lookup)
	}
	for name, c := range map[string]struct {
		args []string
		want time.Duration
		ok   bool
	}{
		"a test run":           {nil, watchdog, true},
		"three passes":         {[]string{"-test.count=3"}, 3 * watchdog, true},
		"a bad count":          {[]string{"-test.count=x"}, watchdog, true},
		"a zero count":         {[]string{"-test.count=0"}, watchdog, true},
		"a fuzz run":           {[]string{"-test.fuzz=^FuzzParseRoad$"}, 0, false},
		"a fuzz worker":        {[]string{"-test.fuzzworker"}, 0, false},
		"a worker of a target": {[]string{"-test.fuzz=^FuzzParseRoad$", "-test.fuzzworker"}, 0, false},
	} {
		if d, ok := run(c.args...); d != c.want || ok != c.ok {
			t.Errorf("%s: %s %v, want %s %v", name, d, ok, c.want, c.ok)
		}
	}
	if d, ok := watchdogFor(func(string) *flag.Flag { return nil }); d != watchdog || !ok {
		t.Errorf("no flags: %s %v", d, ok)
	}
}
