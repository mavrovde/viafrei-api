package roads

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

// The platform's state rule (motorwayStateOf), case for case: a closure over
// a jam over roadworks, warnings alone are free, no count is no state.
func TestMapStateOfIsThePlatformsRule(t *testing.T) {
	c := func(closures, jams, warnings, roadworks int) *SituationCounts {
		return &SituationCounts{Closures: closures, Jams: jams, Warnings: warnings, Roadworks: roadworks}
	}
	for _, tc := range []struct {
		name string
		in   *SituationCounts
		want MapState
	}{
		{"closure over jam and roadworks", c(1, 3, 0, 2), MapClosure},
		{"jam over roadworks", c(0, 3, 0, 2), MapJam},
		{"roadworks over warnings", c(0, 0, 4, 2), MapRoadworks},
		{"warnings alone are free", c(0, 0, 4, 0), MapFree},
		{"nothing is free", c(0, 0, 0, 0), MapFree},
		{"one closure alone", c(1, 0, 0, 0), MapClosure},
		{"one jam alone", c(0, 1, 0, 0), MapJam},
		{"one roadworks alone", c(0, 0, 0, 1), MapRoadworks},
	} {
		got := MapStateOf(tc.in)
		if got == nil || *got != tc.want {
			t.Errorf("%s: %v, want %s", tc.name, got, tc.want)
		}
	}
	if got := MapStateOf(nil); got != nil {
		t.Errorf("no count: %v, want nil", *got)
	}
}

// The counts statement's rows folded as the summary counts: the warnings
// are those that are not jams, announced entries and unknown kinds count
// nothing, and a road without a row is all zeros.
func TestFrameCountsOfFoldsAsTheSummary(t *testing.T) {
	got := FrameCountsOf([]MotorwayCountRow{
		{Kind: "warning", N: 5, Jams: 2, Announced: 9},
		{Kind: "closure", N: 1, Announced: 4},
		{Kind: "roadworks", N: 3},
		{Kind: "other", N: 7},
	})
	if want := (SituationCounts{Closures: 1, Jams: 2, Warnings: 3, Roadworks: 3}); got != want {
		t.Errorf("folded %+v, want %+v", got, want)
	}
	// more jams than warnings never counts below zero
	if got := FrameCountsOf([]MotorwayCountRow{{Kind: "warning", N: 1, Jams: 2}}); got != (SituationCounts{Jams: 2}) {
		t.Errorf("jams over n: %+v", got)
	}
	if got := FrameCountsOf(nil); got != (SituationCounts{}) {
		t.Errorf("no rows: %+v", got)
	}
}

