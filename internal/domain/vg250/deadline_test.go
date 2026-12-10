//go:build !race

package vg250

import "time"

// deadline bounds one pass of the package's tests: their clean run takes
// about 0.4 s, and Gremlins runs them without -race. A looping mutant's test
// binary grows by tens of MiB a second, so the bound stays short.
const deadline = 10 * time.Second
