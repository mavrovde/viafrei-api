package store

import (
	"math"
	"testing"
	"time"
)

// The lasting roads are kept at their own cadence and never dropped as
// idle, each read under their own bound; no keeper without WithKeeper or
// with a cadence of 0.
func TestTheLastingRoadsAreKeptAtTheirOwnCadence(t *testing.T) {
	if s := (&Store{}).WithRoadsKeeper(24*time.Hour, 72*time.Hour, 30*time.Second); s.lastingKept != nil {
		t.Fatal("a store without a keeper keeps the lasting roads")
	}
	s := (&Store{nowFn: time.Now}).WithKeeper(time.Minute, 5*time.Minute, 10*time.Minute, 8*time.Second, 2)
	if s.WithRoadsKeeper(0, time.Hour, time.Minute); s.lastingKept != nil {
		t.Fatal("a cadence of 0 keeps the lasting roads")
	}
	for _, c := range []struct{ stale, want time.Duration }{{72 * time.Hour, 72 * time.Hour}, {time.Hour, 24 * time.Hour}} {
		set := s.WithRoadsKeeper(24*time.Hour, c.stale, 30*time.Second).lastingKept.set
		if set.refreshAt != 24*time.Hour || set.staleFor != c.want || set.idle != math.MaxInt64 || set.timeout != 30*time.Second || set.slots != s.nowKept.set.slots {
			t.Errorf("stale for %v: %+v", c.stale, set)
		}
	}
	if set := s.nowKept.set; set.refreshAt != time.Minute || set.timeout != 8*time.Second {
		t.Errorf("another keeper's cadence moved: %+v", set)
	}
}
