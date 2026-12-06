package roads

import (
	"errors"
	"slices"
	"testing"
)

// A stretch is read on the register: between the two exits in road order,
// whichever is named first, from the first or to the last junction when one
// is not named; the whole road is no stretch; an id that is no junction of
// the road is refused, never guessed.
func TestAStretchIsReadOnTheRegister(t *testing.T) {
	r := Register{Junctions: []RegisterJunction{{Code: 10, Lat: 50, Lon: 8}, {Code: 11, Lat: 50.1, Lon: 8.1}, {Code: 12, Lat: 50.2, Lon: 8.2}, {Code: 13, Lat: 50.3, Lon: 8.3}}}
	for _, c := range []struct {
		q      StretchQuery
		lo, hi int
		codes  []int32
	}{
		{StretchQuery{From: "58:1:12", To: "58:1:11"}, 2, 3, []int32{11, 12}},
		{StretchQuery{From: "58:1:11"}, 2, 4, []int32{11, 12, 13}},
		{StretchQuery{To: "58:1:12"}, 1, 3, []int32{10, 11, 12}},
		{StretchQuery{From: "58:1:12", To: "58:1:12"}, 3, 3, []int32{12}},
	} {
		st, err := StretchOf(r, c.q)
		if err != nil || st == nil || st.Lo != c.lo || st.Hi != c.hi || !slices.Equal(st.Codes, c.codes) || len(st.Lats) != 4 || st.Lons[3] != 8.3 {
			t.Errorf("%+v: %+v %v", c.q, st, err)
		}
	}
	for _, q := range []StretchQuery{{}, {From: "58:1:10", To: "58:1:13"}, {From: "58:1:10"}, {To: "58:1:13"}} {
		if st, err := StretchOf(r, q); st != nil || err != nil {
			t.Errorf("%+v: the whole road %+v %v", q, st, err)
		}
	}
	for _, q := range []StretchQuery{{From: "58:1:99"}, {To: "58:2:11"}, {From: "58:1:10", To: "x"}, {From: "58:1:1x"}} {
		if _, err := StretchOf(r, q); !errors.Is(err, ErrUnknownExit) {
			t.Errorf("%+v: %v", q, err)
		}
	}
	if _, err := StretchOf(Register{}, StretchQuery{From: "58:1:10"}); !errors.Is(err, ErrUnknownExit) {
		t.Errorf("no register: %v", err)
	}
}
