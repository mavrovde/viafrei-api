package rules_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/rules"
)

func day(s string) time.Time {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return d
}

func days(ds []time.Time) []string {
	out := make([]string, len(ds))
	for i, d := range ds {
		out[i] = d.Format(time.DateOnly)
	}
	return out
}

func TestEasterSundayIsTheGregorianOne(t *testing.T) {
	for year, want := range map[int]string{2024: "2024-03-31", 2025: "2025-04-20", 2026: "2026-04-05", 2027: "2027-03-28", 2038: "2038-04-25", 2285: "2285-03-22"} {
		if got := rules.EasterSunday(year).Format(time.DateOnly); got != want {
			t.Errorf("Easter %d: %s, want %s", year, got, want)
		}
	}
}

func TestBanDayOnFollowsSection30(t *testing.T) {
	route := []string{"09", "14"} // Bayern, Sachsen
	for name, c := range map[string]struct {
		day     string
		lands   []string
		ban     bool
		sunday  bool
		holiday string
		where   []string
		whole   bool
	}{
		"a plain weekday":                           {day: "2026-12-08", lands: route},
		"a Sunday holds on the whole route":         {day: "2026-12-06", lands: route, ban: true, sunday: true, where: route, whole: true},
		"Karfreitag, nationwide":                    {day: "2026-04-03", lands: route, ban: true, holiday: rules.HolidayKarfreitag, where: route, whole: true},
		"Christi Himmelfahrt, Easter + 39":          {day: "2026-05-14", lands: route, ban: true, holiday: rules.HolidayHimmelfahrt, where: route, whole: true},
		"Pfingstmontag, Easter + 50":                {day: "2026-05-25", lands: route, ban: true, holiday: rules.HolidayPfingstmontag, where: route, whole: true},
		"Fronleichnam holds in Bayern only":         {day: "2026-06-04", lands: route, ban: true, holiday: rules.HolidayFronleichnam, where: []string{"09"}},
		"Reformationstag holds in Sachsen only":     {day: "2027-10-31", lands: route, ban: true, sunday: true, holiday: rules.HolidayReformationstag, where: route, whole: true},
		"Reformationstag on a weekday, Sachsen":     {day: "2028-10-31", lands: route, ban: true, holiday: rules.HolidayReformationstag, where: []string{"14"}},
		"Allerheiligen off the route's Länder":      {day: "2028-11-01", lands: []string{"14", "16"}},
		"a Land-only holiday on a Sunday elsewhere": {day: "2026-11-01", lands: []string{"14"}, ban: true, sunday: true, where: []string{"14"}, whole: true},
		"Weihnachten, both days":                    {day: "2026-12-25", lands: route, ban: true, holiday: rules.HolidayWeihnacht1, where: route, whole: true},
		"Neujahr":                                   {day: "2027-01-01", lands: route, ban: true, holiday: rules.HolidayNeujahr, where: route, whole: true},
	} {
		t.Run(name, func(t *testing.T) {
			b, ok := rules.BanDayOn(day(c.day), c.lands)
			if ok != c.ban {
				t.Fatalf("ban %v, want %v", ok, c.ban)
			}
			if !ok {
				return
			}
			if b.Sunday != c.sunday || b.Holiday != c.holiday || !slices.Equal(b.Lands, c.where) || b.WholeRoute != c.whole {
				t.Fatalf("got %+v", b)
			}
		})
	}
	if !slices.Contains(rules.BanHolidayKeys, rules.HolidayWeihnacht2) || len(rules.BanHolidayKeys) != 12 {
		t.Fatalf("holiday keys %v", rules.BanHolidayKeys)
	}
}

func TestTheSummerBanIsJulyAndAugustSaturdays(t *testing.T) {
	for d, want := range map[string]bool{"2026-07-04": true, "2026-08-29": true, "2026-06-27": false, "2026-09-05": false, "2026-07-05": false} {
		if got := rules.SummerBanDay(day(d)); got != want {
			t.Errorf("%s: %v", d, got)
		}
	}
}

