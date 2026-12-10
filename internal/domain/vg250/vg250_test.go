package vg250

import (
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/mapframe"
)

func TestParsePath(t *testing.T) {
	got := ParsePath("M1 2l1 1L4 4 5 5zm1 1l1 0m2 2 1 1")
	want := [][]mapframe.Pt{
		{pt(1, 2), pt(2, 3), pt(4, 4), pt(5, 5)},
		{pt(6, 6), pt(7, 6)},
		{pt(9, 8), pt(10, 9)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%v, want %v", got, want)
	}
	if got := ParsePath("L1 1"); got != nil {
		t.Fatalf("a line before a move: %v", got)
	}
	if got := ParsePath("M1"); !reflect.DeepEqual(got, [][]mapframe.Pt{{pt(1, 0)}}) {
		t.Fatalf("a lone number: %v", got)
	}
}

func TestRuns(t *testing.T) {
	// A frame on the asset's first national arc (M175.34 7.94l1.28 0.34l4.78-0.94).
	got := Runs(mapframe.Rect{X0: 175, Y0: 7, X1: 177, Y1: 9})
	if len(got) != 1 || got[0].Kind != "staat" || len(got[0].Runs) == 0 {
		t.Fatalf("%+v", got)
	}
	if got[0].Runs[0][0] != (mapframe.Pt{X: 175.34, Y: 7.94}) {
		t.Fatalf("first point %v", got[0].Runs[0][0])
	}
	if got := Runs(mapframe.Rect{X0: -900, Y0: -900, X1: -800, Y1: -800}); len(got) != 0 {
		t.Fatalf("a frame off Germany: %+v", got)
	}
	// A frame inside Germany crossed by Kreis lines only, and one by all three.
	kinds := func(r []KindRuns) []string {
		var out []string
		for _, k := range r {
			out = append(out, k.Kind)
		}
		return out
	}
	if got := kinds(Runs(mapframe.Rect{X0: 0, Y0: 0, X1: 700, Y1: 900})); !reflect.DeepEqual(got, Kinds) {
		t.Fatalf("all of Germany: %v", got)
	}
}

func pt(x, y float64) mapframe.Pt { return mapframe.Pt{X: x, Y: y} }

// TestPathTokensAreTheExpressions: the hand scanner finds the tokens the
// expression it replaced finds, on every arc of the asset and on the edges
// of its grammar.
func TestPathTokensAreTheExpressions(t *testing.T) {
	re := regexp.MustCompile(`[MmLlZz]|-?(?:\d+\.?\d*|\.\d+)(?:e-?\d+)?`)
	cases := []string{"", "-", "--1", ".", "..5", "-.5", "1.", "1.e", "1e", "1e-", "1e-5", "1e5e5", "-1.5e-2.5",
		"M1,2 3,4", "x1y2", "Mm Ll Zz", "1-2-3", "ä1ö-.5ü", "1E5", "0.5.5", "e5", "-e5"}
	same := func(t *testing.T, d string) {
		t.Helper()
		if got, want := pathTokens(d), re.FindAllString(d, -1); !slices.Equal(got, want) {
			t.Fatalf("%.80q: %q, the expression %q", d, got, want)
		}
	}
	for _, d := range cases {
		same(t, d)
	}
	// The arcs in subtests of 500: the expression's time on all of them adds
	// up past TST-012's bound, which holds each leaf.
	for from := 0; from < len(arcs); from += 500 {
		t.Run(strconv.Itoa(from), func(t *testing.T) {
			for _, a := range arcs[from:min(from+500, len(arcs))] {
				same(t, a.d)
			}
		})
	}
}
