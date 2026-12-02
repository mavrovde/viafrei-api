package roads

import (
	"strings"
	"testing"
)

func TestTheOperatorsSubtitleSignsTheDestination(t *testing.T) {
	p := func(s string) *string { return &s }
	for _, c := range []struct {
		in   *string
		want string
	}{
		{p(" Frankfurt -> Köln"), "Köln"},
		{p("Nürnberg   --> München "), "München"},
		{p("A -> B -> C"), "B -> C"},
		{p("Würzburg -> Frankfurt, zwischen X und Y"), "Frankfurt, zwischen X und Y"},
		{p("beiden Richtungen -> X"), ""},
		{p("Köln Richtung Bonn"), ""},
		{p("-> München"), ""},
		{p("Ort -> "), ""},
		{p("A -> " + strings.Repeat("x", 60)), strings.Repeat("x", 60)},
		{p("A -> " + strings.Repeat("x", 61)), ""},
		{p("A -> " + strings.Repeat("x", 95)), ""},
		{p("A -> " + strings.Repeat("x", 58) + "🚗"), strings.Repeat("x", 58) + "🚗"},
		{p("A -> " + strings.Repeat("x", 59) + "🚗"), ""},
		{p("A → B -> C"), "B → C"},
		{nil, ""},
	} {
		got := OperatorTowards(c.in)
		if (got == nil) != (c.want == "") || got != nil && *got != c.want {
			t.Errorf("%v: %v, want %q", c.in, got, c.want)
		}
	}
}
