package store

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

// A row of the batched address read lands on its own record's slot; an
// ordinal outside the records asked is an error, never a panic or another
// record's slot (#402).
func TestAnAddressRowLandsOnItsOwnRecord(t *testing.T) {
	h := make(addressHits, 3)
	for _, i := range []int{1, 3} {
		if err := h.add(i, energy.AddressHit{Street: "s"}); err != nil {
			t.Fatalf("ordinal %d: %v", i, err)
		}
	}
	if len(h[0]) != 1 || len(h[1]) != 0 || len(h[2]) != 1 {
		t.Fatalf("slots %v", h)
	}
	for _, i := range []int{0, 4} {
		if err := h.add(i, energy.AddressHit{}); err == nil {
			t.Errorf("ordinal %d of 3 records was filed", i)
		}
	}
	if len(h[0]) != 1 || len(h[1]) != 0 || len(h[2]) != 1 {
		t.Errorf("a refused row changed the slots: %v", h)
	}
}
