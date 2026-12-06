package rules

import (
	"slices"
	"time"
	_ "time/tzdata" // the Berlin day never depends on the host
)

// The lorry driving ban as a calendar: which days are ban days in the Länder
// a motorway crosses, and the next ones from an instant, as the platform's
// motorway page states them in its rules block. The rule is the curated
// truck_ban entries', restated as data, and nothing else:
//
//   - § 30 Abs. 3 StVO: Sundays and the holidays of Abs. 4, 00:00 to 22:00
//     Berlin, lorries over 7.5 t and lorries with trailers (truck_ban.sunday);
//   - § 30 Abs. 4 StVO: nine holidays nationwide, Fronleichnam in six Länder,
//     the Reformationstag in nine, Allerheiligen in five; a Land holiday the
//     paragraph does not list is no ban day;
//   - the Ferienreiseverordnung: 1 July to 31 August, Saturdays 07:00 to 20:00
//     Berlin, on the sections the regulation lists. No list of those sections
//     is held, so the calendar says when the Saturday rule is in force and
//     never that a given motorway is on the list.

// LorryBanReviewed is the date the § 30 Abs. 4 entries were last read
// against their source.
const LorryBanReviewed = "2026-10-08"

// The ban's hours on a ban day and on a holiday-season Saturday, Berlin.
const (
	lorryBanToH  = 22
	summerBanToH = 20
)

// The holidays of § 30 Abs. 4 StVO, by key.
const (
	HolidayNeujahr         = "neujahr"
	HolidayKarfreitag      = "karfreitag"
	HolidayOstermontag     = "ostermontag"
	HolidayMaifeiertag     = "maifeiertag"
	HolidayHimmelfahrt     = "himmelfahrt"
	HolidayPfingstmontag   = "pfingstmontag"
	HolidayFronleichnam    = "fronleichnam"
	HolidayEinheit         = "einheit"
	HolidayReformationstag = "reformationstag"
	HolidayAllerheiligen   = "allerheiligen"
	HolidayWeihnacht1      = "weihnacht1"
	HolidayWeihnacht2      = "weihnacht2"
)

// BanHolidayKeys are the holiday keys an outlook may name.
var BanHolidayKeys = []string{HolidayNeujahr, HolidayKarfreitag, HolidayOstermontag, HolidayMaifeiertag, HolidayHimmelfahrt,
	HolidayPfingstmontag, HolidayFronleichnam, HolidayEinheit, HolidayReformationstag, HolidayAllerheiligen, HolidayWeihnacht1, HolidayWeihnacht2}

// banHolidayLands are the Länder (two-digit codes) of each Land-only holiday
// of § 30 Abs. 4; a holiday not named here is a ban day in every Land.
var banHolidayLands = map[string][]string{
	// Baden-Württemberg, Bayern, Hessen, Nordrhein-Westfalen, Rheinland-Pfalz, Saarland
	HolidayFronleichnam: {"08", "09", "06", "05", "07", "10"},
	// Brandenburg, Bremen, Hamburg, Mecklenburg-Vorpommern, Niedersachsen, Sachsen, Sachsen-Anhalt, Schleswig-Holstein, Thüringen
	HolidayReformationstag: {"12", "04", "02", "13", "03", "14", "15", "01", "16"},
	// Baden-Württemberg, Bayern, Nordrhein-Westfalen, Rheinland-Pfalz, Saarland
	HolidayAllerheiligen: {"08", "09", "05", "07", "10"},
}

// berlinZone is Europe/Berlin; the binary embeds the zone database.
var berlinZone, _ = time.LoadLocation("Europe/Berlin")

