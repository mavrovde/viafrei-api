package rules

import (
	"slices"
	"time"
)

// Holiday says whether a day is a public holiday in a Land.
type Holiday int

const (
	// HolidayNo is an ordinary day, or a Sunday that is no holiday.
	HolidayNo Holiday = iota
	// HolidayYes is a public holiday in the whole Land.
	HolidayYes
	// HolidayUnknown is a day that is a holiday in a part of the Land only,
	// or one of some Länder where the Land is not known.
	HolidayUnknown
)

// landHoliday is a public holiday § 30 Abs. 4 StVO does not list, or lists
// for fewer places than keep it: the Länder (two-digit codes) that keep it
// everywhere, and those where some municipalities do.
type landHoliday struct {
	day         time.Time
	lands, part []string
}

// landHolidays are, beside banHolidays, the public holidays of a year by the
// holiday laws of the Länder.
func landHolidays(year int) []landHoliday {
	easter := EasterSunday(year)
	// the Day of Repentance is the Wednesday before 23 November
	repentance := civil(year, time.November, 22)
	for repentance.Weekday() != time.Wednesday {
		repentance = repentance.AddDate(0, 0, -1)
	}
	out := []landHoliday{
		{day: civil(year, time.January, 6), lands: []string{"08", "09", "15"}},
		{day: civil(year, time.March, 8), lands: []string{"11", "13"}},
		{day: easter, lands: []string{"12"}},
		{day: easter.AddDate(0, 0, 49), lands: []string{"12"}},
		// Corpus Christi, in the Catholic municipalities
		{day: easter.AddDate(0, 0, 60), part: []string{"14", "16"}},
		// the Peace Festival, in Augsburg
		{day: civil(year, time.August, 8), part: []string{"09"}},
		{day: civil(year, time.August, 15), lands: []string{"10"}, part: []string{"09"}},
		{day: civil(year, time.September, 20), lands: []string{"16"}},
		{day: repentance, lands: []string{"14"}},
	}
	if year == 2028 {
		// Berlin's single holiday of that year
		out = append(out, landHoliday{day: civil(year, time.June, 17), lands: []string{"11"}})
	}
	return out
}

// landCodes are the two-digit codes of the 16 Länder.
var landCodes = []string{"01", "02", "03", "04", "05", "06", "07", "08", "09", "10", "11", "12", "13", "14", "15", "16"}

// PublicHoliday says whether the calendar day is a public holiday in the
// Land (two-digit code; any other text is an unknown Land), by every holiday law, where
// DayKindOf counts the days of § 30 Abs. 4 StVO alone.
func PublicHoliday(year int, month time.Month, d int, land string) Holiday {
	if !slices.Contains(landCodes, land) {
		land = ""
	}
	day := civil(year, month, d)
	out := HolidayNo
	for _, h := range banHolidays(year) {
		if !h.day.Equal(day) {
			continue
		}
		only, some := banHolidayLands[h.key]
		if !some || slices.Contains(only, land) {
			return HolidayYes
		}
		if land == "" {
			out = HolidayUnknown
		}
	}
	for _, h := range landHolidays(year) {
		switch {
		case !h.day.Equal(day):
		case slices.Contains(h.lands, land):
			return HolidayYes
		case land == "" || slices.Contains(h.part, land):
			out = HolidayUnknown
		}
	}
	return out
}
