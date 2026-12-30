package energy_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func TestParseDays(t *testing.T) {
	req.Covers(t, "FR-ENERGY-002")
	for text, want := range map[string][]int{
		"Mo-Fr":                               {0, 1, 2, 3, 4},
		"Sa, So":                              {5, 6},
		"täglich":                             {0, 1, 2, 3, 4, 5, 6},
		"Sonn- und Feiertage":                 {6},
		"Fr bis Mo":                           {0, 4, 5, 6},
		"Mo.+Di. und täglich":                 {0, 1, 2, 3, 4, 5, 6},
		"Mittwoch, , Donnerstag":              {2, 3},
		"Feiertag":                            nil,
		"Sonn-/Feiertags":                     {6},
		"Sonn- u. Feiertage":                  {6},
		"Mo-Fr Feiertag":                      {0, 1, 2, 3, 4},
		"täglich ausser Sonn- und Feiertagen": {0, 1, 2, 3, 4, 5},
		"täglich außer Feiertag":              {0, 1, 2, 3, 4, 5, 6},
		"Mo-Sa ausser Mittwoch":               {0, 1, 3, 4, 5},
	} {
		if got, ok := energy.ParseDays(text); !ok || !slices.Equal(got.Week, want) {
			t.Errorf("%q: %v, %v; want %v", text, got, ok, want)
		}
	}
	for _, text := range []string{"", "Werktags", "Mo-Xy", "Xy-Mo", ",", "ausser Mo", "täglich ausser", "täglich ausser täglich", "Mo ausser Di ausser Mi", "gesetzliche Feiertage"} {
		if got, ok := energy.ParseDays(text); ok {
			t.Errorf("%q read as %v", text, got)
		}
	}
}

func TestParseClock(t *testing.T) {
	req.Covers(t, "FR-ENERGY-002")
	for s, want := range map[string]int{"06:00": 360, "24:00": 1440, " 7:30:00 ": 450} {
		if got, ok := energy.ParseClock(s); !ok || got != want {
			t.Errorf("%q: %d, %v", s, got, ok)
		}
	}
	for _, s := range []string{"24:30", "12:60", "25:00", "noon"} {
		if _, ok := energy.ParseClock(s); ok {
			t.Errorf("%q read", s)
		}
	}
}

func TestScheduleOpenAt(t *testing.T) {
	req.Covers(t, "FR-ENERGY-002")
	berlin, _ := time.LoadLocation("Europe/Berlin")
	at := func(d, h, m int) time.Time { return time.Date(2026, 3, d, h, m, 0, 0, berlin) } // 2026-03-30 is a Monday
	yes := true
	if s, ok := energy.ReadSchedule(energy.Hours{WholeDay: &yes}); !ok || !s.WholeDay {
		t.Fatal("whole day")
	} else if open, known := s.OpenAt(at(30, 3, 0)); !open || !known {
		t.Error("whole day is open")
	}
	s, ok := energy.ReadSchedule(energy.Hours{Times: []energy.OpeningTime{
		{Text: "Mo-Fr", Start: "06:00", End: "22:00"},
		{Text: "Sa", Start: "20:00", End: "02:00"},
		{Text: "So", Start: "00:00", End: "00:00"},
	}})
	if !ok {
		t.Fatal("not read")
	}
	for _, c := range []struct {
		at         time.Time
		open, know bool
	}{
		{at(30, 6, 0), true, true}, {at(30, 22, 0), false, true}, {at(28, 21, 0), true, true},
		{at(29, 1, 30), true, true}, {at(29, 12, 0), true, true}, {at(31, 1, 0), false, true},
	} {
		if open, known := s.OpenAt(c.at); open != c.open || known != c.know {
			t.Errorf("%v: %v %v", c.at, open, known)
		}
	}
	s, ok = energy.ReadSchedule(energy.Hours{Times: []energy.OpeningTime{
		{Text: "Mo", Start: "06:00", End: "22:00"}, {Text: "", Start: "06:00", End: "07:00"}, {Text: "Di", Start: "10:00", End: "10:00"},
	}})
	if open, known := s.OpenAt(at(31, 12, 0)); !ok || open || known || !slices.Equal(s.Unreadable, []string{"(ohne Text)", "Di"}) {
		t.Errorf("an unreadable entry leaves it unknown: %v %v %+v", open, known, s)
	}
	if _, ok := energy.ReadSchedule(energy.Hours{}); ok {
		t.Error("no hours read")
	}
}

