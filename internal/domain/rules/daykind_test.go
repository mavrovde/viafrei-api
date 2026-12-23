package rules_test

import (
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/rules"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func TestTheKindOfADayFollowsTheLandsHolidays(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	for _, c := range []struct{ at, land, want string }{
		{"2026-12-23T12:00:00Z", "02", rules.DayWorkday},
		{"2026-12-19T12:00:00Z", "02", rules.DaySaturday},
		{"2026-12-20T12:00:00Z", "02", rules.DaySundayHoliday},
		// a nationwide holiday, also in a Land not fully held and in none
		{"2026-12-25T12:00:00Z", "11", rules.DaySundayHoliday},
		{"2026-12-25T12:00:00Z", "", rules.DaySundayHoliday},
		// a holiday on a Saturday is a holiday
		{"2026-12-26T12:00:00Z", "02", rules.DaySundayHoliday},
		// Reformation Day is one in Hamburg, not in Berlin nor where the
		// Land is unknown (2028: a Tuesday)
		{"2028-10-31T12:00:00Z", "02", rules.DaySundayHoliday},
		{"2028-10-31T12:00:00Z", "11", rules.DayWorkday},
		{"2028-10-31T12:00:00Z", "", rules.DayWorkday},
		// the day is Berlin's: 23:30 UTC on Friday is Saturday there
		{"2026-12-18T23:30:00Z", "02", rules.DaySaturday},
		{"2026-12-18T22:30:00Z", "02", rules.DayWorkday},
	} {
		at, err := time.Parse(time.RFC3339, c.at)
		if err != nil {
			t.Fatal(err)
		}
		if got := rules.DayKindOf(at, c.land); got != c.want {
			t.Errorf("%s in %q: %s, want %s", c.at, c.land, got, c.want)
		}
	}
	if !rules.HolidaysHeld("02") || rules.HolidaysHeld("11") || rules.HolidaysHeld("") {
		t.Error("the Länder whose holidays are all held")
	}
}
