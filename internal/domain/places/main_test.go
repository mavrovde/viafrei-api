package places

import (
	"flag"
	"os"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/testkit/watchdog"
)

// deadline bounds one pass of the package's tests under scripts/mutation.sh:
// their clean run takes six seconds on a laptop, a runner mutates four at once.
const deadline = time.Minute

// A counter turned round in one of the resolver's loops never ends, and every
// file's tests reach them through Resolve before the loop tests do; Gremlins
// gives such a mutant 30 times the coverage run, four minutes and more here,
// which cost the 2.37.0 release a shard. So a mutation run is watched whole.
// Every other run is not: with -race on a loaded machine it takes minutes.
func TestMain(m *testing.M) {
	flag.Parse()
	stop := func() {}
	if os.Getenv("MUTATION_RUN") != "" {
		stop = watchdog.Arm("internal/domain/places", deadline, flag.Lookup, os.Stderr, os.Exit)
	}
	code := m.Run()
	stop()
	os.Exit(code)
}
