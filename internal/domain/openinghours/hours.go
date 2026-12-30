// Package openinghours reads published opening hours: entries of days and
// clock times, a line of text, and dated exceptions. It says whether a place
// is open at an instant and until when, and never ends a doubt as open.
package openinghours

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/rules"
)

// OpeningTime is one published opening-hours entry: the days as written ("Mo-Fr", "täglich") and the clock times.
type OpeningTime struct {
	Text  string `json:"text"`
	Start string `json:"start"`
	End   string `json:"end"`
}

// Hours are a place's published opening hours: open around the clock, its
// entries, or one text of them.
type Hours struct {
	WholeDay *bool
	Times    []OpeningTime
	// Text is the hours as one text ("Mo-Sa 7-20 Uhr", "24/7"), of a source
	// that publishes no entries.
	Text string
	// Exceptions are the published exceptions to them, each a span of time
	// with its state ("31.12.2026, 06:00:00 - 31.12.2026, 20:00:00:
	// geöffnet").
	Exceptions Exceptions
	// Land is the place's Land (two-digit code), whose public holidays
	// hold; "" when not known.
	Land string
	// AsOf is when the hours were last read from the provider; nil when
	// never, and then there are none.
	AsOf *time.Time
}

// Exceptions are the published exceptions as texts. An element that is no text
// is kept as it is written, so it is an exception that cannot be read and never
// fails the station's list.
type Exceptions []string

// UnmarshalJSON reads the stored list.
func (x *Exceptions) UnmarshalJSON(raw []byte) error {
	*x = nil
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		*x = Exceptions{string(raw)}
		return nil
	}
	for _, e := range list {
		var text string
		if json.Unmarshal(e, &text) != nil || text == "" {
			text = string(e)
		}
		*x = append(*x, text)
	}
	return nil
}

// holidayRule is what an entry says of public holidays.
type holidayRule int

const (
	// holidaySilent: the entry names weekdays and says nothing of holidays.
	holidaySilent holidayRule = iota
	// holidayNamed: the entry holds on holidays ("Sonntag, Feiertag").
	holidayNamed
	// holidayDaily: the entry holds every day ("täglich"), so on holidays
	// too, unless another one names them.
	holidayDaily
	// holidayExcluded: the entry does not hold on holidays ("täglich ausser
	// Feiertag").
	holidayExcluded
)

// Days are the days an entry holds on: the weekdays (0 is Monday) and what
// it says of public holidays.
type Days struct {
	Week    []int
	holiday holidayRule
}

// entry is one readable entry, in minutes from midnight; an end past 24:00
// runs into the next day.
type entry struct {
	Days
	start, end int
	// rule tells the rules of a text apart: where two of them state hours for
	// one day, only those both state are certain (usualState).
	rule int
}

// dayMinutes are the minutes the wall clock shows in a day, and sunday the
// weekday 6.
const (
	dayMinutes = 24 * 60
	sunday     = 6
)

// exception is a published exception from one wall-clock minute (counted from
// 1 January 1970) up to another: open, closed, or unknown when it ends
// before it begins; then it holds for the days it names.
type exception struct {
	from, to int
	state    openState
	text     string
}

// openState is what the hours say of an instant.
type openState int

const (
	stateUnknown openState = iota
	stateOpen
	stateClosed
)

// Schedule is the reading of a place's hours.
type Schedule struct {
	WholeDay bool
	// Words are the hours as published.
	Words      string
	land       string
	entries    []entry
	exceptions []exception
	// Unreadable are the entries and exceptions that could not be read.
	Unreadable []string
	// lost says that an exception is among them: it may hold at any time.
	lost bool
}

var dayWords = map[string]int{
	"mo": 0, "mon": 0, "montag": 0, "montags": 0,
	"di": 1, "die": 1, "dienstag": 1, "dienstags": 1,
	"mi": 2, "mit": 2, "mittwoch": 2, "mittwochs": 2,
	"do": 3, "don": 3, "donnerstag": 3, "donnerstags": 3,
	"fr": 4, "fre": 4, "freitag": 4, "freitags": 4,
	"sa": 5, "sam": 5, "samstag": 5, "samstags": 5, "sonnabend": 5, "sonnabends": 5,
	"so": 6, "son": 6, "sonntag": 6, "sonntags": 6,
	// as OpenStreetMap writes them
	"tu": 1, "we": 2, "th": 3, "su": 6,
}