// Each road's chains of two points or more, in road order; a road of one
// lone point has no line; the roads in number order.
func TestMapLinesOfDrawsEveryChainOfTwoPoints(t *testing.T) {
	pt := func(code, next int, lon float64) LCLPoint { return LCLPoint{Code: code, Next: next, Lat: 50, Lon: lon} }
	got := MapLinesOf(map[string][]LCLPoint{
		"A10": {pt(1, 2, 9.0), pt(2, 0, 9.1)},
		"A2":  {pt(1, 2, 8.0), pt(2, 3, 8.1), pt(3, 0, 8.2), pt(5, 0, 8.4), pt(7, 8, 8.6), pt(8, 0, 8.7)},
		"A9":  {pt(1, 0, 7.0)},
		"A1":  {pt(4, 3, 6.1), pt(3, 0, 6.0)},
	})
	ll := func(lons ...float64) []LatLon {
		out := make([]LatLon, len(lons))
		for i, l := range lons {
			out[i] = LatLon{Lat: 50, Lon: l}
		}
		return out
	}
	want := []MapLine{
		{Road: "A1", Chains: [][]LatLon{ll(6.1, 6.0)}},
		{Road: "A2", Chains: [][]LatLon{ll(8.0, 8.1, 8.2), ll(8.6, 8.7)}},
		{Road: "A10", Chains: [][]LatLon{ll(9.0, 9.1)}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("lines %+v\nwant %+v", got, want)
	}
	if got := MapLinesOf(nil); got == nil || len(got) != 0 {
		t.Errorf("none: %#v", got)
	}
}

func TestCompareRoadsIsNumberOrder(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{{"A1", "A2", -1}, {"A2", "A10", -1}, {"A10", "A9", 1}, {"A100", "A99", 1}, {"A7", "A7", 0}, {"A3", "A1", 1}} {
		if got := CompareRoads(tc.a, tc.b); got != tc.want {
			t.Errorf("%s vs %s: %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func berlinAt(t *testing.T, s string) time.Time {
	t.Helper()
	at, err := time.ParseInLocation("2006-01-02 15:04", s, berlinZone)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func hoursOf(fs []FrameHour) []int {
	out := []int{}
	for _, f := range fs {
		out = append(out, f.Hour)
	}
	return out
}

// The past full hours of today, Berlin: the current hour once it has begun,
// not at its very instant; the hour the clocks skip in spring is not
// offered; the doubled autumn hour is offered once, at its later instant.
func TestFrameHoursAreThePastFullHoursOfTheBerlinDay(t *testing.T) {
	now := berlinAt(t, "2026-12-05 03:20")
	got := FrameHours(now)
	if !reflect.DeepEqual(hoursOf(got), []int{0, 1, 2, 3}) {
		t.Fatalf("hours %v", hoursOf(got))
	}
	if !got[3].At.Equal(berlinAt(t, "2026-12-05 03:00")) || !got[0].At.Equal(berlinAt(t, "2026-12-05 00:00")) {
		t.Errorf("instants %v", got)
	}
	// exactly at a full hour, that hour is not past yet
	if h := hoursOf(FrameHours(berlinAt(t, "2026-12-05 03:00"))); !reflect.DeepEqual(h, []int{0, 1, 2}) {
		t.Errorf("at 03:00: %v", h)
	}
	// midnight exactly: nothing yet
	if h := FrameHours(berlinAt(t, "2026-12-05 00:00")); len(h) != 0 {
		t.Errorf("at midnight: %v", h)
	}
	// 29 March 2026: 02:00 does not exist on the Berlin clock
	spring := FrameHours(time.Date(2026, 3, 29, 3, 30, 0, 0, time.UTC)) // 05:30 CEST
	if h := hoursOf(spring); !reflect.DeepEqual(h, []int{0, 1, 3, 4, 5}) {
		t.Errorf("spring: %v", h)
	}
	// 25 October 2026: 02:00 happens twice; it is offered once, at 01:00 UTC
	autumn := FrameHours(time.Date(2026, 10, 25, 4, 30, 0, 0, time.UTC)) // 05:30 CET
	if h := hoursOf(autumn); !reflect.DeepEqual(h, []int{0, 1, 2, 3, 4, 5}) {
		t.Fatalf("autumn: %v", h)
	}
	if !autumn[2].At.Equal(time.Date(2026, 10, 25, 1, 0, 0, 0, time.UTC)) {
		t.Errorf("the doubled hour at %v", autumn[2].At.UTC())
	}
	// between the two 02:00s: the first has passed, the later one not yet
	between := FrameHours(time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC)) // 02:30 CEST
	if h := hoursOf(between); !reflect.DeepEqual(h, []int{0, 1}) {
		t.Errorf("between the two: %v", h)
	}
}

func TestFrameHourOfAnswersAnOfferedHourOnly(t *testing.T) {
	now := berlinAt(t, "2026-12-05 03:20")
	f, err := FrameHourOf(now, 2)
	if err != nil || f.Hour != 2 || !f.At.Equal(berlinAt(t, "2026-12-05 02:00")) {
		t.Errorf("hour 2: %+v %v", f, err)
	}
	for _, h := range []int{4, 23, -1, 24} {
		if _, err := FrameHourOf(now, h); !errors.Is(err, ErrNoSuchHour) {
			t.Errorf("hour %d: %v", h, err)
		}
	}
}
