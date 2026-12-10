package mapframe

import (
	"reflect"
	"testing"
)

func TestClipPolyline(t *testing.T) {
	box := Rect{0, 0, 10, 10}
	cases := []struct {
		name string
		in   []Pt
		want [][]Pt
	}{
		{"inside", []Pt{{1, 1}, {2, 2}, {3, 1}}, [][]Pt{{{1, 1}, {2, 2}, {3, 1}}}},
		{"crosses out and back", []Pt{{5, 5}, {15, 5}, {15, 6}, {5, 6}}, [][]Pt{{{5, 5}, {10, 5}}, {{10, 6}, {5, 6}}}},
		{"outside", []Pt{{-5, -5}, {-1, -1}}, nil},
		{"vertical outside", []Pt{{-1, 0}, {-1, 5}}, nil},
		{"vertical inside", []Pt{{1, 0}, {1, 5}}, [][]Pt{{{1, 0}, {1, 5}}}},
		{"passes through", []Pt{{-5, 5}, {15, 5}}, [][]Pt{{{0, 5}, {10, 5}}}},
		{"misses a corner", []Pt{{-1, 2}, {2, -12}}, nil},
		{"one point", []Pt{{1, 1}}, nil},
	}
	for _, c := range cases {
		if got := ClipPolyline(c.in, box); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