var everyDay = []string{"täglich", "taeglich", "taglich", "alle tage", "jeden tag", "durchgehend", "immer"}

var (
	sundayAnd   = regexp.MustCompile(`sonn-\s*(?:und\b|u\.|[/&+,])`)
	holidayWord = regexp.MustCompile(`feiertage?n?s?`)
	exceptWord  = regexp.MustCompile(`\bau(?:ß|ss)er\b`)
	exceptionRe = regexp.MustCompile(`^(\d{2}\.\d{2}\.\d{4}), (\d{2}:\d{2})(?::\d{2})? - (\d{2}\.\d{2}\.\d{4}), (\d{2}:\d{2})(?::\d{2})?: (geöffnet|geschlossen)$`)
	spaces      = regexp.MustCompile(`\s+`)
	daySplit    = regexp.MustCompile(`\s*(?:,|;|\+|&|/|\bund\b)\s*`)
	dayRange    = regexp.MustCompile(`^([a-zäöü]+)\s*(?:-|–|—|bis)\s*([a-zäöü]+)$`)
	clockRe     = regexp.MustCompile(`^\s*(\d{1,2}):(\d{2})(?::(\d{2}))?\s*$`)
)

// holidayToken stands for a public holiday among an entry's days.
const holidayToken = "feiertag"

// ParseDays reads the days of an entry: weekdays and their ranges, every day,
// public holidays, and what is left out of them ("täglich ausser Sonn- und
// Feiertagen"); ok is false when it cannot be read.
func ParseDays(text string) (days Days, ok bool) {
	raw := sundayAnd.ReplaceAllString(strings.ToLower(text), "sonntag und")
	raw = holidayWord.ReplaceAllString(raw, ","+holidayToken+",")
	parts := exceptWord.Split(raw, -1)
	if len(parts) > 2 {
		return Days{}, false
	}
	set, holiday, ok := dayList(parts[0])
	if !ok {
		return Days{}, false
	}
	if len(parts) == 2 {
		out, noHoliday, ok := dayList(parts[1])
		if !ok {
			return Days{}, false
		}
		for d := range out {
			set[d] = set[d] && !out[d]
		}
		if noHoliday != holidaySilent {
			holiday = holidayExcluded
		}
	}
	for d, on := range set {
		if on {
			days.Week = append(days.Week, d)
		}
	}
	days.holiday = holiday
	return days, len(days.Week) > 0 || holiday == holidayNamed
}

// dayList reads a list of days: the weekdays it names and what it says of
// holidays; ok is false when a part is no day or it names none.
func dayList(text string) (set [7]bool, holiday holidayRule, ok bool) {
	for _, part := range daySplit.Split(spaces.ReplaceAllString(text, " "), -1) {
		token := strings.TrimSpace(strings.ReplaceAll(part, ".", ""))
		from, to := 0, sunday
		switch m := dayRange.FindStringSubmatch(token); {
		case token == "":
			continue
		case token == holidayToken:
			holiday, ok = holidayNamed, true
			continue
		case slices.Contains(everyDay, token):
			if holiday == holidaySilent {
				holiday = holidayDaily
			}
		default:
			first, last := token, token
			if m != nil {
				first, last = m[1], m[2]
			}
			var okFrom, okTo bool
			from, okFrom = dayWords[first]
			to, okTo = dayWords[last]
			if !okFrom || !okTo {
				return set, holiday, false
			}
		}
		ok = true
		for d := from; ; d = (d + 1) % 7 {
			set[d] = true
			if d == to {
				break
			}
		}
	}
	return set, holiday, ok
}

// ParseClock reads "HH:MM" (seconds ignored) as minutes from midnight, 24:00
// included; ok is false otherwise.
func ParseClock(s string) (minutes int, ok bool) {
	m := clockRe.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	h, _ := strconv.Atoi(m[1])
	mi, _ := strconv.Atoi(m[2])
	if h > 24 || mi > 59 || (h == 24 && mi != 0) {
		return 0, false
	}
	return h*60 + mi, true
}

