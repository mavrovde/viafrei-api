package watchdog

import (
	"flag"
	"io"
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

// pass is a package's bound of one pass in these tests.
const pass = 10 * time.Second

// The watchdog ends a run that outlives its deadline with exit status 1
// (Gremlins' killed, not its not viable) and says why, with the stacks; a
// run stopped in time is left alone.
func TestWatchEndsARunThatOutlivesItsDeadline(t *testing.T) {
	var out lockedBuilder
	codes := make(chan int, 1)
	Watch("internal/domain/x", 10*time.Millisecond, &out, func(code int) { codes <- code })
	select {
	case code := <-codes:
		if code != 1 {
			t.Errorf("exit status %d, want 1", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the watchdog did not end the run")
	}
	if s := out.String(); !strings.Contains(s, "the tests of internal/domain/x did not finish within 10ms: a loop that never ends") || !strings.Contains(s, "goroutine ") {
		t.Errorf("the watchdog wrote %q", s)
	}

	stopped := make(chan int, 1)
	stop := Watch("internal/domain/x", 10*time.Millisecond, &out, func(code int) { stopped <- code })
	stop()
	select {
	case code := <-stopped:
		t.Errorf("a stopped watchdog ended the run with %d", code)
	case <-time.After(100 * time.Millisecond):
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
		return For(pass, fs.Lookup)
	}
	for name, c := range map[string]struct {
		args []string
		want time.Duration
		ok   bool
	}{
		"a test run":           {nil, pass, true},
		"three passes":         {[]string{"-test.count=3"}, 3 * pass, true},
		"a bad count":          {[]string{"-test.count=x"}, pass, true},
		"a zero count":         {[]string{"-test.count=0"}, pass, true},
		"a fuzz run":           {[]string{"-test.fuzz=^FuzzParseRoad$"}, 0, false},
		"a fuzz worker":        {[]string{"-test.fuzzworker"}, 0, false},
		"a worker of a target": {[]string{"-test.fuzz=^FuzzParseRoad$", "-test.fuzzworker"}, 0, false},
	} {
		if d, ok := run(c.args...); d != c.want || ok != c.ok {
			t.Errorf("%s: %s %v, want %s %v", name, d, ok, c.want, c.ok)
		}
	}
	if d, ok := For(pass, func(string) *flag.Flag { return nil }); d != pass || !ok {
		t.Errorf("no flags: %s %v", d, ok)
	}
}

// Arm arms a test run and leaves a fuzz run alone; its stop is safe either
// way, and an armed one stopped in time never ends the run.
func TestArmFollowsFor(t *testing.T) {
	fired := make(chan int, 1)
	exit := func(code int) { fired <- code }
	Arm("internal/domain/x", pass, func(string) *flag.Flag { return nil }, io.Discard, exit)()
	fuzz := flag.NewFlagSet("fuzz", flag.ContinueOnError)
	fuzz.String("test.fuzz", "", "")
	if err := fuzz.Parse([]string{"-test.fuzz=^F$"}); err != nil {
		t.Fatal(err)
	}
	Arm("internal/domain/x", pass, fuzz.Lookup, io.Discard, exit)()
	select {
	case code := <-fired:
		t.Errorf("a stopped or unarmed watchdog ended the run with %d", code)
	case <-time.After(50 * time.Millisecond):
	}

	var out lockedBuilder
	Arm("internal/domain/x", 10*time.Millisecond, func(string) *flag.Flag { return nil }, &out, exit)
	select {
	case code := <-fired:
		if code != 1 {
			t.Errorf("an armed watchdog ended the run with %d, want 1", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Arm did not arm a test run")
	}
	if !strings.Contains(out.String(), "the tests of internal/domain/x did not finish within 10ms") {
		t.Errorf("the armed watchdog wrote %q", out.String())
	}
}

// The stacks are written whole: a buffer too small at first is doubled
// until the dump fits, so the last line is never cut.
func TestStacksGrowsItsBufferUntilTheDumpFits(t *testing.T) {
	for _, size := range []int{0, 16} {
		dump := string(stacks(size))
		if !strings.HasPrefix(dump, "goroutine ") || !strings.Contains(dump, "TestStacksGrowsItsBufferUntilTheDumpFits") {
			t.Errorf("stacks(%d) is not a whole dump: %q", size, dump)
		}
	}
	const roomy = 1 << 20
	if dump := stacks(roomy); len(dump) >= roomy || strings.ContainsRune(string(dump), 0) {
		t.Errorf("stacks(%d) returned the buffer, not the dump: %d bytes", roomy, len(dump))
	}
}
