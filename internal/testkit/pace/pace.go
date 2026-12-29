// Package pace judges a time bound by what the code takes, not by how busy a
// shared machine was in one moment: a measurement past its bound is taken
// twice more, and the median of the three is judged. The bound itself is
// never widened, so code that is slow is past it every time and fails.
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
