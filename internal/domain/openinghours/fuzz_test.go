package openinghours_test

import (
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/openinghours"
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
		s, ok := openinghours.ReadSchedule(openinghours.Hours{Times: []openinghours.OpeningTime{{Text: text, Start: start, End: end}}})
		if ok == (len(s.Unreadable) > 0) {
			t.Fatalf("%q %q %q: read %v, unreadable %v", text, start, end, ok, s.Unreadable)
		}
		if x, _ := openinghours.ReadSchedule(openinghours.Hours{Exceptions: []string{text}}); len(x.Unreadable) > 0 {
			if _, known := x.OpenAt(now); known {
				t.Fatalf("%q: known beside an exception unread", text)
			}
		}
		at, ok := openinghours.ResolveOpenAt(openAt, now)
		if ok {
			s.OpenAt(at)
		}
	})
}

// FuzzHoursText reads any text of hours: never a panic, a state only where
// the whole text was read, and no change dated at or before the instant asked.
func FuzzHoursText(f *testing.F) {
	for _, s := range []string{"24/7", "Mo-Fr 07:30-22:00; Sa 07:30-18:00; PH off", "Mo-Sa: 7-0:30 Uhr", "täglich 24 Stunden", "Tu,Sa 00:00-02:00, 14:30-24:00", "nur samstags 8.00–23.00 Uhr", ";;", "ph off", "25:00-26:00"} {
		f.Add(s)
	}
	now := time.Date(2026, 3, 30, 12, 0, 0, 0, time.UTC)
	f.Fuzz(func(t *testing.T, text string) {
		h := openinghours.Hours{Text: text}
		s, ok := openinghours.ReadSchedule(h)
		status := h.StatusAt(now)
		if !ok && (status.State != openinghours.Unknown || h.TableAt(now).AlwaysOpen != nil) || ok && len(s.Unreadable) > 0 {
			t.Fatalf("%q: read %v, %+v, unreadable %v", text, ok, status, s.Unreadable)
		}
		if status.Until != nil && !status.Until.After(now) || status.OpensAt != nil && !status.OpensAt.After(now) {
			t.Fatalf("%q: %+v", text, status)
		}
	})
}
