package parking

import (
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // the Berlin day never depends on the host
)

// forecastDayStart is the hour a forecast day begins at: a publisher's day
// type runs from 06:00 to 06:00 of the next morning, so its night band
// belongs to the evening it continues.
const forecastDayStart = 6

var berlin, _ = time.LoadLocation("Europe/Berlin")

// ForecastDay is the forecast day type (weekday, saturday, sunday) and the
// Berlin hour of at.
func ForecastDay(at time.Time) (dayType string, hour int) {
	l := at.In(berlin)
	day := l
	if l.Hour() < forecastDayStart {
		day = l.AddDate(0, 0, -1)
	}
	switch day.Weekday() {
	case time.Saturday:
		return "saturday", l.Hour()
	case time.Sunday:
		return "sunday", l.Hour()
	default:
		return "weekday", l.Hour()
	}
}

// ForecastRow is one band of a site's forecast: from FromHour to ToHour
// (over midnight when ToHour is the smaller) the publisher's class, of the
// edition valid from ValidFrom (YYYY-MM-DD). Site is the site's id.
type ForecastRow struct {
	Site             string
	Family           string
	Class            string
	FromHour, ToHour int
	ValidFrom        string
}

// holds says whether the band holds the hour.
func (r ForecastRow) holds(hour int) bool {
	if r.FromHour < r.ToHour {
		return hour >= r.FromHour && hour < r.ToHour
	}
	return hour >= r.FromHour || hour < r.ToHour
}

// ForecastBand is a band of hours with its class.
type ForecastBand struct {
	Class            string
	FromHour, ToHour int
}

// Forecast is how full the publisher forecasts a site to be: the band of
// the hour asked first, then the later ones of the same forecast day.
type Forecast struct {
	Family    string
	DayType   string
	ValidFrom string
	Bands     []ForecastBand
}

// sinceDayStart is hour counted from the start of the forecast day.
func sinceDayStart(hour int) int { return (hour + 24 - forecastDayStart) % 24 }

// ForecastsOf is the forecast of each site from the rows of the day type at
// hour, by site id, of its newest edition; a site none of whose bands holds
// the hour has none.
func ForecastsOf(rows []ForecastRow, dayType string, hour int) map[string]*Forecast {
	rows = slices.Clone(rows)
	slices.SortStableFunc(rows, func(a, b ForecastRow) int {
		if c := strings.Compare(b.ValidFrom, a.ValidFrom); c != 0 {
			return c
		}
		return sinceDayStart(a.FromHour) - sinceDayStart(b.FromHour)
	})
	out := map[string]*Forecast{}
	for _, r := range rows {
		f := out[r.Site]
		if f == nil && r.holds(hour) {
			f = &Forecast{Family: r.Family, DayType: dayType, ValidFrom: r.ValidFrom}
			out[r.Site] = f
		}
		if f != nil && f.ValidFrom == r.ValidFrom && f.Family == r.Family {
			f.Bands = append(f.Bands, ForecastBand{Class: r.Class, FromHour: r.FromHour, ToHour: r.ToHour})
		}
	}
	return out
}
