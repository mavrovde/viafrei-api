// Package pace judges a time bound by what the code takes, not by how busy a
// shared machine was in one moment: a measurement past its bound is taken
// twice more, and the median of the three is judged. The bound itself is
// never widened, so code that is slow is past it every time and fails.
//
// A machine can be slow for longer than a moment, and then each of its
// measurements is: what is still past its bound is measured on a second
// machine, and Across judges the two.
package pace

import (
	"cmp"
	"slices"
	"time"
)

const (
	// Bound is the ceiling on one test (TST-012), judged on the median of
	// Measures where the first is past it (reqreport).
	Bound = 2 * time.Second

	// Guard ends a read of a test that hangs. It judges no speed: a test that
	// took longer than Bound is told by its own time, measured again.
	Guard = 5 * Bound

	// Rounded is how much more than its printed time a test may have taken: go
	// test prints hundredths of a second.
	Rounded = 5 * time.Millisecond

	// Measures is how often a time past its bound is measured in all.
	Measures = 3
)

// Median is the middle one of the measurements, the upper middle of an even
// number; the zero value of none.
func Median[T cmp.Ordered](measured []T) T {
	if len(measured) == 0 {
		var none T
		return none
	}
	return slices.Sorted(slices.Values(measured))[len(measured)/2]
}

// Across is the time judged of the medians of two machines: the lower one, so
// a time is past its bound when it is on both. The machines' measurements are
// not put together, where a slow machine's would outvote the other's. How fast
// a machine is nobody knows, so it excuses nothing: past the bound on a second
// machine that is slow too is past the bound.
func Across(first, second time.Duration) time.Duration { return min(first, second) }

// Within reports whether what measure times stays within the bound, and the
// time judged: the first measurement when that does, else the median of
// Measures.
func Within(bound time.Duration, measure func() time.Duration) (time.Duration, bool) {
	took := []time.Duration{measure()}
	for took[0] > bound && len(took) < Measures {
		took = append(took, measure())
	}
	judged := Median(took)
	return judged, judged <= bound
}