func TestLorryBanOutlookNamesTodayTheNextDaysAndTheSummerSaturdays(t *testing.T) {
	route := []string{"09", "14"}
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			panic(err)
		}
		return v
	}
	t.Run("a Sunday before 22:00 Berlin, winter time", func(t *testing.T) {
		o := rules.LorryBanOutlook(route, at("2026-12-06T10:00:00Z"), 7)
		if o.Now == nil || !o.Now.Sunday || !o.Until.Equal(at("2026-12-06T21:00:00Z")) || !o.ChangesAt.Equal(o.Until) {
			t.Fatalf("now %+v until %s", o.Now, o.Until)
		}
		if got := days(dayList(o.Next)); !slices.Equal(got, []string{"2026-12-13"}) {
			t.Fatalf("next %v", got)
		}
	})
	t.Run("a Sunday at 22:00 Berlin is over", func(t *testing.T) {
		if o := rules.LorryBanOutlook(route, at("2026-12-06T21:00:00Z"), 7); o.Now != nil || !o.ChangesAt.Equal(at("2026-12-06T23:00:00Z")) {
			t.Fatalf("now %+v, changes at %s", o.Now, o.ChangesAt)
		}
	})
	t.Run("the Sunday of the change to summer time ends at 22:00 CEST", func(t *testing.T) {
		o := rules.LorryBanOutlook(route, at("2026-03-29T01:30:00Z"), 7)
		if o.Now == nil || !o.Until.Equal(at("2026-03-29T20:00:00Z")) {
			t.Fatalf("now %+v until %s", o.Now, o.Until)
		}
	})
	t.Run("the Berlin day, not the UTC day: Saturday 23:30 UTC is Sunday in Berlin", func(t *testing.T) {
		o := rules.LorryBanOutlook(route, at("2026-12-05T23:30:00Z"), 7)
		if o.Now == nil || o.Now.Day.Format(time.DateOnly) != "2026-12-06" {
			t.Fatalf("now %+v", o.Now)
		}
	})
	t.Run("a Land-only holiday before the Sunday is named, and the list stops at the whole-route day", func(t *testing.T) {
		o := rules.LorryBanOutlook(route, at("2026-06-01T08:00:00Z"), 14)
		if o.Now != nil {
			t.Fatalf("now %+v", o.Now)
		}
		if got := days(dayList(o.Next)); !slices.Equal(got, []string{"2026-06-04", "2026-06-07"}) {
			t.Fatalf("next %v", got)
		}
		if o.Next[0].WholeRoute || o.Next[0].Holiday != rules.HolidayFronleichnam || !o.Next[1].WholeRoute {
			t.Fatalf("next %+v", o.Next)
		}
	})
	t.Run("the summer Saturdays up to the next whole-route ban day, today's while its hours last", func(t *testing.T) {
		if o := rules.LorryBanOutlook(route, at("2026-07-06T08:00:00Z"), 7); !slices.Equal(days(o.Summer), []string{"2026-07-11"}) {
			t.Fatalf("from a Monday: %v", days(o.Summer))
		}
		if o := rules.LorryBanOutlook(route, at("2026-07-04T15:00:00Z"), 7); !slices.Equal(days(o.Summer), []string{"2026-07-04"}) || !o.ChangesAt.Equal(at("2026-07-04T18:00:00Z")) {
			t.Fatalf("a Saturday at 17:00 Berlin: %v, changes at %s", days(o.Summer), o.ChangesAt)
		}
		if o := rules.LorryBanOutlook(route, at("2026-07-04T18:00:00Z"), 7); len(o.Summer) != 0 {
			t.Fatalf("after 20:00 Berlin: %v", days(o.Summer))
		}
	})
	t.Run("an empty window still answers today", func(t *testing.T) {
		o := rules.LorryBanOutlook(route, at("2026-12-08T08:00:00Z"), 0)
		if o.Now != nil || len(o.Next) != 0 || len(o.Summer) != 0 {
			t.Fatalf("%+v", o)
		}
	})
}

func dayList(bs []rules.BanDay) []time.Time {
	out := make([]time.Time, len(bs))
	for i, b := range bs {
		out[i] = b.Day
	}
	return out
}
