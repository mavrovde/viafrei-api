package transit_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// TestPickStops: the station first, then the nearest; twins within 300 m
// merged, a far namesake kept apart; a tie by German name order.
func TestPickStops(t *testing.T) {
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
	got := transit.PickStops(rows, 5000, 3)
	ids := func(ss []transit.NearStop) []string {
		var out []string
		for _, s := range ss {
			out = append(out, s.Root)
		}
		return out
	}
	if !slices.Equal(ids(got), []string{"1:hbf", "1:dom", "1:aaa"}) || !slices.Equal(got[1].Roots, []string{"1:dom", "2:dom2", "1:dom3"}) ||
		!slices.Equal(got[1].Families, []string{"t1", "t2"}) ||
		!slices.Equal(got[1].Modes, []string{"tram", "bus"}) || !slices.Equal(got[1].Lines, []string{"5", "16", "132"}) ||
		!slices.Equal(got[1].StopIDs, []string{"de:1:1", "de:1:2"}) || rows[1].Lines[1] != "16" {
		t.Errorf("%+v", got)
	}
	if got := transit.PickStops(rows[1:], 5000, 2); !slices.Equal(ids(got), []string{"1:dom", "1:aaa"}) {
		t.Errorf("no station: %v", ids(got))
	}
	if got := transit.PickStops(nil, 5000, 3); len(got) != 0 {
		t.Errorf("none: %v", got)
	}
}

// TestThePlatformsOfAStopAreOneStop: the platforms a timetable gives one by
// one (the root de:05913:766:3:03) are one stop at its nearest platform, with
// the modes, lines, stops and sources of all, those beyond the radius too;
// folded before the cuts, so they take no other stop's place
// (viafrei-web#358).
func TestThePlatformsOfAStopAreOneStop(t *testing.T) {
	at := geo.Point{Lat: 51.53, Lon: 7.45}
	row := func(root, name, mode, line string, m float64) transit.StopNear {
		return transit.StopNear{Root: root, Name: name, Family: "f" + root[:1], Modes: []string{mode}, Metres: m, At: at, Lines: []string{line}, StopIDs: []string{root[2:]}}
	}
	var rows []transit.StopNear
	for i := range 9 {
		rows = append(rows, row(fmt.Sprintf("1:de:05913:766:3:0%d", i), "ZOB", "bus", fmt.Sprint(i), float64(10+i)))
	}
	rows = append(rows, row("2:de:05913:766:4:1", "ZOB Steig 9", "tram", "T", 420), row("1:de:05913:9:1:1", "Fern", "bus", "9", 410),
		row("1:noplace", "Ohne", "bus", "8", 60))
	for i := range 9 {
		rows = append(rows, row(fmt.Sprintf("1:de:05913:80%d", i), fmt.Sprintf("Halt %d", i), "bus", "7", float64(100+i)))
	}
	got := transit.PickStops(rows, 400, 20)
	var roots []string
	for _, s := range got {
		roots = append(roots, s.Root)
	}
	// eight of a mode: the bus station, the stop without a place and six more
	if want := []string{"1:de:05913:766:3:00", "1:noplace", "1:de:05913:800", "1:de:05913:801", "1:de:05913:802", "1:de:05913:803", "1:de:05913:804", "1:de:05913:805"}; !slices.Equal(roots, want) {
		t.Fatalf("%v, want %v", roots, want)
	}
	s := got[0]
	if s.Name != "ZOB" || s.Metres != 10 || len(s.Roots) != 10 || len(s.StopIDs) != 10 || !slices.Equal(s.Modes, []string{"bus", "tram"}) ||
		!slices.Equal(s.Lines, []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "T"}) || !slices.Equal(s.Families, []string{"f1", "f2"}) {
		t.Errorf("%+v", s)
	}
	// its calls are read once a station of each timetable
	if r := transit.StationRoots(s); !slices.Equal(r, []string{"1:de:05913:766:3:00", "2:de:05913:766:4:1"}) {
		t.Errorf("roots read %v", r)
	}
	if r := transit.StationRoots(got[1]); !slices.Equal(r, []string{"1:noplace"}) {
		t.Errorf("roots read %v", r)
	}
	if got := transit.PickStops(rows, 400, 2); len(got) != 2 || got[1].Root != "1:noplace" {
		t.Errorf("cut at two: %+v", got)
	}
}

// TestAStopPlaceIsOneStopsAlone: a stop place merged into a stop of its name
// stays with it, also by a platform of another name, so no two stops listed
// share a page.
func TestAStopPlaceIsOneStopsAlone(t *testing.T) {
	at := geo.Point{Lat: 51.53, Lon: 7.45}
	row := func(root, name string, m float64) transit.StopNear {
		return transit.StopNear{Root: root, Name: name, Modes: []string{"bus"}, Metres: m, At: at}
	}
	got := transit.PickStops([]transit.StopNear{row("1:de:05913:1:1", "Markt", 10), row("1:de:05913:2:1", "Markt", 20),
		row("1:de:05913:2:2", "Markt Nord", 30), row("1:de:05913:3", "Markt Nord", 40)}, 400, 8)
	if len(got) != 2 || !slices.Equal(got[0].Roots, []string{"1:de:05913:1:1", "1:de:05913:2:1", "1:de:05913:2:2"}) || got[1].Root != "1:de:05913:3" {
		t.Errorf("%+v", got)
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
