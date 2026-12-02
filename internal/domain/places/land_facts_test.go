package places

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
)

func TestTheSixteenLänderBorderEachOtherBothWays(t *testing.T) {
	if len(landFacts) != 16 {
		t.Fatalf("%d Länder", len(landFacts))
	}
	for code, f := range landFacts {
		if f.AreaKm2 <= 0 || len(f.Capitals) == 0 || !slices.IsSorted(f.Neighbours) {
			t.Errorf("%s: %+v", code, f)
		}
		for _, c := range f.Capitals {
			if len(c.AGS) != 8 || c.AGS[:2] != code {
				t.Errorf("%s: capital %+v", code, c)
			}
		}
		for _, n := range f.Neighbours {
			if !slices.Contains(landFacts[n].Neighbours, code) {
				t.Errorf("%s borders %s, not back", code, n)
			}
		}
	}
	if f, ok := FactsOf("04"); !ok || f.AreaKm2 != 419.61 || len(f.Capitals) != 2 || f.Capitals[1].Name != "Bremerhaven" {
		t.Errorf("Bremen %+v", f)
	}
	if f, ok := FactsOf("05"); !ok || f.AreaKm2 != 34112.65 || !slices.Equal(f.Neighbours, []string{"03", "06", "07"}) {
		t.Errorf("NRW %+v", f)
	}
	if _, ok := FactsOf("17"); ok {
		t.Error("17")
	}
}

func TestATownsLampIsItsWorstSituation(t *testing.T) {
	long, short := 1800, 1799
	for _, c := range []struct {
		counts TownCounts
		want   ampel.Lamp
	}{
		{TownCounts{}, ampel.LampGreen},
		{TownCounts{Roadworks: 3}, ampel.LampAmber},
		{TownCounts{Warnings: 1}, ampel.LampAmber},
		{TownCounts{Jams: 1}, ampel.LampAmber},
		{TownCounts{Jams: 2, WorstJamDelayS: &short}, ampel.LampAmber},
		{TownCounts{Jams: 2, WorstJamDelayS: &long}, ampel.LampRed},
		{TownCounts{Jams: 1, WorstJamDelayS: &long}, ampel.LampRed},
		{TownCounts{Closures: 1}, ampel.LampRed},
		{TownCounts{Closures: 1, Roadworks: 5}, ampel.LampRed},
	} {
		if got := c.counts.Lamp(); got != c.want {
			t.Errorf("%+v: %s, want %s", c.counts, got, c.want)
		}
	}
}
