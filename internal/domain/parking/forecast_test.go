package parking_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// A forecast day runs from 06:00 to 06:00 in Berlin.
func TestTheForecastDayBeginsAtSix(t *testing.T) {
	req.Covers(t, "FR-PARK-001")
	for _, c := range []struct {
		at, day string
		hour    int
	}{
		{"2026-12-23T08:30:00Z", "weekday", 9},
		{"2026-12-26T04:59:00Z", "weekday", 5}, // Saturday 05:59 is Friday's night
		{"2026-12-26T05:00:00Z", "saturday", 6},
		{"2026-12-27T04:00:00Z", "saturday", 5},
		{"2026-12-27T12:00:00Z", "sunday", 13},
		{"2026-12-28T02:00:00Z", "sunday", 3},
		{"2026-12-28T05:00:00Z", "weekday", 6},
	} {
		at, err := time.Parse(time.RFC3339, c.at)
		if err != nil {
			t.Fatal(err)
		}
		if day, hour := parking.ForecastDay(at); day != c.day || hour != c.hour {
			t.Errorf("%s: %s %d, want %s %d", c.at, day, hour, c.day, c.hour)
		}
	}
}

func TestAForecastBeginsWithTheBandOfTheHour(t *testing.T) {
	req.Covers(t, "FR-PARK-001")
	row := func(site, class string, from, to int, edition string) parking.ForecastRow {
		return parking.ForecastRow{Site: site, Family: "f", Class: class, FromHour: from, ToHour: to, ValidFrom: edition}
	}
	rows := []parking.ForecastRow{
		row("p:1", "green", 20, 6, "2024-12-01"), row("p:1", "red", 10, 12, "2024-12-01"), row("p:1", "yellow", 9, 10, "2024-12-01"), row("p:1", "green", 6, 9, "2024-12-01"),
		row("p:1", "red", 6, 9, "2023-01-01"), // an older edition is not mixed in
		row("p:2", "red", 6, 7, "2024-12-01"),
	}
	classes := func(f *parking.Forecast) []string {
		var out []string
		for _, b := range f.Bands {
			out = append(out, b.Class)
		}
		return out
	}
	got := parking.ForecastsOf(rows, "weekday", 9)
	f := got["p:1"]
	if f == nil || !slices.Equal(classes(f), []string{"yellow", "red", "green"}) || f.DayType != "weekday" || f.ValidFrom != "2024-12-01" || f.Family != "f" ||
		f.Bands[0].FromHour != 9 || f.Bands[0].ToHour != 10 || got["p:2"] != nil {
		t.Fatalf("at nine: %+v", got)
	}
	// the night band holds 23:00 and 05:00, and ends at six
	for _, hour := range []int{23, 5} {
		if f = parking.ForecastsOf(rows, "weekday", hour)["p:1"]; f == nil || !slices.Equal(classes(f), []string{"green"}) || f.Bands[0].FromHour != 20 {
			t.Errorf("at %d: %+v", hour, f)
		}
	}
	if f = parking.ForecastsOf(rows, "weekday", 6)["p:1"]; !slices.Equal(classes(f), []string{"green", "yellow", "red", "green"}) {
		t.Errorf("at six: %+v", f)
	}
}
