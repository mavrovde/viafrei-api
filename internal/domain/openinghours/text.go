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
// "Closed" replaces the earlier hours of its days, however it is divided from
// them, and a rule after a semicolon does, as OpenStreetMap reads it, but for a
// day that was stated closed. Any other rule that names a day again stands
// beside the earlier one, and only the hours both state are certain
// (entry.rule). Hours without days are further ones of the rule before them, or
// after a semicolon those of every day.
func parseText(text string) (entries []entry, ok bool) {
	rest := staffHours.ReplaceAllString(dashes.Replace(strings.ToLower(text)), "")
	rest = holidayPH.ReplaceAllString(textDrop.ReplaceAllString(rest, " "), holidayToken)
	var days Days
	rule := 0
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
			rule++
		} else if i == 0 || m[1] == ";" {
			days, _ = ParseDays(everyDay[0])
			rule++
		}
		shut := m[3] != ""
		if shut && i > 0 && m[2] == "" && m[1] != ";" {
			return nil, false // "Mi 14-18 Uhr geschlossen": the hours it is shut in
		}
		if m[1] == ";" || shut {
			entries = replaced(entries, days, shut)
		}
		switch {
		case shut:
			entries = append(entries, entry{Days: days, rule: rule})
			continue
		case m[4] != "":
			entries = append(entries, entry{Days: days, end: dayMinutes, rule: rule})
			continue
		}
		start, okStart := wallMinutes(m[5], m[6])
		end, okEnd := wallMinutes(m[7], m[8])
		if !okStart || !okEnd || start == dayMinutes || (start == end && start != 0) {
			return nil, false
		}
		e := entryOf(days, start, end)
		e.rule = rule
		entries = append(entries, e)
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

// replaced are the entries without the days a later rule states anew; one that
// says closed stays beside hours stated later.
func replaced(entries []entry, days Days, shut bool) (out []entry) {
	named := days.holiday == holidayNamed || days.holiday == holidayDaily
	for _, e := range entries {
		if e.start == e.end && !shut {
			out = append(out, e)
			continue
		}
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

// contradict is whether two rules state hours for one day.
func contradict(entries []entry) bool {
	for i, a := range entries {
		for _, b := range entries[:i] {
			if a.rule != b.rule && ((a.holiday == holidayNamed && b.holiday == holidayNamed) ||
				slices.ContainsFunc(a.Week, func(d int) bool { return slices.Contains(b.Week, d) })) {
				return true
			}
		}
	}
	return false
}

// aroundTheClock is whether the entries leave no minute of the week out and
// none of them says otherwise of holidays: such a place never shuts, so a
// holiday needs no hours of its own.
func aroundTheClock(entries []entry) bool {
	var full [7]bool
	if contradict(entries) {
		return false
	}
	daily := slices.ContainsFunc(entries, func(e entry) bool { return e.holiday == holidayDaily })
	for _, e := range entries {
		whole := e.start == 0 && e.end >= dayMinutes
		if e.holiday == holidayExcluded || !whole && (e.holiday == holidayNamed || e.holiday == holidaySilent && daily) {
			return false
		}
		for _, d := range e.Week {
			full[d] = full[d] || whole
		}
	}
	return !slices.Contains(full[:], false)
}
