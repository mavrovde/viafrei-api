package roads

import (
	"cmp"
	"math"
	"slices"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// SortByJunction orders items by the index at gives each of its junction
// (a negative index, placed at none, last), then by label in German order,
// keeping the order read among equals: the platform's byJunction on a
// motorway page.
func SortByJunction[T any](items []T, at func(T) int, label func(T) string) {
	german := collate.New(language.German)
	rank := func(v T) int {
		if k := at(v); k >= 0 {
			return k
		}
		return math.MaxInt
	}
	slices.SortStableFunc(items, func(a, b T) int {
		if c := cmp.Compare(rank(a), rank(b)); c != 0 {
			return c
		}
		return german.CompareString(label(a), label(b))
	})
}