func TestResolveOpenAt(t *testing.T) {
	req.Covers(t, "FR-ENERGY-002")
	berlin, _ := time.LoadLocation("Europe/Berlin")
	now := time.Date(2026, 3, 30, 22, 0, 0, 0, berlin)
	for text, want := range map[string]time.Time{
		"23:30":            time.Date(2026, 3, 30, 23, 30, 0, 0, berlin),
		"22:00":            now,
		"06:15":            time.Date(2026, 3, 31, 6, 15, 0, 0, berlin),
		"2026-09-30 06:15": time.Date(2026, 9, 30, 6, 15, 0, 0, berlin),
		"2026-10-25T02:30": time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC), // the fold: the later 02:30, CET
		"2026-03-29 02:30": time.Date(2026, 3, 29, 1, 30, 0, 0, time.UTC),  // the gap: moved forward, 03:30 CEST
	} {
		if got, ok := energy.ResolveOpenAt(text, now); !ok || !got.Equal(want) {
			t.Errorf("%q: %v, %v; want %v", text, got, ok, want)
		}
	}
	for _, text := range []string{"24:00", "12:60", "2026-02-30 10:00", "2026-13-01 10:00", "2026-01-01 25:00", "soon"} {
		if _, ok := energy.ResolveOpenAt(text, now); ok {
			t.Errorf("%q resolved", text)
		}
	}
}

func TestRankFuelOpenAtAndWholeDay(t *testing.T) {
	req.Covers(t, "FR-ENERGY-002")
	berlin, _ := time.LoadLocation("Europe/Berlin")
	now := time.Date(2026, 3, 30, 12, 0, 0, 0, berlin)
	yes, no := true, false
	day := []energy.OpeningTime{{Text: "täglich", Start: "06:00", End: "22:00"}}
	stations := []energy.FuelStation{
		{ID: "always", Hours: energy.Hours{WholeDay: &yes}},
		{ID: "day", Hours: energy.Hours{WholeDay: &no, Times: day}},
		{ID: "unknown"},
		{ID: "unreadable", Hours: energy.Hours{Times: []energy.OpeningTime{{Text: "nach Absprache", Start: "1", End: "2"}}}},
	}
	a := energy.RankFuel(stations, energy.FuelQuery{OpenAt: "23:30", Limit: 5}, now)
	if len(a.Stations) != 1 || a.Stations[0].ID != "always" || a.DroppedClosed != 1 || a.DroppedUnknown != 2 || a.OpenAt == nil ||
		!a.OpenAt.Equal(time.Date(2026, 3, 30, 23, 30, 0, 0, berlin)) {
		t.Errorf("open at: %+v", a)
	}
	a = energy.RankFuel(stations, energy.FuelQuery{OpenAt: "07:00", WholeDay: true, Limit: 5}, now)
	if len(a.Stations) != 1 || a.DroppedNotWholeDay != 3 || a.DroppedUnknown != 0 {
		t.Errorf("whole day: %+v", a)
	}
	a = energy.RankFuel(stations, energy.FuelQuery{OpenAt: "07:00", Limit: 5}, now)
	if len(a.Stations) != 2 || a.DroppedUnknown != 2 {
		t.Errorf("morning: %+v", a)
	}
	if a = energy.RankFuel(stations, energy.FuelQuery{OpenAt: "25:00", Limit: 5}, now); a.OpenAt != nil || len(a.Stations) != 4 {
		t.Errorf("an unresolvable time filters nothing: %+v", a)
	}
}

// hours reads entries written "days|start|end".
func hours(land string, exceptions []string, entries ...string) energy.Hours {
	h := energy.Hours{Land: land, Exceptions: exceptions}
	for _, e := range entries {
		p := strings.Split(e, "|")
		h.Times = append(h.Times, energy.OpeningTime{Text: p[0], Start: p[1], End: p[2]})
	}
	return h
}

