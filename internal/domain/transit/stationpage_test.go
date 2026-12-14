package transit_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

func TestStationAlertsAsToday(t *testing.T) {
	end := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
	rows := []transit.StationAlertRow{
		{ID: "sx:1", MessageKey: "sa:1", Header: "secondary", Lines: []string{"RE10", "RE2"}, CarriedBy: []string{"sx"}},
		{ID: "sa:1", MessageKey: "sa:1", Header: "primary", Until: &end, Lines: []string{"RE2", "RE10"}, CarriedBy: []string{"sa"}},
		{ID: "sa:2", MessageKey: "sa:2", Header: "at stop", StopIDs: []string{"de:1:1"}, CarriedBy: []string{"sa"}},
		{ID: "sa:3", MessageKey: "sa:3", Header: "elsewhere", StopIDs: []string{"de:9:9"}, Lines: []string{"X"}},
		{ID: "sa:4", MessageKey: "sa:2", Header: "twin", Lines: []string{"RE2"}, CarriedBy: []string{"sa", "sx"}},
	}
	got := transit.StationAlerts(rows, []string{"de:1:1"}, []string{"RE10", "RE2"})
	if len(got) != 2 || got[0].Header != "at stop" || !got[0].AtStation || !slices.Equal(got[0].Lines, []string{"RE2"}) ||
		!slices.Equal(got[0].CarriedBy, []string{"sa", "sx"}) {
		t.Fatalf("%+v", got)
	}
	if m := got[1]; m.Header != "primary" || m.Until != &end || m.AtStation || !slices.Equal(m.Lines, []string{"RE2", "RE10"}) || !slices.Equal(m.CarriedBy, []string{"sa", "sx"}) {
		t.Errorf("%+v", m)
	}
}

// A stop's Kreis is the five digits its DHID names; an id that is no DHID
// names none.
func TestKreisOfStopIDIsTheDHIDsFiveDigits(t *testing.T) {
	for id, want := range map[string]string{"de:05315:11201": "05315", "de:05315:11201:1:2": "05315", "de:0531:1": "", "8000207": "", "": ""} {
		if got := transit.KreisOfStopID(id); got != want {
			t.Errorf("%q: %q, want %q", id, got, want)
		}
	}
}

// A stop is told an alert naming one of its ids, with its lines whatever
// the alert's Kreise; one naming only its line, where the alert is placed
// in the stop's Kreis; never one naming only its line elsewhere.
func TestStopAlertsMatchALineOnlyInTheStopsKreis(t *testing.T) {
	stop := transit.NearStop{StopNear: transit.StopNear{StopIDs: []string{"de:05315:1", "x"}, Lines: []string{"RE9", "S1"}}}
	rows := []transit.StationAlertRow{
		{ID: "a", MessageKey: "a", Header: "named", StopIDs: []string{"de:05315:1"}, Lines: []string{"S1"}, Kreise: []string{"09162"}},
		{ID: "b", MessageKey: "b", Header: "line here", Lines: []string{"RE9"}, Kreise: []string{"05315", "05334"}},
		{ID: "c", MessageKey: "c", Header: "line elsewhere", Lines: []string{"S1"}, Kreise: []string{"09162"}},
	}
	got := transit.StopAlerts(rows, stop)
	if len(got) != 2 || got[0].Header != "named" || !got[0].AtStation || !slices.Equal(got[0].Lines, []string{"S1"}) ||
		got[1].Header != "line here" || got[1].AtStation || !slices.Equal(got[1].Lines, []string{"RE9"}) {
		t.Errorf("told %+v", got)
	}
	// The rows are not changed.
	if !slices.Equal(rows[2].Lines, []string{"S1"}) {
		t.Errorf("rows changed %+v", rows[2])
	}
}

// The pairs a stop is told alerts by are each of its Kreise with each of its
// lines, each once and sorted; its Kreise are its ids' in id order.
func TestKreisLinesPairEveryKreisWithEveryLine(t *testing.T) {
	got := transit.KreisLines([]string{"05334", "05315"}, []string{"S1", "RE9", "S1"})
	want := []transit.KreisLine{{"05315", "RE9"}, {"05315", "S1"}, {"05334", "RE9"}, {"05334", "S1"}}
	if !slices.Equal(got, want) {
		t.Errorf("%v", got)
	}
	if got := transit.KreisLines(nil, []string{"S1"}); got == nil || len(got) != 0 {
		t.Errorf("no Kreis: %v", got)
	}
	if got := transit.StopKreise(transit.NearStop{StopNear: transit.StopNear{StopIDs: []string{"de:05334:9", "x", "de:05315:1", "de:05334:2"}}}); !slices.Equal(got, []string{"05334", "05315"}) {
		t.Errorf("kreise %v", got)
	}
}
