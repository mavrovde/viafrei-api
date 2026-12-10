package energy_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// The figure states each MTS-K grade whose sample reaches the least, in the
// rows' order, with the tile's figures unchanged; a thinner grade, one with
// no current price, and a grade outside the three are left out.
func TestFuelNationalStatesTheWidelySampledGrades(t *testing.T) {
	req.Covers(t, "FR-ENERGY-008")
	s := func(v string) *string { return &v }
	at := time.Date(2026, 3, 29, 1, 30, 0, 0, time.UTC)
	from, to, seen := at.Add(-20*time.Minute), at.Add(-time.Minute), at.Add(-5*time.Minute)
	row := func(p string, n int) energy.FuelSummaryRow {
		return energy.FuelSummaryRow{Product: p, Price: s("1.599"), Median: s("1.689"), StationCount: n, City: s("Musterstadt"),
			TownPlaces: []energy.FuelTown{{AGS: "99999999", Name: "Musterstadt"}}, ObservedAt: &seen, WindowFrom: &from, WindowTo: &to}
	}
	noMedian, noPrice, noSeen, noFrom, noTo := row("e5", 500), row("e5", 500), row("e5", 500), row("e5", 500), row("e5", 500)
	noMedian.Median, noPrice.Price, noSeen.ObservedAt, noFrom.WindowFrom, noTo.WindowTo = nil, nil, nil, nil, nil
	n := energy.BuildFuelNational([]energy.FuelSummaryRow{row("diesel", 100), row("e10", 99), row("lpg", 900), noMedian, noPrice, noSeen, noFrom, noTo, row("e5", 101)},
		30*time.Minute, 100)
	if n.WindowS != 1800 || len(n.Grades) != 2 || n.Grades[0].Product != "diesel" || n.Grades[1].Product != "e5" {
		t.Fatalf("figure %+v", n)
	}
	g := n.Grades[0]
	if g.Median != "1.689" || g.Price != "1.599" || g.Stations != 100 || !g.From.Equal(from) || !g.To.Equal(to) || !g.ObservedAt.Equal(seen) ||
		*g.City != "Musterstadt" || g.Town == nil || g.Town.AGS != "99999999" {
		t.Errorf("diesel %+v", g)
	}
	if towns := n.Towns(); len(towns) != 2 || towns[0] != n.Grades[0].Town {
		t.Errorf("towns %v", towns)
	}
	if !slices.Equal(energy.FuelNationalGrades, []string{"diesel", "e10", "e5"}) {
		t.Errorf("grades %v", energy.FuelNationalGrades)
	}
	// Nothing qualifies: an empty list, never nil, and no town.
	if e := energy.BuildFuelNational(nil, time.Hour, 1); e.Grades == nil || len(e.Grades) != 0 || e.Towns() != nil || e.WindowS != 3600 {
		t.Errorf("empty %+v", e)
	}
}
