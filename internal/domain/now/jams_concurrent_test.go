package now

import (
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"
)

// The jams are built at once on many requests: BuildJams, which orders
// jams at the same distance by their id's collation, answers each the same
// as alone. A collator is not safe for concurrent use; under -race a shared
// one fails this test.
func TestJamsAreBuiltAtOnceOnManyRequests(t *testing.T) {
	ab := "autobahn"
	var many []MotorwayJamRow
	for i := range 30 {
		many = append(many, MotorwayJamRow{City: 1 + i%3, Family: &ab, Road: "A1", ID: fmt.Sprintf("w%c%d", 'z'-rune(i), i), DistanceM: i / 5, Total: 10})
	}
	checked := t0.Add(-time.Minute)
	var police []PoliceJamRow
	for c := 1; c <= 3; c++ {
		police = append(police, PoliceJamRow{City: c, CurrentFeeds: []string{"nms_events"}, CheckedAt: &checked})
	}
	alone, _ := BuildJams(police, JamPoliceFamilies(), many, true, time.Hour)
	if len(alone.Longest) == 0 {
		t.Fatalf("no jams to order: %+v", alone)
	}
	var wg sync.WaitGroup
	got := make([]JamsFigures, 16)
	for i := range got {
		wg.Go(func() {
			for range 50 {
				got[i], _ = BuildJams(police, JamPoliceFamilies(), many, true, time.Hour)
			}
		})
	}
	wg.Wait()
	for i, f := range got {
		if !reflect.DeepEqual(f, alone) {
			t.Fatalf("request %d: %+v, alone %+v", i, f, alone)
		}
	}
}
