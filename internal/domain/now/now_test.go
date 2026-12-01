package now_test

import (
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/now"
)

// TestWithheldOnBothSides: untimed past the counted trips, a typical delay
// over ten minutes with trips counted, else shown; a typical delay with no
// trip counted withholds nothing.
func TestWithheldOnBothSides(t *testing.T) {
	ten, eleven := 600, 601
	for _, c := range []struct {
		observed, untimed int
		median            *int
		want              string
	}{
		{5, 6, nil, "untimed"}, {6, 6, nil, ""}, {5, 0, &eleven, "implausible"}, {5, 0, &ten, ""}, {0, 0, &eleven, ""}, {5, 0, nil, ""},
	} {
		if got := now.Withheld(c.observed, c.untimed, c.median); got != c.want {
			t.Errorf("Withheld(%d, %d, %v) = %q, want %q", c.observed, c.untimed, c.median, got, c.want)
		}
	}
}

// TestPunctualityTypicalDelayOnlyWithTrips: a Land with trips counted gives
// its typical delay in whole minutes, one without gives none; a city
// without a stated delay gives none; the three cities with the most trips,
// withheld ones left out.
func TestPunctualityTypicalDelayOnlyWithTrips(t *testing.T) {
	median, late := 150, 9000
	berlin, hamburg, koeln, muenchen, bremen := "Berlin", "Hamburg", "Köln", "München", "Bremen"
	p, _ := now.BuildPunctuality([]now.AreaRow{
		{Level: "land", Area: "11", Observed: 10, Late: 2, MedianWorstS: &median},
		{Level: "land", Area: "02", MedianWorstS: &median},
		{Level: "city", Area: "11000", Name: &berlin, Observed: 40},
		{Level: "city", Area: "02000", Name: &hamburg, Observed: 30, MedianWorstS: &median},
		{Level: "city", Area: "05315", Name: &koeln, Observed: 20},
		{Level: "city", Area: "09162", Name: &muenchen, Observed: 50, MedianWorstS: &late},
		{Level: "city", Area: "04011", Name: &bremen, Observed: 10},
	}, time.Minute)
	be, hh := p.Lands[10], p.Lands[1]
	if be.TypicalDelayMin == nil || *be.TypicalDelayMin != 3 || hh.TypicalDelayMin != nil || be.SharePct != 20 {
		t.Errorf("Länder %+v %+v", be, hh)
	}
	if len(p.Cities) != 3 || p.Cities[0].Code != "11000" || p.Cities[0].TypicalDelayMin != nil ||
		p.Cities[1].Code != "02000" || *p.Cities[1].TypicalDelayMin != 3 || p.Cities[2].Code != "05315" {
		t.Errorf("cities %+v", p.Cities)
	}
}
