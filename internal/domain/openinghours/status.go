package openinghours

import (
	"fmt"
	"slices"
	"time"
)

// The states of a place at an instant.
const (
	Open    = "open"
	Closed  = "closed"
	Unknown = "unknown"
)

// Status is whether a place is open at an instant and when that changes.
type Status struct {
	State string
	// Until is when an open place closes, OpensAt when a closed one opens;
	// nil when the hours do not say, or it does not within horizonDays.
	Until, OpensAt *time.Time
	// AsksAgainAt is when what is said here may be another; nil for a place
	// that never shuts.
	AsksAgainAt *time.Time
}

// horizonDays is how far ahead a change is looked for: a week and a day holds
// every usual change.
const horizonDays = 8

// StateAt is Open, Closed or Unknown at at, by the hours, their exceptions
// and the public holidays of the place's Land.
func (h Hours) StateAt(at time.Time) string {
	s, _ := ReadSchedule(h)
	switch open, known := s.OpenAt(at); {
	case open:
		return Open
	case known:
		return Closed
	}
	return Unknown
}

// StatusAt is the state at at and when it changes. A change into hours that
// are not known is none: then nothing says until when.
func (h Hours) StatusAt(at time.Time) Status {
	out := Status{State: h.StateAt(at)}
	s, ok := ReadSchedule(h)
	if !ok || s.lost || s.WholeDay && len(s.exceptions) == 0 {
		return out
	}
	change, to, found := s.changeAfter(at)
	if !found {
		change = at.AddDate(0, 0, 1)
	}
	out.AsksAgainAt = &change
	switch {
	case !found:
	case out.State == Open && to == stateClosed:
		out.Until = &change
	case out.State == Closed && to == stateOpen:
		out.OpensAt = &change
	}
	return out
}

// changeAfter is the first instant after at with another state than at's, and
// that state; found is false when there is none within the horizon.
func (s Schedule) changeAfter(at time.Time) (change time.Time, to openState, found bool) {
	w := at.In(berlin)
	today, minute := civilDay(w), w.Hour()*60+w.Minute()
	now := s.stateAt(today, minute)
	for day := today; day <= today+horizonDays; day++ {
		for _, m := range s.changePoints(day) {
			if day == today && m <= minute {
				continue
			}
			if state := s.stateAt(day, m); state != now {
				d := time.Unix(int64(day)*24*60*60, 0).UTC()
				return berlinInstant(d.Year(), d.Month(), d.Day(), m/60, m%60).UTC(), state, true
			}
		}
	}
	return time.Time{}, stateUnknown, false
}

// changePoints are the minutes of a day the state can change at, in order:
// its midnight, where an entry begins or ends, and where an exception does.
func (s Schedule) changePoints(day int) []int {
	points := []int{0}
	for _, e := range s.entries {
		points = append(points, e.start, e.end%dayMinutes)
	}
	for _, x := range s.exceptions {
		for _, m := range []int{x.from - day*dayMinutes, x.to - day*dayMinutes} {
			if m > 0 && m < dayMinutes {
				points = append(points, m)
			}
		}
	}
	slices.Sort(points)
	return slices.Compact(points)
}

// Weekdays are the days of the week as a table names them, Monday first.
var Weekdays = []string{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"}

// What a table says of public holidays.
const (
	HolidaysStated    = "stated"
	HolidaysClosed    = "closed"
	HolidaysNotStated = "not_stated"
)

// Table is a schedule as rows, for a reader of any language.
type Table struct {
	// AlwaysOpen is open around the clock on every day; nil when the hours
	// cannot be read whole, and then Rows is nil.
	AlwaysOpen *bool
	Rows       []Row
	// Holidays is what the hours say of public holidays.
	Holidays   string
	Exceptions []Exception
}

// Row are the days hours hold on, and the hours; a To of "24:00" is midnight,
// one before From is on the next day.
type Row struct {
	Weekdays []string
	Holidays bool
	From, To string
}

// Exception is a published exception: from an instant to another open or
// closed; Open is nil, and From and To where they cannot be read, when it does
// not say.
type Exception struct {
	From, To *time.Time
	Open     *bool
	Text     string
}

// TableAt is the hours as rows, with the exceptions that are not over at at.
func (h Hours) TableAt(at time.Time) Table {
	s, ok := ReadSchedule(h)
	out := Table{Holidays: HolidaysNotStated}
	readable := ok && (s.WholeDay || len(s.entries) > 0)
	for _, x := range s.exceptions {
		from, to := instantOf(x.from), instantOf(x.to)
		if to.After(at) {
			e := Exception{From: &from, To: &to, Text: x.text}
			if x.state != stateUnknown {
				open := x.state == stateOpen
				e.Open = &open
			}
			out.Exceptions = append(out.Exceptions, e)
		}
	}
	hours := s.Unreadable
	for _, text := range h.Exceptions {
		if i := slices.Index(hours, text); i >= 0 {
			hours = slices.Delete(slices.Clone(hours), i, i+1)
			out.Exceptions = append(out.Exceptions, Exception{Text: text})
		}
	}
	if !readable || len(hours) > 0 || contradict(s.entries) {
		return out
	}
	always := s.WholeDay
	out.AlwaysOpen = &always
	if always {
		out.Holidays = HolidaysStated
		return out
	}
	out.Rows, out.Holidays = rowsOf(s.entries)
	return out
}

// rowsOf are the entries as rows, and what they say of public holidays.
func rowsOf(entries []entry) (rows []Row, holidays string) {
	named := slices.ContainsFunc(entries, func(e entry) bool { return e.holiday == holidayNamed })
	holidays, rows = HolidaysNotStated, []Row{}
	for _, e := range entries {
		on := e.holiday == holidayNamed || (e.holiday == holidayDaily && !named)
		switch {
		case on && e.end > e.start:
			holidays = HolidaysStated
		case (on || e.holiday == holidayExcluded) && holidays != HolidaysStated:
			holidays = HolidaysClosed
		}
		if e.end == e.start {
			continue // closed on its days
		}
		r := Row{Holidays: on, Weekdays: []string{}, From: clockText(e.start), To: clockText(e.end)}
		if e.end > dayMinutes {
			r.To = clockText(e.end - dayMinutes)
		}
		for _, d := range e.Week {
			r.Weekdays = append(r.Weekdays, Weekdays[d])
		}
		rows = append(rows, r)
	}
	return rows, holidays
}

func clockText(minute int) string { return fmt.Sprintf("%02d:%02d", minute/60, minute%60) }

// instantOf is a wall-clock minute counted from 1 January 1970 as an instant.
func instantOf(minute int) time.Time {
	d := time.Unix(int64(minute/dayMinutes)*24*60*60, 0).UTC()
	return berlinInstant(d.Year(), d.Month(), d.Day(), minute%dayMinutes/60, minute%60).UTC()
}
