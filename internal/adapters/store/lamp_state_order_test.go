package store

import (
	"strings"
	"testing"
)

// TestALandsWarningsAreOrderedByteByByte: a Land's warnings are sorted by
// level, then by the warning's id compared byte by byte. The id's plain key
// is compared through the C library's collation, pair by pair, which was
// most of the read of a Land under a wide warning (lampStateOrder); the
// integration test of the same name's order holds the two keys' rows equal.
func TestALandsWarningsAreOrderedByteByByte(t *testing.T) {
	const want = "\norder by w.level::int desc, ('dwd:' || w.id) collate \"C\""
	if !strings.HasSuffix(warningsInState.SQL, want) {
		t.Errorf("a Land's warnings end %q, want the id compared byte by byte:%s",
			warningsInState.SQL[max(0, len(warningsInState.SQL)-70):], want)
	}
}
