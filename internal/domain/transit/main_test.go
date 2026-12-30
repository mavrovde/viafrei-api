package transit

import (
	"flag"
	"os"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
	"github.com/mavrovde/viafrei-api/internal/testkit/watchdog"
)

// deadline bounds one pass of the package's tests: their clean run takes a
// tenth of a second, and this is many times that.
const deadline = 10 * time.Second

// TestMain answers by the seeded sources, as a process that has read its
// register, and under the watchdog: eight mutants of the package's loops never
// end (internal/testkit/watchdog).
func TestMain(m *testing.M) {
	flag.Parse()
	answerseed.Use()
	stop := watchdog.Arm("internal/domain/transit", deadline, flag.Lookup, os.Stderr, os.Exit)
	code := m.Run()
	stop()
	os.Exit(code)
}
