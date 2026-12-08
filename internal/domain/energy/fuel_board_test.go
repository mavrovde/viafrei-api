package energy_test

import (
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

// The bound is three a Land, a constant (FB3), and the board's windows are
// the platform's: three days held.
func TestFuelBoardBounds(t *testing.T) {
	if energy.FuelBoardPerLand != 3 || energy.FuelPriceHeldS != 259200 {
		t.Errorf("per Land %d, held %d", energy.FuelBoardPerLand, energy.FuelPriceHeldS)
	}
}

// The board lists every Land in key order, each with its first three rows
// and its first row's count; the row of no Land is the unplaced count, never
// a station (buildFuelBoard).
func TestBuildFuelBoard(t *testing.T) {
	s := func(v string) *string { return &v }
	nw, by := "05", "09"
	row := func(land *string, name string, n int) energy.FuelBoardRow {
		return energy.FuelBoardRow{Land: land, Name: s(name), City: s("Köln"), LandCount: n,
			TownPlaces: []energy.FuelTown{{AGS: "05315000", Name: "Köln"}}}
	}
	b := energy.BuildFuelBoard([]energy.FuelBoardRow{
		row(&nw, "a", 5), row(&nw, "b", 5), row(&nw, "c", 5), row(&nw, "d", 5),
		row(&by, "e", 1),
		{LandCount: 3},
	}, 30*time.Minute)
	if len(b.Lands) != 16 || b.Unplaced != 3 || b.WindowS != 1800 || b.HeldS != 259200 {
		t.Fatalf("board %+v", b)
	}
	for i, l := range b.Lands {
		if want := []string{"01", "02", "03", "04", "05", "06", "07", "08", "09", "10", "11", "12", "13", "14", "15", "16"}[i]; l.AGS != want || l.Name == "" || l.NameEn == "" || l.Stations == nil {
			t.Errorf("land %d: %+v", i, l)
		}
	}
	n := b.Lands[4]
	if n.Name != "Nordrhein-Westfalen" || n.NameEn != "North Rhine-Westphalia" || n.Held != 5 || len(n.Stations) != 3 || *n.Stations[2].Name != "c" ||
		n.Stations[0].Town == nil || n.Stations[0].Town.AGS != "05315000" {
		t.Errorf("NRW %+v", n)
	}
	if b.Lands[8].Held != 1 || len(b.Lands[8].Stations) != 1 || b.Lands[0].Held != 0 || len(b.Lands[0].Stations) != 0 {
		t.Errorf("Bayern %+v, Schleswig-Holstein %+v", b.Lands[8], b.Lands[0])
	}
	if b := energy.BuildFuelBoard(nil, 100*time.Hour); b.HeldS != 360000 || b.Unplaced != 0 {
		t.Errorf("a longer cache window holds as long: %+v", b)
	}
}

// A station's town is the first stored Gemeinde its town names, as TownOf
// links it; none without places or a town.
func TestFuelTownOf(t *testing.T) {
	s := func(v string) *string { return &v }
	places := []energy.FuelTown{{AGS: "0731", Name: "Frankfurt"}, {AGS: "06412000", Name: "Frankfurt am Main"}}
	if got := energy.FuelTownOf(s("Frankfurt"), places); got == nil || got.AGS != "06412000" || got.Name != "Frankfurt am Main" {
		t.Errorf("Frankfurt: %+v", got)
	}
	for _, c := range []struct {
		city   *string
		places []energy.FuelTown
	}{{nil, places}, {s("Frankfurt"), nil}, {s("Offenbach"), places}} {
		if got := energy.FuelTownOf(c.city, c.places); got != nil {
			t.Errorf("%v: %+v", c.city, got)
		}
	}
}

// The summary keeps every grade in its order with the town its cheapest
// station names; the sample is the first grade's (in order) that holds a
// median, its window ending at the newest observation any grade with a
// figure shows when that is newer than the median's own end (fuelTile).
func TestBuildFuelSummary(t *testing.T) {
	at := time.Date(2026, 3, 29, 12, 0, 0, 0, time.UTC)
	ts := func(m int) *time.Time { v := at.Add(time.Duration(m) * time.Minute); return &v }
	s := func(v string) *string { return &v }
	rows := []energy.FuelSummaryRow{
		// No figure: its newest price, though newest of all, ends no window.
		{Product: "diesel", LastSeen: ts(30)},
		// A price, no median: its observation is the newest shown.
		{Product: "e10", Price: s("1.599"), ObservedAt: ts(5), LastSeen: ts(1), City: s("Musterstadt"),
			TownPlaces: []energy.FuelTown{{AGS: "99999999", Name: "Musterstadt"}}},
		{Product: "e5", Price: s("1.699"), Median: s("1.749"), StationCount: 9, WindowFrom: ts(-20), WindowTo: ts(-2), ObservedAt: ts(-3), LastSeen: ts(-2)},
		{Product: "xx", Median: s("1.9"), StationCount: 4, WindowFrom: ts(-40), WindowTo: ts(-1)},
	}
	got := energy.BuildFuelSummary(rows)
	if len(got.Grades) != 4 || got.Grades[0].Product != "diesel" || got.Grades[3].Product != "xx" {
		t.Fatalf("grades %+v", got.Grades)
	}
	if tw := got.Grades[1].Town; tw == nil || tw.AGS != "99999999" || got.Grades[2].Town != nil {
		t.Errorf("towns %+v %+v", got.Grades[1].Town, got.Grades[2].Town)
	}
	if got.Sample == nil || got.Sample.Stations != 9 || !got.Sample.From.Equal(*ts(-20)) || !got.Sample.To.Equal(*ts(5)) {
		t.Errorf("sample %+v", got.Sample)
	}
	// The median's own end stands when nothing shown is newer.
	rows[1].Price, rows[1].ObservedAt, rows[1].LastSeen = nil, nil, nil
	if got := energy.BuildFuelSummary(rows); got.Sample == nil || !got.Sample.To.Equal(*ts(-2)) {
		t.Errorf("sample %+v", got.Sample)
	}
	// A newer price held for a grade with a figure ends the window too.
	rows[2].LastSeen = ts(7)
	if got := energy.BuildFuelSummary(rows); got.Sample == nil || !got.Sample.To.Equal(*ts(7)) {
		t.Errorf("sample %+v", got.Sample)
	}
	// No median, or a median with no window: no sample, every grade kept.
	if got := energy.BuildFuelSummary(rows[:2]); got.Sample != nil || len(got.Grades) != 2 {
		t.Errorf("no median %+v", got)
	}
	if got := energy.BuildFuelSummary([]energy.FuelSummaryRow{{Median: s("1.5"), WindowFrom: ts(0)}}); got.Sample != nil {
		t.Errorf("no window end %+v", got.Sample)
	}
	if got := energy.BuildFuelSummary([]energy.FuelSummaryRow{{Median: s("1.5"), WindowTo: ts(0)}}); got.Sample != nil {
		t.Errorf("no window start %+v", got.Sample)
	}
	if got := energy.BuildFuelSummary(nil); got.Grades == nil || len(got.Grades) != 0 || got.Sample != nil {
		t.Errorf("empty %+v", got)
	}
}

// The qualifier is today's tile's sentence, English for en, German else.
func TestFuelSummaryQualifier(t *testing.T) {
	if q := energy.FuelSummaryQualifier("en"); q != "These figures describe the stations ViaFrei observes — a sample, not every filling station in Germany. Each price is our last observation, with the time we made it." {
		t.Errorf("en %q", q)
	}
	for _, l := range []string{"de", "", "fr"} {
		if q := energy.FuelSummaryQualifier(l); q != "Diese Zahlen beschreiben die von ViaFrei beobachteten Tankstellen — eine Stichprobe, nicht jede Tankstelle in Deutschland. Jeder Preis ist unsere letzte Beobachtung, mit dem Zeitpunkt der Beobachtung." {
			t.Errorf("%q: %q", l, q)
		}
	}
}

// Towns names every Gemeinde the board's stations and the summary's grades
// name, the stations first, each a pointer into the board; none for none.
func TestFuelBoardTowns(t *testing.T) {
	a, b := &energy.FuelTown{AGS: "1"}, &energy.FuelTown{AGS: "2"}
	board := energy.FuelBoard{
		Lands:   []energy.FuelBoardLand{{Stations: []energy.FuelBoardStation{{Town: a}, {}}}, {Stations: []energy.FuelBoardStation{{Town: b}}}},
		Summary: energy.FuelSummary{Grades: []energy.FuelSummaryGrade{{}, {Town: a}}},
	}
	got := board.Towns()
	if len(got) != 3 || got[0] != a || got[1] != b || got[2] != a {
		t.Errorf("towns %v", got)
	}
	if got := (&energy.FuelBoard{}).Towns(); got != nil {
		t.Errorf("empty board: %v", got)
	}
}
