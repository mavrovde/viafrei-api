package store

import (
	"strings"
	"testing"
)

// TestTheLandsMotorwaysReadTheAutobahnRowsAlone: the Land's motorway counts
// keep the traffic messages' branch empty, its rewrite applied exactly once;
// a rewrite that finds its text none or twice panics instead of reading the
// statement unchanged.
func TestTheLandsMotorwaysReadTheAutobahnRowsAlone(t *testing.T) {
	if n := strings.Count(stateMotorways.SQL, "where e.deleted_at is null and false"); n != 1 {
		t.Errorf("the messages' branch is emptied %d times, want once", n)
	}
	if got := replaceOnce("a b c", "b", "x"); got != "a x c" {
		t.Errorf("replaceOnce: %q", got)
	}
	for _, s := range []string{"a c", "a b b"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%q: no panic", s)
				}
			}()
			replaceOnce(s, "b", "x")
		}()
	}
}
