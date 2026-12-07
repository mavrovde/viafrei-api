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
