package rules_test

import (
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/rules"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func TestThePublicHolidaysOfALand(t *testing.T) {
	req.Covers(t, "FR-ENERGY-002")
	const no, yes, unknown = rules.HolidayNo, rules.HolidayYes, rules.HolidayUnknown
	for _, c := range []struct {
		day, land string
		want      rules.Holiday
	}{
		// nationwide, also where the Land is unknown; New Year's Eve is none
		{"2027-01-01", "05", yes}, {"2027-01-01", "", yes}, {"2026-12-31", "05", no}, {"2026-12-31", "", no},
		// Epiphany in three Länder
		{"2027-01-06", "08", yes}, {"2027-01-06", "09", yes}, {"2027-01-06", "15", yes}, {"2027-01-06", "05", no}, {"2027-01-06", "", unknown},
		// any other text is an unknown Land
		{"2027-01-06", "9", unknown}, {"2027-01-06", "deBY", unknown}, {"2027-01-06", "17", unknown}, {"2027-01-01", "BY", yes}, {"2027-01-07", "17", no},
		{"2027-03-08", "11", yes}, {"2027-03-08", "13", yes}, {"2027-03-08", "12", no},
		{"2027-03-28", "12", yes}, {"2027-03-28", "11", no}, {"2027-05-16", "12", yes},
		// Corpus Christi, in Sachsen and Thüringen in some municipalities
		{"2027-05-27", "05", yes}, {"2027-05-27", "14", unknown}, {"2027-05-27", "16", unknown}, {"2027-05-27", "11", no}, {"2027-05-27", "", unknown},
		{"2028-08-08", "09", unknown}, {"2028-08-08", "08", no},
		{"2028-08-15", "10", yes}, {"2028-08-15", "09", unknown}, {"2028-08-15", "08", no},
		{"2027-09-20", "16", yes}, {"2027-09-20", "14", no},
		{"2028-10-31", "02", yes}, {"2028-10-31", "11", no}, {"2028-10-31", "", unknown},
		{"2027-11-01", "05", yes}, {"2027-11-01", "02", no},
		// the Day of Repentance, the Wednesday before 23 November
		{"2026-11-18", "14", yes}, {"2027-11-17", "14", yes}, {"2028-11-22", "14", yes}, {"2028-11-22", "16", no},
		{"2028-06-17", "11", yes}, {"2029-06-17", "11", no}, {"2028-06-17", "12", no},
	} {
		d, err := time.Parse(time.DateOnly, c.day)
		if err != nil {
			t.Fatal(err)
		}
		if got := rules.PublicHoliday(d.Year(), d.Month(), d.Day(), c.land); got != c.want {
			t.Errorf("%s in %q: %v, want %v", c.day, c.land, got, c.want)
		}
	}
}
