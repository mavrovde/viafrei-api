package transit

import (
	"fmt"
	"reflect"
	"sync"
	"testing"
)

// Boards are built at once on many requests (a place's cards read its stop
// boards beside its station board): ChoicesOf, which orders the choices
// with the German collation, answers each the same as alone. A collator
// holds its iterators' state and is not safe for concurrent use; under
// -race a shared one fails this test, and in prod it panicked the process.
func TestBoardChoicesAreBuiltAtOnceOnManyRequests(t *testing.T) {
	tracks := map[string]bool{"1": true, "2": true}
	var placed []Placed
	for i := range 40 {
		d := row(fmt.Sprintf("RE %d", i%7), fmt.Sprintf("Ziel %c%d", 'Z'-rune(i%26), i), fmt.Sprint(1+i%2), 106, i%60)
		placed = append(placed, PlaceRow(d, tracks, false))
	}
	alone := ChoicesOf(placed, BoardFilter{}, tracks, nil)
	if len(alone.Names) < 2 || len(alone.Destinations) < 2 {
		t.Fatalf("too few to order: %+v", alone)
	}
	var wg sync.WaitGroup
	got := make([]BoardChoices, 16)
	for i := range got {
		wg.Go(func() {
			for range 50 {
				got[i] = ChoicesOf(placed, BoardFilter{}, tracks, nil)
			}
		})
	}
	wg.Wait()
	for i, c := range got {
		if !reflect.DeepEqual(c, alone) {
			t.Fatalf("request %d: %+v, alone %+v", i, c, alone)
		}
	}
}