// civil is a calendar day with no time zone (midnight UTC).
func civil(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

// EasterSunday is Easter Sunday of a Gregorian year (the anonymous Gregorian
// algorithm), as a civil day.
func EasterSunday(year int) time.Time {
	a := year % 19
	b := year / 100
	c := year % 100
	d := b / 4
	e := b % 4
	f := (b + 8) / 25
	g := (b - f + 1) / 3
	h := (19*a + b - d - g + 15) % 30
	i := c / 4
	k := c % 4
	l := (32 + 2*e + 2*i - h - k) % 7
	m := (a + 11*h + 22*l) / 451
	month := (h + l - 7*m + 114) / 31
	day := (h+l-7*m+114)%31 + 1
	return civil(year, time.Month(month), day)
}

// banHoliday is a § 30 Abs. 4 holiday on its civil day.
type banHoliday struct {
	day time.Time
	key string
}

// banHolidays are the § 30 Abs. 4 holidays of a year, by day.
func banHolidays(year int) []banHoliday {
	easter := EasterSunday(year)
	return []banHoliday{
		{civil(year, time.January, 1), HolidayNeujahr},
		{easter.AddDate(0, 0, -2), HolidayKarfreitag},
		{easter.AddDate(0, 0, 1), HolidayOstermontag},
		{civil(year, time.May, 1), HolidayMaifeiertag},
		{easter.AddDate(0, 0, 39), HolidayHimmelfahrt},
		{easter.AddDate(0, 0, 50), HolidayPfingstmontag},
		{easter.AddDate(0, 0, 60), HolidayFronleichnam},
		{civil(year, time.October, 3), HolidayEinheit},
		{civil(year, time.October, 31), HolidayReformationstag},
		{civil(year, time.November, 1), HolidayAllerheiligen},
		{civil(year, time.December, 25), HolidayWeihnacht1},
		{civil(year, time.December, 26), HolidayWeihnacht2},
	}
}

// holidayLands are the Länder among lands a holiday is a ban day in.
func holidayLands(key string, lands []string) []string {
	only, ok := banHolidayLands[key]
	if !ok {
		return slices.Clone(lands)
	}
	out := []string{}
	for _, l := range lands {
		if slices.Contains(only, l) {
			out = append(out, l)
		}
	}
	return out
}

// BanDay is one ban day on a route.
type BanDay struct {
	// Day is the civil day (midnight UTC).
	Day    time.Time
	Sunday bool
	// Holiday is the § 30 Abs. 4 holiday that day, when it is one in a Land
	// of the route; empty otherwise (a holiday on a Sunday is both).
	Holiday string
	// Lands are the route's Länder where the ban holds that day: all of them
	// unless it is a Land-only holiday on a weekday.
	Lands []string
	// WholeRoute is true when it holds in every Land of the route.
	WholeRoute bool
}

// BanDayOn says whether day is a ban day on a route crossing lands, and
// where; false when there is no ban that day on the route.
func BanDayOn(day time.Time, lands []string) (BanDay, bool) {
	sunday := day.Weekday() == time.Sunday
	var key string
	var hl []string
	for _, h := range banHolidays(day.Year()) {
		if h.day.Equal(day) {
			if hl = holidayLands(h.key, lands); len(hl) > 0 {
				key = h.key
			}
			break
		}
	}
	if !sunday && len(hl) == 0 {
		return BanDay{}, false
	}
	where := hl
	if sunday {
		where = slices.Clone(lands)
	}
	return BanDay{Day: day, Sunday: sunday, Holiday: key, Lands: where, WholeRoute: len(where) == len(lands)}, true
}

// SummerBanDay says whether the holiday-season Saturday ban is in force on
// day: a Saturday in July or August.
func SummerBanDay(day time.Time) bool {
	return day.Weekday() == time.Saturday && (day.Month() == time.July || day.Month() == time.August)
}

// BanOutlook is the ban on a route now and soon.
type BanOutlook struct {
	// Now is today's ban when today is a ban day on (part of) the route and
	// it is before 22:00 Berlin; Until is then 22:00 Berlin.
	Now   *BanDay
	Until time.Time
	// Next are the ban days after today within the window: every one up to
	// and including the next one on the whole route, so a Land-only holiday
	// before a Sunday is named too.
	Next []BanDay
	// Summer are the holiday-season Saturdays within the window, today
	// included while its ban hours last.
	Summer []time.Time
	// ChangesAt is the first instant the outlook changes with the clock:
	// the end of today's ban or of today's summer hours, or the next Berlin
	// midnight, whichever comes first.
	ChangesAt time.Time
}

// LorryBanOutlook is the outlook of a route crossing lands from now over
// the days after today (the motorway page asks 7).
func LorryBanOutlook(lands []string, now time.Time, days int) BanOutlook {
	b := now.In(berlinZone)
	today := civil(b.Year(), b.Month(), b.Day())
	out := BanOutlook{Next: []BanDay{}, Summer: []time.Time{}, ChangesAt: time.Date(b.Year(), b.Month(), b.Day()+1, 0, 0, 0, 0, berlinZone).UTC()}
	if t, ok := BanDayOn(today, lands); ok && b.Hour() < lorryBanToH {
		out.Now = &t
		out.Until = time.Date(b.Year(), b.Month(), b.Day(), lorryBanToH, 0, 0, 0, berlinZone).UTC()
		out.ChangesAt = out.Until
	}
	if SummerBanDay(today) && b.Hour() < summerBanToH {
		out.Summer = append(out.Summer, today)
		out.ChangesAt = time.Date(b.Year(), b.Month(), b.Day(), summerBanToH, 0, 0, 0, berlinZone).UTC()
	}
	for k := 1; k <= days; k++ {
		d := today.AddDate(0, 0, k)
		if SummerBanDay(d) {
			out.Summer = append(out.Summer, d)
		}
		bd, ok := BanDayOn(d, lands)
		if !ok {
			continue
		}
		out.Next = append(out.Next, bd)
		if bd.WholeRoute {
			break
		}
	}
	return out
}