// TestOpenOnHolidaysAndExceptions holds the state of a station on the days its
// weekday alone does not decide: public holidays, one of a single Land, and
// the days a published exception names.
func TestOpenOnHolidaysAndExceptions(t *testing.T) {
	req.Covers(t, "FR-ENERGY-002")
	berlin, _ := time.LoadLocation("Europe/Berlin")
	yes := true
	usual := []string{"Mo-Fr|06:00|22:00", "Samstag|07:00|22:00", "Sonntag, Feiertag|08:00|21:00"}
	nights := []string{"Mo-Sa|20:00|02:00", "Sonntag, Feiertag|10:00|12:00"}
	q1 := []string{
		"31.12.2026, 06:00:00 - 31.12.2026, 20:00:00: geöffnet", "01.01.2027, 11:00:00 - 01.01.2027, 22:00:00: geöffnet",
		"31.12.2026, 20:00:00 - 01.01.2027, 00:00:00: geschlossen", "01.01.2027, 00:00:00 - 01.01.2027, 11:00:00: geschlossen",
	}
	around := func(exceptions ...string) energy.Hours { return energy.Hours{WholeDay: &yes, Exceptions: exceptions} }
	for name, c := range map[string]struct {
		hours energy.Hours
		want  map[string]string // Berlin time -> state
	}{
		// 31 December 2026 is a Thursday and no holiday, 1 January 2027 a Friday
		"the turn of the year": {hours("05", nil, usual...), map[string]string{
			"2026-12-31 06:30": "open", "2026-12-31 21:59": "open", "2026-12-31 22:00": "closed", "2027-01-01 00:00": "closed",
			"2027-01-01 07:00": "closed", "2027-01-01 08:00": "open", "2027-01-01 21:30": "closed", "2027-01-02 07:00": "open"}},
		"exceptions of both days": {hours("05", q1, usual...), map[string]string{
			"2026-12-30 21:00": "open", "2026-12-31 19:59": "open", "2026-12-31 20:00": "closed", "2027-01-01 10:00": "closed",
			"2027-01-01 11:00": "open", "2027-01-01 21:30": "open", "2027-01-01 22:00": "closed", "2027-01-02 07:00": "open"}},
		"an exception that opens states the whole day": {hours("05", q1[:1], usual...), map[string]string{
			"2026-12-31 05:59": "closed", "2026-12-31 06:00": "open", "2026-12-31 21:00": "closed", "2027-01-01 09:00": "open"}},
		"an exception that opens a day the hours do not say": {hours("05", []string{"01.01.2027, 14:00:00 - 01.01.2027, 18:00:00: geöffnet"}, "Mo-Fr|06:00|20:00"),
			map[string]string{"2027-01-01 13:00": "closed", "2027-01-01 14:00": "open", "2027-01-01 18:00": "closed"}},
		"an exception that closes leaves the rest": {hours("05", []string{"05.10.2026, 07:00:00 - 05.10.2026, 08:00:00: geschlossen"}, usual...), map[string]string{
			"2026-10-05 06:59": "open", "2026-10-05 07:00": "closed", "2026-10-05 08:00": "open"}},
		"the exception alone is known": {hours("05", q1[:1]), map[string]string{
			"2026-12-31 12:00": "open", "2026-12-31 21:00": "closed", "2026-12-30 12:00": "unknown"}},
		"around the clock, but for an exception": {around("31.12.2026, 08:00:00 - 01.01.2027, 09:00:00: geschlossen"), map[string]string{
			"2026-12-31 07:59": "open", "2026-12-31 08:00": "closed", "2027-01-01 08:59": "closed", "2027-01-01 09:00": "open"}},
		"around the clock, but for a day of set hours": {around("31.12.2026, 09:00:00 - 31.12.2026, 18:00:00: geöffnet"), map[string]string{
			"2026-12-30 23:00": "open", "2026-12-31 08:59": "closed", "2026-12-31 09:00": "open", "2026-12-31 18:00": "closed", "2027-01-01 00:00": "open"}},
		"23:59 is the end of the day": {around("31.12.2026, 00:00:00 - 31.12.2026, 23:59:00: geöffnet"), map[string]string{
			"2026-12-31 23:59": "open", "2027-01-01 00:00": "open"}},
		"opened over several days": {hours("05", []string{"24.12.2026, 06:00 - 26.12.2026, 10:00: geöffnet"}, usual...), map[string]string{
			"2026-12-24 05:00": "closed", "2026-12-25 03:00": "open", "2026-12-26 09:00": "open", "2026-12-26 12:00": "unknown", "2026-12-26 21:30": "closed", "2026-12-27 12:00": "open"}},
		"an exception that ends before it begins says nothing of its day": {around("30.12.2026, 23:59:00 - 30.12.2026, 15:35:00: geschlossen"), map[string]string{
			"2026-12-29 23:59": "open", "2026-12-30 12:00": "unknown", "2026-12-31 00:00": "open"}},
		"exceptions that contradict each other": {around("31.12.2026, 08:00 - 31.12.2026, 12:00: geschlossen", "31.12.2026, 10:00 - 31.12.2026, 14:00: geöffnet"), map[string]string{
			"2026-12-31 09:00": "closed", "2026-12-31 11:00": "unknown", "2026-12-31 13:00": "open"}},
		"around the clock after an opening of several days": {around("31.12.2026, 06:00 - 01.01.2027, 20:00: geöffnet"), map[string]string{
			"2026-12-31 05:00": "closed", "2027-01-01 19:59": "open", "2027-01-01 21:00": "unknown", "2027-01-02 00:00": "open"}},
		"an opening outside the usual hours may be further hours or the only ones": {hours("05", []string{"30.12.2026, 22:30 - 31.12.2026, 00:00: geöffnet"}, usual...), map[string]string{
			"2026-12-30 05:00": "closed", "2026-12-30 12:00": "unknown", "2026-12-30 22:15": "closed", "2026-12-30 23:00": "open", "2026-12-31 12:00": "open"}},
		"the night after an evening nobody knows of": {hours("05", []string{"31.12.2026, 23:00 - 31.12.2026, 21:00: geschlossen"}, nights...), map[string]string{
			"2026-12-31 21:00": "unknown", "2027-01-01 01:00": "unknown", "2027-01-01 11:00": "open", "2027-01-01 13:00": "closed"}},
		"every day but holidays, on a holiday that is a Sunday": {hours("05", nil, "täglich ausser Feiertag|06:00|22:00"), map[string]string{
			"2027-10-03 12:00": "closed", "2027-10-10 12:00": "open"}},
		"Easter Sunday is a holiday in Brandenburg": {hours("12", nil, "täglich ausser Feiertag|06:00|22:00"), map[string]string{"2027-03-28 12:00": "closed"}},
		"and none in Berlin":                        {hours("11", nil, "täglich ausser Feiertag|06:00|22:00"), map[string]string{"2027-03-28 12:00": "open"}},
		"an entry that cannot be read may speak of holidays": {hours("05", nil, "täglich|06:00|22:00", "an Festtagen|10:00|12:00"), map[string]string{
			"2027-01-01 07:00": "unknown", "2027-10-03 07:00": "unknown", "2027-01-02 07:00": "open"}},
		"beside one that names them it does not": {hours("05", nil, "täglich|06:00|22:00", "Sonn-/Feiertags|10:00|12:00", "an Festtagen|10:00|12:00"), map[string]string{
			"2027-01-01 11:00": "open", "2027-01-01 07:00": "unknown"}},
		"an exception that cannot be read": {around("an Silvester kürzer"), map[string]string{"2026-12-31 12:00": "unknown"}},
		"an exception of no day":           {around("31.02.2026, 08:00 - 31.02.2026, 12:00: geschlossen"), map[string]string{"2026-12-31 12:00": "unknown"}},
		"6 January is a holiday in Bayern": {hours("09", nil, usual...), map[string]string{"2027-01-06 07:00": "closed", "2027-01-06 08:00": "open"}},
		"and none in Nordrhein-Westfalen":  {hours("05", nil, usual...), map[string]string{"2027-01-06 07:00": "open", "2027-01-06 21:30": "open"}},
		"where the Land is not known, unless both readings agree": {hours("", nil, usual...), map[string]string{
			"2027-01-06 07:00": "unknown", "2027-01-06 12:00": "open", "2027-01-06 23:00": "closed", "2027-01-01 07:00": "closed"}},
		"hours silent on holidays": {hours("05", nil, "Mo-Fr|06:00|22:00", "Sonntag|08:00|12:00"), map[string]string{
			"2027-01-01 12:00": "unknown", "2027-01-01 23:00": "unknown", "2027-01-02 12:00": "closed",
			// a holiday on a Sunday (3 October 2027) keeps the Sunday hours
			"2027-10-03 09:00": "open", "2027-10-03 13:00": "closed"}},
		"every day is every holiday":             {hours("05", nil, "täglich|06:00|22:00"), map[string]string{"2027-01-01 07:00": "open", "2027-01-01 23:00": "closed"}},
		"every day, and other hours on holidays": {hours("05", nil, "täglich|06:00|22:00", "Feiertag|10:00|12:00"), map[string]string{"2027-01-01 07:00": "closed", "2027-01-01 11:00": "open", "2027-01-02 07:00": "open"}},
		"every day but Sundays and holidays": {hours("05", nil, "täglich ausser Sonn- und Feiertagen|07:00|22:00"), map[string]string{
			"2026-12-31 08:00": "open", "2027-01-01 08:00": "closed", "2027-01-03 08:00": "closed"}},
		"one entry silent on a holiday": {hours("05", nil, "Mo-Do ausser Feiertag|07:00|22:00", "Fr|07:00|22:00"), map[string]string{
			"2027-01-01 08:00": "unknown", "2026-12-25 08:00": "unknown", "2027-05-06 08:00": "closed"}},
		"the night into a holiday and out of it": {hours("05", nil, nights...), map[string]string{
			"2027-01-01 01:59": "open", "2027-01-01 02:00": "closed", "2027-01-01 21:00": "closed", "2027-01-02 01:00": "closed", "2027-01-03 01:00": "open"}},
		"an evening closed by an exception does not run into the night": {hours("05", []string{"31.12.2026, 18:00 - 01.01.2027, 00:00: geschlossen"}, nights...), map[string]string{
			"2026-12-31 21:00": "closed", "2027-01-01 01:00": "closed", "2027-01-01 11:00": "open"}},
		"the night after a holiday the hours are silent on": {hours("05", nil, "Mo-Sa|20:00|02:00"), map[string]string{
			"2027-01-02 01:00": "unknown", "2027-01-02 03:00": "closed"}},
	} {
		s := energy.FuelStation{Hours: c.hours}
		for text, want := range c.want {
			at, err := time.ParseInLocation("2006-01-02 15:04", text, berlin)
			if err != nil {
				t.Fatal(err)
			}
			if got := s.OpenStateAt(at); got != want {
				t.Errorf("%s, %s: %s, want %s", name, text, got, want)
			}
		}
	}
}

// TestExceptionsReadAnyStoredList: an element that is no text is an exception
// that cannot be read, never an error that fails the list.
func TestExceptionsReadAnyStoredList(t *testing.T) {
	req.Covers(t, "FR-ENERGY-002")
	yes := true
	for raw, want := range map[string]energy.Exceptions{
		`null`: nil, `[]`: nil, `["a", 7, null, {"b": 1}, ""]`: {"a", "7", "null", `{"b": 1}`, `""`}, `{"a": 1}`: {`{"a": 1}`},
	} {
		var got energy.Exceptions
		if err := json.Unmarshal([]byte(raw), &got); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %q, %v; want %q", raw, got, err, want)
		}
		state := energy.FuelStation{Hours: energy.Hours{WholeDay: &yes, Exceptions: got}}.OpenStateAt(time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC))
		if (state == "open") != (want == nil) {
			t.Errorf("%s: %s", raw, state)
		}
	}
}