// parseException reads one published exception; ok is false when it cannot
// be read. An end at 23:59 is the end of that day.
func parseException(text string) (x exception, ok bool) {
	m := exceptionRe.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return exception{}, false
	}
	from, okFrom := time.Parse("02.01.2006", m[1])
	to, okTo := time.Parse("02.01.2006", m[3])
	start, okStart := ParseClock(m[2])
	end, okEnd := ParseClock(m[4])
	if okFrom != nil || okTo != nil || !okStart || !okEnd {
		return exception{}, false
	}
	if end == dayMinutes-1 {
		end = dayMinutes
	}
	first, last := civilDay(from), civilDay(to)
	x = exception{from: first*dayMinutes + start, to: last*dayMinutes + end, state: stateClosed, text: text}
	if m[5] == "geöffnet" {
		x.state = stateOpen
	}
	if x.to <= x.from {
		x = exception{from: min(first, last) * dayMinutes, to: (max(first, last) + 1) * dayMinutes, state: stateUnknown, text: text}
	}
	return x, true
}

// civilDay counts the days of t's calendar date from 1 January 1970.
func civilDay(t time.Time) int {
	return int(time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).Unix() / (24 * 60 * 60))
}

// ReadSchedule reads a place's hours and their exceptions. ok is false
// when nothing is known: no whole-day flag and no readable entry or
// exception.
func ReadSchedule(h Hours) (s Schedule, ok bool) {
	s.land = h.Land
	for _, text := range h.Exceptions {
		x, ok := parseException(text)
		if !ok {
			s.Unreadable, s.lost = append(s.Unreadable, text), true
			continue
		}
		s.exceptions = append(s.exceptions, x)
	}
	if h.WholeDay != nil && *h.WholeDay {
		s.WholeDay = true
		return s, true
	}
	exceptionsUnread := len(s.Unreadable)
	if h.Text != "" {
		s.Words = h.Text
		if s.entries, ok = parseText(h.Text); !ok {
			s.Unreadable = append(s.Unreadable, h.Text)
		}
	}
	words := make([]string, 0, len(h.Times))
	for _, e := range h.Times {
		clock := " " + wallTime(e.Start) + "-" + wallTime(e.End)
		if e.Start == "" && e.End == "" {
			clock = ""
		}
		words = append(words, strings.TrimSpace(e.Text+clock))
		label := strings.TrimSpace(e.Text)
		if label == "" {
			label = "(ohne Text)"
		}
		days, okDays := ParseDays(e.Text)
		start, okStart := ParseClock(e.Start)
		end, okEnd := ParseClock(e.End)
		if !okDays || !okStart || !okEnd || (start == end && start != 0) {
			s.Unreadable = append(s.Unreadable, label)
			continue
		}
		s.entries = append(s.entries, entryOf(days, start, end))
	}
	if len(words) > 0 {
		s.Words = strings.Join(words, "; ")
	}
	s.WholeDay = len(s.Unreadable) == exceptionsUnread && aroundTheClock(s.entries)
	return s, len(s.entries)+len(s.exceptions) > 0
}

// entryOf is the entry of days from start to end: one that ends no later than
// it starts runs into the next day, and an end at 23:59 is the end of the day.
func entryOf(days Days, start, end int) entry {
	if end == dayMinutes-1 {
		end = dayMinutes
	}
	if end <= start {
		end += dayMinutes
	}
	return entry{Days: days, start: start, end: end}
}

// wallTime is a published clock time without its seconds.
func wallTime(s string) string {
	if m := clockRe.FindStringSubmatch(s); m != nil {
		return m[1] + ":" + m[2]
	}
	return strings.TrimSpace(s)
}

// berlin is the zone every open_at text and opening hour is read in; the
// zone database is the runtime image's, as for every other Berlin read.
var berlin, _ = time.LoadLocation("Europe/Berlin")

// OpenAt says whether the schedule has the place open at the instant, by
// the Berlin wall clock: a published exception first, then the hours of the
// day, on a public holiday of the Land those stated for holidays. known is
// false when the hours do not say: none are held for that day, an entry or
// exception that cannot be read might decide, or it is not known whether the
// day is a holiday and the two readings differ.
func (s Schedule) OpenAt(at time.Time) (open, known bool) {
	w := at.In(berlin)
	state := s.stateAt(civilDay(w), w.Hour()*60+w.Minute())
	return state == stateOpen, state != stateUnknown
}

// stateAt is the state at a minute of a day.
func (s Schedule) stateAt(day, minute int) openState {
	if s.lost {
		return stateUnknown
	}
	if state, stated := s.exceptionAt(day*dayMinutes + minute); stated {
		return state
	}
	today := s.dayState(day, minute)
	if today == stateOpen {
		return today
	}
	// yesterday's hours past midnight, unless an exception closed the evening
	evening, stated := s.exceptionAt(day*dayMinutes - 1)
	if stated && evening == stateClosed {
		return today
	}
	before := s.dayState(day-1, minute+dayMinutes)
	switch {
	case before == stateClosed:
		return today
	case stated && evening == stateUnknown:
		return stateUnknown
	}
	return before
}

