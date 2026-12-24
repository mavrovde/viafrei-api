package roads

import (
	"flag"
	"os"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
	"github.com/mavrovde/viafrei-api/internal/testkit/watchdog"
)

// deadline bounds one pass of the package's tests: their clean run takes well
// under a second (about two with -race), and this is many times that.
const deadline = 10 * time.Second

// The loops of the entry texts and of the map's hours end by their bound
// alone, and they are reached from many test files (the along messages, the
// plans, the road status, the map), which Go runs in file order; so the
// watchdog bounds the whole run, not the loop tests alone. Why it exists:
// internal/testkit/watchdog.
func TestMain(m *testing.M) {
	flag.Parse()
	answerseed.Use()
	stop := watchdog.Arm("internal/domain/roads", deadline, flag.Lookup, os.Stderr, os.Exit)
	code := m.Run()
	stop()
	os.Exit(code)
}
