package pace_test

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/mavrovde/viafrei-api/internal/testkit/pace"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func TestMedianIsTheMiddleMeasurement(t *testing.T) {
	req.Covers(t, "TST-012")
	for _, c := range []struct {
		in   []int
		want int
	}{{nil, 0}, {[]int{7}, 7}, {[]int{9, 1, 5}, 5}, {[]int{4, 1, 3, 2}, 3}} {
		if got := pace.Median(c.in); got != c.want {
			t.Errorf("%v: %d, want %d", c.in, got, c.want)
		}
	}
}

// The lower of two machines' medians is judged, whichever machine it is.
func TestAcrossIsTheLowerMedian(t *testing.T) {
	req.Covers(t, "TST-012")
	if pace.Across(1, 2) != 1 || pace.Across(2, 1) != 1 {
		t.Error(pace.Across(1, 2), pace.Across(2, 1))
	}
}

// One slow moment of the machine is measured away; code that is slow is slow
// each time and stays past the bound.
func TestASlowMomentPassesAndSlowCodeDoesNot(t *testing.T) {
	req.Covers(t, "TST-012")
	const bound = 100 * time.Millisecond
	for name, c := range map[string]struct {
		takes    []time.Duration
		judged   time.Duration
		within   bool
		measured int
	}{
		"at the bound":       {[]time.Duration{bound}, bound, true, 1},
		"one slow moment":    {[]time.Duration{250 * time.Millisecond, 40 * time.Millisecond, 60 * time.Millisecond}, 60 * time.Millisecond, true, 3},
		"slow code":          {[]time.Duration{101 * time.Millisecond, 102 * time.Millisecond, 103 * time.Millisecond}, 102 * time.Millisecond, false, 3},
		"slow more than not": {[]time.Duration{300 * time.Millisecond, 10 * time.Millisecond, 200 * time.Millisecond}, 200 * time.Millisecond, false, 3},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				n := 0
				judged, ok := pace.Within(bound, func() time.Duration {
					start := time.Now()
					time.Sleep(c.takes[n]) // the planted code
					n++
					return time.Since(start)
				})
				if judged != c.judged || ok != c.within || n != c.measured {
					t.Errorf("judged %s, within %t, %d measurements", judged, ok, n)
				}
			})
		})
	}
}
