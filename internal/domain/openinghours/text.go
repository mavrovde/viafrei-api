package openinghours

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The reader of hours published as one text, as OpenStreetMap writes them
// ("Mo-Fr 07:30-22:00; Sa 07:30-18:00; PH off", "24/7") and as German
// publishers do ("Mo-Sa 7-0:30 Uhr", "täglich 24 Stunden").

const (
	textClock  = `(\d{1,2})(?:[:.](\d{2}))?\s*(?:uhr\b)?`
	textAround = `24/7|24\s*(?:stunden|std\.?|h)\b|durchgehend|rund um die uhr`
	textShut   = `off\b|closed\b|geschlossen\b`
)

var (
	// textRule is one rule at the start of the rest of a text: what divides
	// it from the one before, its days, and its hours.
	textRule = regexp.MustCompile(`^\s*([;,]?)\s*([a-zäöü][a-zäöü.,:+/& -]*?)??[\s:-]*(?:(` + textShut + `)|(` + textAround + `)|` + textClock + `\s*(?:-|bis)\s*` + textClock + `)`)
	// textDrop are the words that say nothing: an open place is open.
	textDrop = regexp.MustCompile(`\bgeöffnet\b|\bnur\b|\bvon\b`)
	// staffHours begins the hours of a car park's staff, which are not its own.
	staffHours = regexp.MustCompile(`\s+servicezeiten:.*$`)
	noHours    = regexp.MustCompile(`^(?:keine angaben?|k\. ?a\.|unbekannt|[-–?])$`)
	holidayPH  = regexp.MustCompile(`\bph\b`)
	dashes     = strings.NewReplacer("–", "-", "—", "-", "\u00a0", " ", "\n", " ")
)

// Stated is whether a text says anything of hours: "Keine Angaben" does not.
func Stated(text string) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	return text != "" && !noHours.MatchString(text)
}

// parseText reads a text of hours. ok is false unless every word of it is
// read: a note beside the hours may say when they do not hold.
//
// A rule after a semicolon replaces the earlier ones of its days, any other
// adds to them, as OpenStreetMap reads them; hours without days are those of
// the days before them, or of every day.
func parseText(text string) (entries []entry, ok bool) {
	rest := staffHours.ReplaceAllString(dashes.Replace(strings.ToLower(text)), "")
	rest = holidayPH.ReplaceAllString(textDrop.ReplaceAllString(rest, " "), holidayToken)
	var days Days
	for i := 0; strings.Trim(rest, " .;,") != ""; i++ {
		m := textRule.FindStringSubmatch(rest)
		if m == nil {
			return nil, false
		}
		rest = rest[len(m[0]):]
		if named := strings.TrimSpace(m[2]); named != "" {
			if days, ok = ParseDays(named); !ok {
				return nil, false
			}
		} else if i == 0 || m[1] == ";" {
			days, _ = ParseDays(everyDay[0])
		}
		if m[1] == ";" {
			entries = replaced(entries, days)
		}
		switch {
		case m[3] != "":
			entries = append(entries, entry{Days: days})
			continue
		case m[4] != "":
			entries = append(entries, entry{Days: days, end: dayMinutes})
			continue
		}
		start, okStart := wallMinutes(m[5], m[6])
		end, okEnd := wallMinutes(m[7], m[8])
		if !okStart || !okEnd || start == dayMinutes || (start == end && start != 0) {
			return nil, false
		}
		entries = append(entries, entryOf(days, start, end))
	}
	return entries, len(entries) > 0
}

// wallMinutes are the minutes from midnight of an hour and its minutes, ""
// for none.
func wallMinutes(hour, minute string) (int, bool) {
	h, _ := strconv.Atoi(hour)
	m, _ := strconv.Atoi(minute)
	return h*60 + m, h < 24 && m < 60 || h == 24 && m == 0
}

// replaced are the entries without the days a later rule states anew.
func replaced(entries []entry, days Days) (out []entry) {
	named := days.holiday == holidayNamed || days.holiday == holidayDaily
	for _, e := range entries {
		e.Week = slices.DeleteFunc(slices.Clone(e.Week), func(d int) bool { return slices.Contains(days.Week, d) })
		if named && e.holiday == holidayNamed {
			e.holiday = holidaySilent
		}
		if len(e.Week) > 0 || e.holiday == holidayNamed {
			out = append(out, e)
		}
	}
	return out
}

// aroundTheClock is whether the entries leave no minute of the week out and
// none of them says otherwise of holidays: such a place never shuts, so a
// holiday needs no hours of its own.
func aroundTheClock(entries []entry) bool {
	var full [7]bool
	for _, e := range entries {
		whole := e.start == 0 && e.end >= dayMinutes
		if e.holiday == holidayExcluded || e.holiday == holidayNamed && !whole {
			return false
		}
		for _, d := range e.Week {
			full[d] = full[d] || whole
		}
	}
	return !slices.Contains(full[:], false)
}