// exceptionAt is the state the exceptions give a wall-clock minute; stated is
// false when none holds then, and two that contradict each other say nothing.
func (s Schedule) exceptionAt(minute int) (state openState, stated bool) {
	for _, x := range s.exceptions {
		if minute < x.from || minute >= x.to {
			continue
		}
		if stated && x.state != state {
			return stateUnknown, true
		}
		state, stated = x.state, true
	}
	return state, stated
}

// openingsOf are the exceptions that open the station and begin on the day or
// cover it: they state that day's hours in place of the usual ones. ended is
// whether one that began on an earlier day ends within the day: what holds
// after its end is not said.
func (s Schedule) openingsOf(day int) (openings []exception, ended bool) {
	start, end := day*dayMinutes, (day+1)*dayMinutes
	for _, x := range s.exceptions {
		switch {
		case x.state != stateOpen || x.from >= end || x.to <= start:
		case x.from >= start || x.to >= end:
			openings = append(openings, x)
		default:
			ended = true
		}
	}
	return openings, ended
}

// dayState is the state the hours of a day give a minute counted from its
// midnight, past 24:00 on the next day, the exceptions that hold at that
// minute apart (stateAt). The usual hours are open for certain only when no
// exception leaves a doubt about them: after an opening of several days has
// ended, or on a day whose openings lie wholly outside the usual hours, which
// may be further hours or the only ones, they are unknown.
func (s Schedule) dayState(day, minute int) openState {
	usual := s.usualOf(day)
	openings, ended := s.openingsOf(day)
	if len(openings) == 0 {
		if state := usual(minute); state != stateOpen || !ended {
			return state
		}
		return stateUnknown
	}
	if usual(minute) != stateOpen {
		return stateClosed
	}
	for _, x := range openings {
		from, to := max(x.from-day*dayMinutes, 0), x.to-day*dayMinutes
		// two spans meet when one of them begins within the other
		if usual(from) == stateOpen || slices.ContainsFunc(s.entries, func(e entry) bool {
			return e.start >= from && e.start < to && usual(e.start) == stateOpen
		}) {
			return stateClosed
		}
	}
	return stateUnknown
}

// usualOf gives the state the usual hours of a day state at a minute from its
// midnight. Where it is not known whether the day is a holiday, it is known
// only when both readings agree.
func (s Schedule) usualOf(day int) func(minute int) openState {
	if s.WholeDay {
		return func(minute int) openState {
			if minute < dayMinutes {
				return stateOpen
			}
			return stateClosed
		}
	}
	date := time.Unix(int64(day)*24*60*60, 0).UTC()
	weekday := (int(date.Weekday()) + 6) % 7
	holiday := rules.PublicHoliday(date.Year(), date.Month(), date.Day(), s.land)
	return func(minute int) openState {
		state := s.usualState(weekday, holiday == rules.HolidayYes, minute)
		if holiday == rules.HolidayUnknown && s.usualState(weekday, true, minute) != state {
			return stateUnknown
		}
		return state
	}
}

// usualState is the state the entries give a minute of a weekday that is a
// holiday or not.
func (s Schedule) usualState(weekday int, holiday bool, minute int) openState {
	hours, silent := s.hoursOf(weekday, holiday)
	switch open, rules := rulesAt(hours, minute); {
	case open > 0 && open == rules:
		return stateOpen
	case open > 0:
		return stateUnknown
	}
	if minute < dayMinutes {
		if silent || len(s.Unreadable) > 0 || len(s.entries) == 0 {
			return stateUnknown
		}
		return stateClosed
	}
	// past midnight a silent holiday leaves open what an entry might reach
	if silent && slices.ContainsFunc(s.entries, func(e entry) bool { return minute < e.end }) {
		return stateUnknown
	}
	return stateClosed
}

// rulesAt counts the rules the entries of a day come from, and those of them
// that have the place open at the minute.
func rulesAt(hours []entry, minute int) (open, rules int) {
	seen := map[int]bool{}
	for _, e := range hours {
		seen[e.rule] = seen[e.rule] || (minute >= e.start && minute < e.end)
	}
	for _, on := range seen {
		if on {
			open++
		}
	}
	return open, len(seen)
}

