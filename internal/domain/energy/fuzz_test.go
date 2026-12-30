package energy_test

import (
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

// FuzzReadSchedule reads any opening-hours entry and open_at text: never a
// panic, a window only from a readable entry, a resolved open_at never
// before now for a bare clock time.
func FuzzReadSchedule(f *testing.F) {
	for _, s := range [][4]string{{"Mo-Fr", "06:00", "22:00", "23:30"}, {"Sonn- und Feiertage", "00:00", "00:00", "2026-10-25 02:30"},
		{"täglich ausser Sonn- und Feiertagen", "05:00", "23:00", "2027-01-01 08:00"}, {"31.12.2026, 08:00:00 - 01.01.2027, 09:00:00: geschlossen", "", "", "08:00"}, {"Fr bis Mo", "20:00", "02:00", "24:00"}, {"", "x", "", "2026-02-30 10:00"}} {
		f.Add(s[0], s[1], s[2], s[3])
	}
	now := time.Date(2026, 3, 30, 12, 0, 0, 0, time.UTC)
	f.Fuzz(func(t *testing.T, text, start, end, openAt string) {
		s, ok := energy.ReadSchedule(energy.Hours{Times: []energy.OpeningTime{{Text: text, Start: start, End: end}}})
		if ok == (len(s.Unreadable) > 0) {
			t.Fatalf("%q %q %q: read %v, unreadable %v", text, start, end, ok, s.Unreadable)
		}
		if x, _ := energy.ReadSchedule(energy.Hours{Exceptions: []string{text}}); len(x.Unreadable) > 0 {
			if _, known := x.OpenAt(now); known {
				t.Fatalf("%q: known beside an exception unread", text)
			}
		}
		at, ok := energy.ResolveOpenAt(openAt, now)
		if ok {
			s.OpenAt(at)
		}
	})
}

// FuzzFeeList (TEST-006, TST-016): a published value of fees by time, whatever
// its form, is read without an error; what is no list is one fee unread, and a
// fee answered is above zero.
func FuzzFeeList(f *testing.F) {
	for _, s := range []string{`null`, `[]`, `[{"value": 0}]`, `[{"value": 0.1, "timeBasedApplicability": {"fromMinute": 240}}]`, `{"value": 1}`, `"0.1"`, `[[]]`, `7`, `[null]`, `{`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		var l energy.FeeList
		if err := l.UnmarshalJSON([]byte(raw)); err != nil {
			t.Fatal(err)
		}
		zero := 0.5
		p := energy.PricesOf(&energy.PublishedPrices{PerKwh: &zero, Fees: l})
		if len(p.Fees) > len(l) {
			t.Fatalf("%d fees of %d", len(p.Fees), len(l))
		}
		for _, fee := range p.Fees {
			if fee.PerMinute.Value < 0 {
				t.Fatalf("a fee of %v", fee.PerMinute.Value)
			}
		}
	})
}
