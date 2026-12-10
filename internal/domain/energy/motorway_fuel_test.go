package energy

import (
	"slices"
	"testing"
	"time"
)

var mfNow = time.Date(2026, 3, 29, 12, 0, 0, 0, time.UTC)

// mfRow is a station read at the anchor ord with a price observed at each
// of seen, reported open or closed with it as open says.
func mfRow(id string, ord int, open *bool, seen ...time.Time) MotorwayFuelRow {
	r := MotorwayFuelRow{FuelStationPage: FuelStationPage{FuelStation: FuelStation{ID: id}}, Ord: ord}
	for _, s := range seen {
		r.Prices = append(r.Prices, FuelPrice{Product: "e5", Price: 1.7, ObservedAt: s, Open: open})
	}
	return r
}

func mfIDs(s []MotorwayFuelStation) []string {
	var out []string
	for _, v := range s {
		out = append(out, v.ID)
	}
	return out
}

// A station is current by one price inside the window, closed by one
// reported closed; the priced come first, the rest fill in road order.
func TestMotorwayFuelStationsMarkAndFill(t *testing.T) {
	shut, open := false, true
	rows := []MotorwayFuelRow{
		mfRow("late", 9, nil),
		mfRow("old", 5, &open, mfNow.Add(-2*time.Hour)),
		mfRow("shut", 7, &shut, mfNow.Add(-time.Minute), mfNow.Add(-3*time.Hour)),
		mfRow("early", 1, nil),
		mfRow("mid", 6, nil),
	}
	got := MotorwayFuelStations(rows, mfNow, 30*time.Minute, 4)
	if !slices.Equal(mfIDs(got), []string{"early", "old", "mid", "shut"}) {
		t.Fatalf("%v", mfIDs(got))
	}
	if got[1].Current || got[1].Closed || !got[3].Current || !got[3].Closed || got[0].Priced() || !got[1].Priced() {
		t.Errorf("%+v", got)
	}
	if len(MotorwayFuelStations(nil, mfNow, time.Minute, MotorwayFuelMax)) != 0 {
		t.Error("none read, none listed")
	}
}

// More priced stations than the most are spread along the road, the
// unpriced left out; a most of one takes the first.
func TestMotorwayFuelSpreadsThePricedStations(t *testing.T) {
	var all []MotorwayFuelStation
	for i := range 7 {
		all = append(all, MotorwayFuelStation{MotorwayFuelRow: mfRow(string(rune('a'+i)), 7-i, nil, mfNow)})
	}
	all = append(all, MotorwayFuelStation{MotorwayFuelRow: mfRow("bare", 0, nil)})
	// In road order g f e d c b a: k·6/3 picks 0, 2, 4, 6.
	if got := mfIDs(SelectMotorwayFuel(all, 4)); !slices.Equal(got, []string{"g", "e", "c", "a"}) {
		t.Errorf("spread %v", got)
	}
	// k·6/4 is 0, 1.5, 3, 4.5, 6: halves round up as the platform rounds.
	if got := mfIDs(SelectMotorwayFuel(all, 5)); !slices.Equal(got, []string{"g", "e", "d", "b", "a"}) {
		t.Errorf("halves %v", got)
	}
	if got := mfIDs(SelectMotorwayFuel(all, 1)); !slices.Equal(got, []string{"g"}) {
		t.Errorf("one %v", got)
	}
}
