package rules

import (
	"slices"
	"time"
)

// The kinds of day a usual traffic figure is stated for: a working day
// (Monday to Friday), a Saturday, and a Sunday or public holiday.
const (
	DayWorkday       = "workday"
	DaySaturday      = "saturday"
	DaySundayHoliday = "sunday_holiday"
)

// holidayLandsHeld are the Länder whose every public holiday is one of
// banHolidays: Schleswig-Holstein, Hamburg, Niedersachsen, Bremen,
// Nordrhein-Westfalen, Hessen, Rheinland-Pfalz, Brandenburg. Each other
// Land has one more of its own that § 30 Abs. 4 StVO does not name
// (Epiphany, Women's Day, Assumption Day, World Children's Day, the Day of
// Repentance).
var holidayLandsHeld = []string{"01", "02", "03", "04", "05", "06", "07", "12"}

// HolidaysHeld says whether every public holiday of the Land is known to
// DayKindOf; for another Land, or none ("" for unknown), a holiday it does
// not know is an ordinary day.
func HolidaysHeld(land string) bool { return slices.Contains(holidayLandsHeld, land) }

// DayKindOf is the kind of the Europe/Berlin day of at in a Land: a holiday
// only in some Länder counts there alone, a nationwide one everywhere, also
// where the Land is unknown (""). A holiday on a Saturday is a holiday.
func DayKindOf(at time.Time, land string) string {
	l := at.In(berlinZone)
	if _, ok := BanDayOn(civil(l.Year(), l.Month(), l.Day()), []string{land}); ok {
		return DaySundayHoliday
	}
	if l.Weekday() == time.Saturday {
		return DaySaturday
	}
	return DayWorkday
}
