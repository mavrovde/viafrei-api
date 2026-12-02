package roads

import (
	"slices"
	"testing"
)

// By junction, none last, then the label in German order (Ä beside A, not
// after Z), equals in the order read.
func TestSortByJunctionPlacesNoneLastAndNamesInGermanOrder(t *testing.T) {
	type item struct {
		at   int
		name string
	}
	items := []item{{-1, "Aal"}, {1, "Zoll"}, {1, "Ähre"}, {0, "Moor"}, {1, "Ähre"}, {-1, "Ast"}}
	SortByJunction(items, func(v item) int { return v.at }, func(v item) string { return v.name })
	var got []string
	for _, v := range items {
		got = append(got, v.name)
	}
	if want := []string{"Moor", "Ähre", "Ähre", "Zoll", "Aal", "Ast"}; !slices.Equal(got, want) {
		t.Errorf("sorted %v, want %v", got, want)
	}
}
