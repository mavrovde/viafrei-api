package roads

import (
	"fmt"
	"io"
	"os"
	"runtime/pprof"
	"testing"
	"time"
)

// watchdog bounds the whole test binary of the package. Its clean run takes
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
const watchdog = 15 * time.Second

func TestMain(m *testing.M) {
	stop := watch(watchdog, os.Stderr, os.Exit)
	code := m.Run()
	stop()
	os.Exit(code)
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