// hoursOf are the entries that hold on a weekday that is a holiday or not.
// On a holiday these are the ones that name holidays, else those of every
// day; silent is true when the entries do not say what holds: none speaks of
// holidays, one for that weekday does not, or one that cannot be read may.
// Hours of every day and an entry for that weekday that is silent on holidays
// hold beside each other as two rules: only what both state is certain.
// A Sunday that is a holiday keeps its Sunday hours unless an entry names
// holidays; an entry that excludes holidays holds on none.
func (s Schedule) hoursOf(weekday int, holiday bool) (hours []entry, silent bool) {
	ordinary := func(e entry) bool { return slices.Contains(e.Week, weekday) }
	if !holiday {
		return s.entriesWhere(ordinary), false
	}
	if named := s.entriesWhere(func(e entry) bool { return e.holiday == holidayNamed }); len(named) > 0 {
		return named, false
	}
	if len(s.Unreadable) > 0 {
		return nil, true
	}
	daily := s.entriesWhere(func(e entry) bool { return e.holiday == holidayDaily && (weekday != sunday || ordinary(e)) })
	own := s.entriesWhere(func(e entry) bool { return e.holiday == holidaySilent && ordinary(e) })
	if len(daily) > 0 {
		// a rule of its own, whichever rule its entry came from
		for i := range own {
			own[i].rule = -1 - own[i].rule
		}
	}
	if weekday == sunday {
		return slices.Concat(daily, own), false
	}
	spoken := slices.ContainsFunc(s.entries, func(e entry) bool { return e.holiday != holidaySilent })
	if len(daily) == 0 {
		return nil, !spoken || len(own) > 0
	}
	return slices.Concat(daily, own), len(own) > 0
}

// entriesWhere are the entries keep holds for.
func (s Schedule) entriesWhere(keep func(entry) bool) (out []entry) {
	for _, e := range s.entries {
		if keep(e) {
			out = append(out, e)
		}
	}
	return out
}

var (
	openAtFull  = regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2})[T ](\d{1,2}):(\d{2})$`)
	openAtClock = regexp.MustCompile(`^(\d{1,2}):(\d{2})$`)
)

// OpenAtPattern is the shape an open_at text has: a Berlin clock time, or a
// Berlin date and clock time.
const OpenAtPattern = `^(\d{4}-\d{2}-\d{2}[T ])?\d{1,2}:\d{2}$`

// ResolveOpenAt is the instant an open_at text names, as the platform reads
// it: "YYYY-MM-DD HH:MM" a Berlin date and time, "HH:MM" the next time the
// Berlin clock shows it from now on. ok is false for a time the calendar
// does not hold. A wall time that falls in the spring gap is moved forward
// by the gap, and one the autumn fold repeats is the later of the two.
func ResolveOpenAt(text string, now time.Time) (at time.Time, ok bool) {
	text = strings.TrimSpace(text)
	if m := openAtFull.FindStringSubmatch(text); m != nil {
		y, _ := strconv.Atoi(m[1])
		mo, _ := strconv.Atoi(m[2])
		d, _ := strconv.Atoi(m[3])
		h, _ := strconv.Atoi(m[4])
		mi, _ := strconv.Atoi(m[5])
		if h > 23 || mi > 59 || mo < 1 || mo > 12 || d < 1 || d > time.Date(y, time.Month(mo)+1, 0, 0, 0, 0, 0, time.UTC).Day() {
			return time.Time{}, false
		}
		return berlinInstant(y, time.Month(mo), d, h, mi), true
	}
	m := openAtClock.FindStringSubmatch(text)
	if m == nil {
		return time.Time{}, false
	}
	h, _ := strconv.Atoi(m[1])
	mi, _ := strconv.Atoi(m[2])
	if h > 23 || mi > 59 {
		return time.Time{}, false
	}
	n := now.In(berlin)
	today := berlinInstant(n.Year(), n.Month(), n.Day(), h, mi)
	if !today.Before(now) {
		return today, true
	}
	return berlinInstant(n.Year(), n.Month(), n.Day()+1, h, mi), true
}

// berlinInstant is the Berlin wall time as an instant. Go's time.Date
// reads a wall time in the spring gap with the offset before the gap (moved
// forward by it) and one the autumn fold repeats as the later instant, the
// platform's rule for open_at both times (TestResolveOpenAt holds it).
func berlinInstant(y int, mo time.Month, d, h, mi int) time.Time {
	return time.Date(y, mo, d, h, mi, 0, 0, berlin)
}
