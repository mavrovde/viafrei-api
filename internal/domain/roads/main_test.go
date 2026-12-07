package roads

import (
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/pprof"
	"strconv"
	"testing"
	"time"
)

// watchdog bounds one pass of the package's tests. Their clean run takes
// well under a second (about two with -race), and this is many times that.
//
// The loops of the entry texts and of the map's hours end by their bound
// alone. A mutant that breaks a bound (a loop condition, a step, a break)
// never returns, and some of them write into a builder on every turn: one
// such test binary grew by about 60 MiB a second, to 2.4 GiB in 40 s. Left
// to Gremlins' own timeout (30 times the coverage run, minutes on a runner)
// and the -timeout it gives go test after that, several of them at once
// filled the memory of the 2.7.0 release's mutation shard 11 until the job
// was cancelled at its ceiling. With the watchdog such a mutant fails within
// this deadline, exit status 1, which Gremlins counts as killed: the tests
// do tell a loop that never ends.
//
// The loops are reached from many test files (the along messages, the
// plans, the road status, the map), and Go runs them in file order, so a
// bound on the loop tests alone would leave the first of those hanging; the
// watchdog bounds them all. It is one process timer: a run with -count=N
// gets N times the deadline, and a fuzz run (the coordinator and its
// workers) none, since fuzzing runs as long as -fuzztime asks. A local run
// that is slow for another reason (a debugger, a very large -count on a
// loaded machine) can still trip it; -test.timeout is the bound to use then.
const watchdog = 10 * time.Second

func TestMain(m *testing.M) {
	flag.Parse()
	stop := func() {}
	if d, ok := watchdogFor(flag.Lookup); ok {
		stop = watch(d, os.Stderr, os.Exit)
	}
	code := m.Run()
	stop()
	os.Exit(code)
}

// watchdogFor is the deadline of this run, read from the test flags: none
// for a fuzz run (-test.fuzz set, or a fuzz worker), else watchdog times
// -test.count.
func watchdogFor(lookup func(name string) *flag.Flag) (time.Duration, bool) {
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
	return watchdog * time.Duration(n), true
}

// watch calls exit(1) after d, once it has written why and every goroutine's
// stack to w, unless stop is called first.
func watch(d time.Duration, w io.Writer, exit func(int)) (stop func()) {
	t := time.AfterFunc(d, func() {
		_, _ = fmt.Fprintf(w, "the tests of internal/domain/roads did not finish within %s: a loop that never ends\n", d)
		_ = pprof.Lookup("goroutine").WriteTo(w, 2)
		exit(1)
	})
	return func() { t.Stop() }
}
