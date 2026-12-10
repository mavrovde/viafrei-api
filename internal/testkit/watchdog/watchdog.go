// Package watchdog bounds one pass of a package's tests, so a mutant that
// breaks a loop's bound fails fast instead of filling the runner's memory.
//
// A loop that ends by its bound alone never returns when a mutant breaks the
// bound (a loop condition, a step, a break), and if it writes on every turn
// its test binary grows without end: one in internal/domain/roads grew by
// about 60 MiB a second, to 2.4 GiB in 40 s. Left to Gremlins' own timeout
// (30 times the coverage run, minutes on a runner) and the -timeout it gives
// go test after that, several of them at once filled the memory of the 2.7.0
// release's mutation shard 11, and in 2.11.0 internal/domain/vg250's path
// parser did the same to shard 10, whose runner died without a log. With the
// watchdog such a mutant fails within the deadline, exit status 1, which
// Gremlins counts as killed: the tests do tell a loop that never ends.
//
// A package arms it in its TestMain:
//
//	func TestMain(m *testing.M) {
//		flag.Parse()
//		stop := watchdog.Arm("internal/domain/roads", 10*time.Second, flag.Lookup, os.Stderr, os.Exit)
//		code := m.Run()
//		stop()
//		os.Exit(code)
//	}
//
// The deadline is the package's own, set in its test files: many times its
// clean run and short enough that a looping mutant's memory stays small. A
// package whose -race run is slow sets a longer one under the race build tag
// (vg250: 10 s, 30 s with -race); Gremlins runs without -race.
//
// It is one process timer: a run with -count=N gets N times the deadline, and
// a fuzz run (the coordinator and its workers) none, since fuzzing runs as
// long as -fuzztime asks. A local run that is slow for another reason (a
// debugger, a very large -count on a loaded machine) can still trip it;
// -test.timeout is the bound to use then.
package watchdog

import (
	"flag"
	"fmt"
	"io"
	"runtime"
	"strconv"
	"time"
)

// For is the deadline of this run, read from the test flags: none for a fuzz
// run (-test.fuzz set, or a fuzz worker), else d, one pass's bound, times
// -test.count.
func For(d time.Duration, lookup func(name string) *flag.Flag) (time.Duration, bool) {
	value := func(name string) string {
		if f := lookup(name); f != nil {
			return f.Value.String()
		}
		return ""
	}
	if value("test.fuzz") != "" || value("test.fuzzworker") == "true" {
		return 0, false
	}
	n, err := strconv.Atoi(value("test.count"))
	if err != nil || n < 1 {
		n = 1
	}
	return d * time.Duration(n), true
}

// Watch calls exit(1) after d, once it has written why and every goroutine's
// stack to w, unless stop is called first. pkg names the package in that line.
func Watch(pkg string, d time.Duration, w io.Writer, exit func(int)) (stop func()) {
	t := time.AfterFunc(d, func() {
		_, _ = fmt.Fprintf(w, "the tests of %s did not finish within %s: a loop that never ends\n", pkg, d)
		_, _ = w.Write(stacks(64 << 10))
		exit(1)
	})
	return func() { t.Stop() }
}

// Arm starts the watchdog for this run, d per pass (For), or nothing for a
// fuzz run; the returned stop is always safe to call.
func Arm(pkg string, d time.Duration, lookup func(name string) *flag.Flag, w io.Writer, exit func(int)) (stop func()) {
	if run, ok := For(d, lookup); ok {
		return Watch(pkg, run, w, exit)
	}
	return func() {
		// A fuzz run has no watchdog, so there is nothing to stop.
	}
}

// stacks is every goroutine's stack, in the first buffer that holds it all,
// starting at size bytes (at least one) and doubling.
func stacks(size int) []byte {
	for size = max(size, 1); ; size *= 2 {
		buf := make([]byte, size)
		if n := runtime.Stack(buf, true); n < size {
			return buf[:n]
		}
	}
}
