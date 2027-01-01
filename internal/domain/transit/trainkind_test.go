package transit_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func TestATrainsKindIsTheBoardsOnItsDay(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-002")
	s := func(v string) *string { return &v }
	at := time.Date(2026, 7, 1, 21, 30, 0, 0, time.UTC) // 23:30 in Berlin
	train := func(routeType int, line, number string, category *string, when time.Time) transit.Departure {
		return transit.Departure{Mode: "rail", RouteType: routeType, Line: s(line), TrainNumber: s(number), Category: category, PlannedAt: when, Families: []string{"t"}}
	}
	rows := []transit.Departure{
		train(101, "12", "000377", nil, at),
		train(101, "12", "377", nil, at.Add(time.Hour)), // the next day's run
		train(102, "IC", "002011", nil, at),             // its line says it
		train(102, "43", "60402", nil, at),              // named in two ways
		train(102, "43", "60403", nil, at),              // named by none
		train(101, "12", "000377", s("ECE"), at),        // has one
		train(106, "RE 1", "377", nil, at),              // a regional train
		train(101, "12", "3x7", nil, at),                // no number
		train(101, "12", "377", nil, at),                // the same train again
		train(101, "96", "962", nil, at),                // the boards say WB
	}
	rows[8].Families = []string{"t", transit.TrainBoardFamily()}
	if got := transit.TrainsWithoutKind(rows); !slices.Equal(got, []string{"377", "60402", "60403", "962"}) {
		t.Errorf("asked %v", got)
	}
	transit.NameTrains(rows, []transit.NamedTrain{
		{Number: "377", Category: "ICE", PlannedAt: at.Add(-5 * time.Hour)}, {Number: "377", Category: "ICE", PlannedAt: at.Add(-4 * time.Hour)},
		{Number: "60402", Category: "EN", PlannedAt: at}, {Number: "60402", Category: "NJ", PlannedAt: at}, {Number: "60403", PlannedAt: at},
		// a regional line of the number is no train of it
		{Number: "377", Category: "RB", PlannedAt: at}, {Number: "60403", Category: "RB", PlannedAt: at}, {Number: "962", Category: "WB", PlannedAt: at}})
	want := []string{"ICE", "", "IC", "", "", "ECE", "", "", "ICE", "WB"}
	for i, d := range rows {
		got := ""
		if d.Category != nil {
			got = *d.Category
		}
		if got != want[i] {
			t.Errorf("row %d is %q, want %q", i, got, want[i])
		}
		if n := len(d.Families); (n == 2) != (i == 0 || i == 8 || i == 9) {
			t.Errorf("row %d is credited to %v", i, d.Families)
		}
	}
}
