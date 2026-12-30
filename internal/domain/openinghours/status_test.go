package openinghours_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/openinghours"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// berlinTime is a Berlin wall time written "2006-01-02 15:04".
func berlinTime(t *testing.T, text string) time.Time {
	t.Helper()
	zone, _ := time.LoadLocation("Europe/Berlin")
	at, err := time.ParseInLocation("2006-01-02 15:04", text, zone)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

// status writes a status as "open until 2026-01-02 15:04".
func status(s openinghours.Status) string {
	zone, _ := time.LoadLocation("Europe/Berlin")
	switch {
	case s.Until != nil:
		return s.State + " until " + s.Until.In(zone).Format("2006-01-02 15:04")
	case s.OpensAt != nil:
		return s.State + ", opens " + s.OpensAt.In(zone).Format("2006-01-02 15:04")
	}
	return s.State
}

// table writes a table as "mo-fr+hol 06:00-22:00; ... | holidays".
func table(x openinghours.Table) string {
	if x.AlwaysOpen == nil {
		return "not read"
	}
	if *x.AlwaysOpen {
		return "always | " + x.Holidays
	}
	rows := make([]string, len(x.Rows))
	for i, r := range x.Rows {
		days := ""
		for _, d := range r.Weekdays {
			days += d[:2] + " "
		}
		if r.Holidays {
			days += "hol "
		}
		rows[i] = days + r.From + "-" + r.To
	}
	return strings.Join(rows, "; ") + " | " + x.Holidays
}

// TestHoursPublishedAsText reads every form the stored car parks have.
// Wednesday 6 January 2027 is a holiday in some Länder, Monday 4 January in none.
func TestHoursPublishedAsText(t *testing.T) {
	req.Covers(t, "FR-PARK-002")
	const all = "mo tu we th fr sa su "
	for text, want := range map[string]string{
		"24/7":                              "always | stated",
		"Mo-Su 00:00-24:00":                 "always | stated",
		"Mo-Su 00:00-24:00; PH 00:00-24:00": "always | stated",
		"täglich 24 Stunden":                "always | stated",
		"täglich – durchgehend geöffnet":    "always | stated",
		"durchgehend":                       "always | stated",
		"24 Stunden Servicezeiten: Montag bis Freitag, 6 bis 22 Uhr; Samstag, 7 bis 17 Uhr": "always | stated",
		"06:00-22:45": all + "hol 06:00-22:45 | stated",
		"Mo-Fr 07:30-22:00; Sa 07:30-18:00; PH off":                                    "mo tu we th fr 07:30-22:00; sa 07:30-18:00 | closed",
		"Mo-Sa 07:30-20:30; Su off; PH off":                                            "mo tu we th fr sa 07:30-20:30 | closed",
		"Mo-Sa 06:00-01:00; Su,PH 10:00-01:00":                                         "mo tu we th fr sa 06:00-01:00; su hol 10:00-01:00 | stated",
		"Mo,We,Th,Fr,Su 00:00-24:00; Tu,Sa 00:00-02:00, 14:30-24:00; PH 00:00-24:00":   "mo we th fr su 00:00-24:00; tu sa 00:00-02:00; tu sa 14:30-24:00; hol 00:00-24:00 | stated",
		"Mo-Fr 07:00-01:30, Sa 07:00-01:30, Su 08:00-00:30":                            "mo tu we th fr 07:00-01:30; sa 07:00-01:30; su 08:00-00:30 | not_stated",
		"Mo-Su 06:00-22:00; We 08:00-12:00; PH 10:00-12:00; PH off; Mo-Su 00:00-23:59": all + "00:00-24:00 | closed",
		"täglich 6-22 Uhr, Sonntag geschlossen":                                        "mo tu we th fr sa hol 06:00-22:00 | stated",
		"Mo-So 0-24 Uhr, So geschlossen":                                               "mo tu we th fr sa 00:00-24:00 | not_stated",
		"24/7, Su off":                                                                 "mo tu we th fr sa hol 00:00-24:00 | stated",
		"Mo-Fr 8-12, 14-18 Uhr, Mi 14-18 Uhr geschlossen":                              "not read",
		"Mo-Fr: 8-20 Uhr Sa 8-18:30 Uhr":                                               "mo tu we th fr 08:00-20:00; sa 08:00-18:30 | not_stated",
		"Mo-Mi 7-21 Uhr Do+Fr 7-23 Uhr Sa 7-21 Uhr":                                    "mo tu we 07:00-21:00; th fr 07:00-23:00; sa 07:00-21:00 | not_stated",
		"Mo-Do 6-1Uhr Fr 6-3Uhr Sa 7-3 Uhr So 9-1 Uhr":                                 "mo tu we th 06:00-01:00; fr 06:00-03:00; sa 07:00-03:00; su 09:00-01:00 | not_stated",
		"Mo-Fr und So: 0 bis 24 Uhr, Sa: 15 bis 24 Uhr":                                "mo tu we th fr su 00:00-24:00; sa 15:00-24:00 | not_stated",
		"Mo. bis So. 6.00–24.00 Uhr":                                                   all + "06:00-24:00 | not_stated",
		"Mo-So 6 Uhr-0 Uhr":                                                            all + "06:00-24:00 | not_stated",
		"Täglich von 6 bis 22 Uhr":                                                     all + "hol 06:00-22:00 | stated",
		"nur samstags 8.00–23.00 Uhr":                                                  "sa 08:00-23:00 | not_stated",
		"täglich ausser Feiertag 8-10 Uhr":                                             all + "08:00-10:00 | closed",
		// a word that is not read leaves all of it unread
		"taglich 24 Stunden|An Markttagen (Mi.+Sa. 06:00-15:00 Uhr) gesperrt": "not read",
		"Wegen Sanierung GESCHLOSSEN bis voraussichtlich 30.11.2026":          "not read",
		"freitags 08-20 Uhr kein Parken möglich (Wochenmarkt)":                "not read",
		"Einfahrt zwischen 6 und 22 Uhr möglich (24 Stunden geöffnet)":        "not read",
		"Keine Angaben": "not read", "Mo-Fr 25-26 Uhr": "not read", "Mo 7-7 Uhr": "not read", "Mo 24:00-02:00": "not read", "Mo 7:75-8": "not read",
		"Werktags 7-20 Uhr": "not read",
	} {
		h := openinghours.Hours{Text: text}
		if got := table(h.TableAt(time.Now())); got != want {
			t.Errorf("%q: %s, want %s", text, got, want)
		}
		if state := h.StateAt(time.Now()); want == "not read" && state != openinghours.Unknown {
			t.Errorf("%q: %s", text, state)
		}
	}
	// two rules for one day: neither is the table
	for _, text := range []string{"täglich 6-22 Uhr, So 10-18 Uhr", "Mo-So 0-24 Uhr, So 10-18 Uhr", "So geschlossen; täglich 6-22 Uhr", "Mo-Sa 8-18, Feiertag 8-12, So+Feiertag 10-14"} {
		if got := table(openinghours.Hours{Text: text}.TableAt(time.Now())); got != "not read" {
			t.Errorf("%q: %s", text, got)
		}
	}
	for text, want := range map[string]bool{"Keine Angaben": false, " ": false, "-": false, "24/7": true, "nach Bedarf": true} {
		if openinghours.Stated(text) != want {
			t.Errorf("%q", text)
		}
	}
}

// TestUntilWhen: when an open place closes and a closed one opens; none where
// the hours then are not known, and none for a place that never shuts.
func TestUntilWhen(t *testing.T) {
	req.Covers(t, "FR-PARK-002")
	yes := true
	const week = "Mo-Sa 06:00-01:00; Su,PH 10:00-01:00"
	for _, c := range []struct {
		hours    openinghours.Hours
		at, want string
	}{
		{openinghours.Hours{Text: "24/7"}, "2027-01-04 12:00", "open"},
		{openinghours.Hours{Text: week}, "2027-01-04 12:00", "open until 2027-01-05 01:00"},
		{openinghours.Hours{Text: week}, "2027-01-05 01:00", "closed, opens 2027-01-05 06:00"},
		{openinghours.Hours{Text: week, Land: "05"}, "2027-01-06 02:00", "closed, opens 2027-01-06 06:00"},
		// a holiday in Bayern: the hours of holidays
		{openinghours.Hours{Text: week, Land: "09"}, "2027-01-06 02:00", "closed, opens 2027-01-06 10:00"},
		// of no known Land: it may open at six or at ten
		{openinghours.Hours{Text: week}, "2027-01-06 02:00", "closed"},
		// open into a day the hours say nothing of
		{openinghours.Hours{Text: "Mo-Sa 00:00-24:00", Land: "05"}, "2026-12-31 12:00", "open"},
		{openinghours.Hours{Text: "Sa 08:00-23:00", Land: "05"}, "2027-01-04 12:00", "closed, opens 2027-01-09 08:00"},
		{openinghours.Hours{Text: "Sa 08:00-23:00"}, "2027-01-04 12:00", "closed"},
		{openinghours.Hours{Text: "nach Absprache"}, "2027-01-04 12:00", "unknown"},
		{openinghours.Hours{WholeDay: &yes, Exceptions: []string{"05.01.2027, 08:00 - 05.01.2027, 09:30: geschlossen"}}, "2027-01-04 12:00", "open until 2027-01-05 08:00"},
		{openinghours.Hours{WholeDay: &yes, Exceptions: []string{"05.01.2027, 08:00 - 05.01.2027, 09:30: geschlossen"}}, "2027-01-05 08:15", "closed, opens 2027-01-05 09:30"},
		// Sunday 10 January 2027. Closed holds over what was said before
		{openinghours.Hours{Text: "täglich 6-22 Uhr, Sonntag geschlossen"}, "2027-01-10 12:00", "closed, opens 2027-01-11 06:00"},
		{openinghours.Hours{Text: "Mo-So 0-24 Uhr, So geschlossen", Land: "05"}, "2027-01-10 12:00", "closed, opens 2027-01-11 00:00"},
		{openinghours.Hours{Text: "24/7, Su off"}, "2027-01-10 12:00", "closed, opens 2027-01-11 00:00"},
		{openinghours.Hours{Text: "24/7, Su off"}, "2027-01-09 12:00", "open until 2027-01-10 00:00"},
		// two rules for one day: open only in the hours of both
		{openinghours.Hours{Text: "täglich 6-22 Uhr, So 10-18 Uhr"}, "2027-01-10 20:00", "unknown"},
		{openinghours.Hours{Text: "täglich 6-22 Uhr, So 10-18 Uhr"}, "2027-01-10 12:00", "open"},
		{openinghours.Hours{Text: "täglich 6-22 Uhr, So 10-18 Uhr"}, "2027-01-10 23:00", "closed, opens 2027-01-11 06:00"},
		{openinghours.Hours{Text: "täglich 6-22 Uhr, So 10-18 Uhr"}, "2027-01-09 20:00", "open until 2027-01-09 22:00"},
		{openinghours.Hours{Text: "So geschlossen; täglich 6-22 Uhr"}, "2027-01-10 12:00", "unknown"},
		{openinghours.Hours{Text: "täglich 6-2 Uhr, Sa 6-22 Uhr"}, "2027-01-10 01:00", "unknown"},
		// nothing within the horizon
		{openinghours.Hours{Text: "Mo-Su off; PH 10:00-12:00", Land: "05"}, "2027-01-04 12:00", "closed"},
		// 23:59 is the end of the day, so a day of it runs into the next
		{openinghours.Hours{Times: []openinghours.OpeningTime{{Text: "täglich", Start: "00:00", End: "23:59"}}}, "2027-01-04 12:00", "open"},
		// the hour the autumn clock shows twice
		{openinghours.Hours{Text: "täglich 6-2:30 Uhr"}, "2026-10-24 23:00", "open until 2026-10-25 02:30"},
	} {
		if got := status(c.hours.StatusAt(berlinTime(t, c.at))); got != c.want {
			t.Errorf("%+v at %s: %s, want %s", c.hours, c.at, got, c.want)
		}
	}
}

// TestADayOfItsOwnOnAHoliday: Friday 1 January 2027 is a holiday everywhere.
// Hours of every day and a Friday's own that say nothing of holidays are two
// rules: open in the hours of both, unknown otherwise.
func TestADayOfItsOwnOnAHoliday(t *testing.T) {
	req.Covers(t, "FR-PARK-002", "FR-ENERGY-001")
	entries := func(friday ...string) openinghours.Hours {
		return openinghours.Hours{Times: []openinghours.OpeningTime{{Text: "täglich", Start: friday[0], End: friday[1]}, {Text: "Freitag", Start: friday[2], End: friday[3]}}}
	}
	for _, c := range []struct {
		hours    openinghours.Hours
		at, want string
	}{
		{openinghours.Hours{Text: "täglich 6-22 Uhr, Freitag geschlossen"}, "2027-01-01 13:00", "unknown"},
		{openinghours.Hours{Text: "24/7, Fr off"}, "2027-01-01 13:00", "unknown"},
		{openinghours.Hours{Text: "täglich 6-22 Uhr, Fr 10-14 Uhr"}, "2027-01-01 20:00", "unknown"},
		{openinghours.Hours{Text: "täglich 6-22 Uhr, Fr 10-14 Uhr"}, "2027-01-01 13:00", "open"},
		{openinghours.Hours{Text: "täglich 6-22 Uhr; Fr 10-14 Uhr"}, "2027-01-01 20:00", "unknown"},
		{openinghours.Hours{Text: "täglich 6-22 Uhr, Fr 10-14 Uhr, Feiertag 8-21 Uhr"}, "2027-01-01 20:00", "open until 2027-01-01 21:00"},
		{openinghours.Hours{Text: "täglich 6-22 Uhr, Sa 10-14 Uhr"}, "2027-01-01 20:00", "open until 2027-01-01 22:00"},
		{entries("06:00:00", "22:00:00", "geschlossen", ""), "2027-01-01 13:00", "unknown"},
		{entries("00:00:00", "24:00:00", "geschlossen", ""), "2027-01-01 13:00", "unknown"},
		{entries("06:00:00", "22:00:00", "10:00:00", "14:00:00"), "2027-01-01 20:00", "unknown"},
		{entries("06:00:00", "22:00:00", "10:00:00", "14:00:00"), "2027-01-01 13:00", "open"},
		{entries("00:00:00", "24:00:00", "10:00:00", "14:00:00"), "2027-01-01 20:00", "unknown"},
	} {
		c.hours.Land = "05"
		if got := status(c.hours.StatusAt(berlinTime(t, c.at))); got != c.want {
			t.Errorf("%+v at %s: %s, want %s", c.hours, c.at, got, c.want)
		}
	}
}

// TestWhenToAskAgain: at the next change of any kind, a day later when none is
// near, and never for a place that never shuts or whose hours are not read.
func TestWhenToAskAgain(t *testing.T) {
	req.Covers(t, "FR-PARK-002")
	at := berlinTime(t, "2026-12-31 12:00")
	for text, want := range map[string]string{
		"24/7": "", "nach Absprache": "",
		"Mo-Sa 00:00-24:00":         "2027-01-01 00:00", // the holiday is not spoken of
		"Mo-Su off; PH 10-12 Uhr":   "2027-01-01 10:00",
		"Mo-Su off; PH off; Mo off": "2027-01-01 12:00",
	} {
		got := openinghours.Hours{Text: text, Land: "05"}.StatusAt(at).AsksAgainAt
		if (got == nil) != (want == "") || got != nil && !got.Equal(berlinTime(t, want)) {
			t.Errorf("%s: %v, want %s", text, got, want)
		}
	}
}

// TestTheTableOfPublishedEntries: entries, their exceptions to come, and what
// is not read.
func TestTheTableOfPublishedEntries(t *testing.T) {
	req.Covers(t, "FR-ENERGY-002")
	h := hours("05", []string{
		"24.12.2026, 08:00:00 - 24.12.2026, 14:00:00: geöffnet", "31.12.2026, 06:00:00 - 31.12.2026, 20:00:00: geöffnet",
		"01.01.2027, 00:00 - 01.01.2027, 11:00: geschlossen", "02.01.2027, 12:00 - 02.01.2027, 10:00: geschlossen", "an Ostern kürzer",
	}, "Mo-Fr|06:00:00|22:00:00", "Sonntag, Feiertag|08:00|x")
	x := h.TableAt(berlinTime(t, "2026-12-30 12:00"))
	got := []string{table(x)}
	for _, e := range x.Exceptions {
		state := "not said"
		if e.Open != nil {
			state = fmt.Sprint(*e.Open)
		}
		if e.From == nil {
			got = append(got, e.Text)
			continue
		}
		got = append(got, e.From.Format("02T15:04Z")+" "+e.To.Format("02T15:04Z")+" "+state)
	}
	if want := []string{"not read", "31T05:00Z 31T19:00Z true", "31T23:00Z 01T10:00Z false", "01T23:00Z 02T23:00Z not said", "an Ostern kürzer"}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
	if s, _ := openinghours.ReadSchedule(h); s.Words != "Mo-Fr 06:00-22:00; Sonntag, Feiertag 08:00-x" {
		t.Errorf("words %q", s.Words)
	}
	if got := table(hours("05", []string{"an Ostern kürzer"}, "Mo-Fr|06:00|22:00", "Feiertag|08:00|12:00").TableAt(time.Now())); got != "mo tu we th fr 06:00-22:00; hol 08:00-12:00 | stated" {
		t.Error(got)
	}
	// a week without a gap is always open, beside an exception nobody can read too
	if got := table(hours("05", []string{"an Ostern kürzer"}, "Montag, Dienstag|00:00|23:59", "Mi-So, Feiertag|00:00|00:00").TableAt(time.Now())); got != "always | stated" {
		t.Error(got)
	}
	if got := table(hours("05", []string{"31.12.2026, 06:00 - 31.12.2026, 20:00: geöffnet"}).TableAt(time.Now())); got != "not read" {
		t.Error(got)
	}
}
