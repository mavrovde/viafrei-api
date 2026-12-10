package vg250

import (
	"flag"
	"os"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/testkit/watchdog"
)

// deadline bounds one pass of the package's tests: their clean run takes well
// under a second (about two with -race), and this is many times that.
const deadline = 10 * time.Second

// The path tokenizer advances by the length of the number it reads, and the
// path parser by the tokens it takes; a mutant that makes either step zero
// never returns and appends a token or a point on every turn. In the 2.11.0
// release such mutants filled the memory of mutation shard 10 until its
// runner died, twice. Why the watchdog: internal/testkit/watchdog.
func TestMain(m *testing.M) {
	flag.Parse()
	stop := watchdog.Arm("internal/domain/vg250", deadline, flag.Lookup, os.Stderr, os.Exit)
	code := m.Run()
	stop()
	os.Exit(code)
}
