package transit_test

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

func TestPickStopsAsToday(t *testing.T) {
	at := geo.Point{Lat: 50.94, Lon: 6.96}
	far := geo.Point{Lat: 50.95, Lon: 6.96}
	rows := []transit.StopNear{
		{Root: "1:hbf", Name: "Köln Hbf", Modes: []string{"rail", "sbahn"}, Metres: 900, At: far},
		{Root: "1:dom", Name: "Dom/Hbf", Family: "t1", Modes: []string{"tram"}, Metres: 100, At: at, Lines: []string{"5", "16"}, StopIDs: []string{"de:1:1"}},
		{Root: "2:dom2", Name: "Dom/Hbf", Family: "t2", Modes: []string{"bus"}, Metres: 120, At: at, Lines: []string{"132", "5"}, StopIDs: []string{"de:1:2", "de:1:1"}},
		{Root: "1:dom3", Name: "Dom/Hbf", Family: "t1", Modes: []string{"tram"}, Metres: 130, At: at},
		{Root: "1:dom", Name: "Dom/Hbf", Family: "t1", Modes: []string{"tram"}, Metres: 100, At: at},
		{Root: "1:markt", Name: "Markt", Modes: []string{"bus"}, Metres: 300, At: at},
		{Root: "1:markt2", Name: "Markt", Modes: []string{"bus"}, Metres: 2000, At: far},
		{Root: "1:aaa", Name: "Altstadt", Modes: []string{"bus"}, Metres: 300, At: at},
	}
	got := transit.PickStops(rows, 3)
	ids := func(ss []transit.NearStop) []string {
		var out []string
		for _, s := range ss {
			out = append(out, s.Root)
		}
		return out
	}
	// the station first, then the nearest; twins within 300 m merged, a far
	// namesake kept apart; a tie by German name order.
	if !slices.Equal(ids(got), []string{"1:hbf", "1:dom", "1:aaa"}) || !slices.Equal(got[1].Roots, []string{"1:dom", "2:dom2", "1:dom3"}) ||
		!slices.Equal(got[1].Families, []string{"t1", "t2"}) ||
		!slices.Equal(got[1].Modes, []string{"tram", "bus"}) || !slices.Equal(got[1].Lines, []string{"5", "16", "132"}) ||
		!slices.Equal(got[1].StopIDs, []string{"de:1:1", "de:1:2"}) || rows[1].Lines[1] != "16" {
		t.Errorf("%+v", got)
	}
	if got := transit.PickStops(rows[1:], 2); !slices.Equal(ids(got), []string{"1:dom", "1:aaa"}) {
		t.Errorf("no station: %v", ids(got))
	}
	if got := transit.PickStops(nil, 3); len(got) != 0 {
		t.Errorf("none: %v", got)
	}
}

func TestStopLinesAsTheBadgesListThem(t *testing.T) {
	ptr := func(s string) *string { return &s }
	s := transit.NearStop{StopNear: transit.StopNear{Modes: []string{"unknown", "tram", "bus"}, Lines: []string{"16", "2", "E", "N1"}}}
	calls := []transit.Departure{
		{Line: ptr(" 16 "), Mode: "subway"},
		{Line: ptr("16"), Mode: "tram"},
		{Line: ptr("E"), Mode: transit.Other},
		{Line: nil, Mode: "bus"},
		{Line: ptr("N1"), Mode: "bus"},
	}
	var got []string
	for _, l := range transit.StopLines(s, calls) {
		got = append(got, l.Line+"/"+string(l.Mode))
	}
	// numbers by value; a line's first departure's mode, else the stop's
	// first known mode.
	if want := []string{"2/tram", "16/subway", "E/tram", "N1/bus"}; !slices.Equal(got, want) {
		t.Errorf("%v", got)
	}
	if got := transit.StopLines(transit.NearStop{StopNear: transit.StopNear{Modes: []string{"x"}, Lines: []string{"1"}}}, nil); len(got) != 1 || got[0].Mode != "bus" {
		t.Errorf("no known mode: %+v", got)
	}
	if got := transit.StopLines(transit.NearStop{}, nil); len(got) != 0 {
		t.Errorf("none: %+v", got)
	}
}

func TestLandOf(t *testing.T) {
	if transit.LandOf("05315") != "05" || transit.LandOf("5") != "5" {
		t.Error(transit.LandOf("05315"))
	}
}
