package energy_test

import (
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/openinghours"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func TestRankFuelOpenAtAndWholeDay(t *testing.T) {
	req.Covers(t, "FR-ENERGY-002")
	berlin, _ := time.LoadLocation("Europe/Berlin")
	now := time.Date(2026, 3, 30, 12, 0, 0, 0, berlin)
	yes, no := true, false
	day := []openinghours.OpeningTime{{Text: "täglich", Start: "06:00", End: "22:00"}}
	stations := []energy.FuelStation{
		{ID: "always", Hours: openinghours.Hours{WholeDay: &yes}},
		{ID: "day", Hours: openinghours.Hours{WholeDay: &no, Times: day}},
		{ID: "unknown"},
		{ID: "unreadable", Hours: openinghours.Hours{Times: []openinghours.OpeningTime{{Text: "nach Absprache", Start: "1", End: "2"}}}},
	}
	a := energy.RankFuel(stations, energy.FuelQuery{OpenAt: "23:30", Limit: 5}, now)
	if len(a.Stations) != 1 || a.Stations[0].ID != "always" || a.DroppedClosed != 1 || a.DroppedUnknown != 2 || a.OpenAt == nil ||
		!a.OpenAt.Equal(time.Date(2026, 3, 30, 23, 30, 0, 0, berlin)) {
		t.Errorf("open at: %+v", a)
	}
	a = energy.RankFuel(stations, energy.FuelQuery{OpenAt: "07:00", WholeDay: true, Limit: 5}, now)
	if len(a.Stations) != 1 || a.DroppedNotWholeDay != 3 || a.DroppedUnknown != 0 {
		t.Errorf("whole day: %+v", a)
	}
	a = energy.RankFuel(stations, energy.FuelQuery{OpenAt: "07:00", Limit: 5}, now)
	if len(a.Stations) != 2 || a.DroppedUnknown != 2 {
		t.Errorf("morning: %+v", a)
	}
	if a = energy.RankFuel(stations, energy.FuelQuery{OpenAt: "25:00", Limit: 5}, now); a.OpenAt != nil || len(a.Stations) != 4 {
		t.Errorf("an unresolvable time filters nothing: %+v", a)
	}
}
