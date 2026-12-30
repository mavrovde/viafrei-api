package httpapi

import (
	"context"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/openinghours"
)

// OpeningHours are a place's published opening hours, as rows a reader of any
// language can state and in the publisher's own words.
type OpeningHours struct {
	AlwaysOpen     *bool              `json:"alwaysOpen" nullable:"true" doc:"True when it is open around the clock on every day, but for exceptions; null when the published hours could not be read whole: then show text."`
	Times          []OpeningTimes     `json:"times" nullable:"true" doc:"The hours by day; a weekday in no row is a closed day. Null when alwaysOpen is true or null."`
	PublicHolidays string             `json:"publicHolidays" enum:"stated,closed,not_stated" doc:"What the hours say of public holidays: stated = the rows with publicHolidays hold then (or it is always open); closed = closed then; not_stated = they do not say, and the opening state is unknown on such a day. Open enumeration."`
	Exceptions     []OpeningException `json:"exceptions" doc:"The published exceptions that are not over, by day and time; empty when there are none."`
	Text           *string            `json:"text" nullable:"true" doc:"The hours in the publisher's own words, mostly German; null when it publishes only that it is always open."`
}

// OpeningTimes are the hours of some days.
type OpeningTimes struct {
	Weekdays       []string `json:"weekdays" enum:"monday,tuesday,wednesday,thursday,friday,saturday,sunday"`
	PublicHolidays bool     `json:"publicHolidays" doc:"True when these hours hold on public holidays."`
	From           string   `json:"from" doc:"HH:MM, Berlin time."`
	To             string   `json:"to" doc:"HH:MM, Berlin time; 24:00 is the end of the day, and a time no later than from is on the next day."`
}

// OpeningException is one published exception to the hours.
type OpeningException struct {
	From *time.Time `json:"from" nullable:"true" doc:"When it begins; null when the exception could not be read: the opening state is then unknown."`
	To   *time.Time `json:"to" nullable:"true" doc:"When it ends; null with from."`
	Open *bool      `json:"open" nullable:"true" doc:"True when it is open then, false when it is closed, null when that could not be read."`
	Text string     `json:"text" doc:"The exception in the publisher's own words, mostly German."`
}

// openingHours states the hours at the instant of the answer; nil when none
// are published.
func openingHours(h openinghours.Hours, at time.Time) *OpeningHours {
	if h.WholeDay == nil && h.Text == "" && len(h.Times)+len(h.Exceptions) == 0 {
		return nil
	}
	s, _ := openinghours.ReadSchedule(h)
	if !s.WholeDay && s.Words == "" && len(h.Exceptions) == 0 {
		return nil // no more than that it is not always open
	}
	x := h.TableAt(at)
	out := &OpeningHours{AlwaysOpen: x.AlwaysOpen, PublicHolidays: x.Holidays, Exceptions: make([]OpeningException, len(x.Exceptions))}
	if s.Words != "" {
		out.Text = &s.Words
	}
	for _, r := range x.Rows {
		out.Times = append(out.Times, OpeningTimes{Weekdays: r.Weekdays, PublicHolidays: r.Holidays, From: r.From, To: r.To})
	}
	for i, e := range x.Exceptions {
		out.Exceptions[i] = OpeningException{From: e.From, To: e.To, Open: e.Open, Text: e.Text}
	}
	return out
}

// noteOpening tells the cache that what the answer says of the hours of id
// changes with the clock, and when.
func noteOpening(ctx context.Context, id string, s openinghours.Status) {
	if s.AsksAgainAt == nil {
		return
	}
	noteChangesAt(ctx, *s.AsksAgainAt)
	shown := "opening " + id + " " + s.State
	for _, t := range []*time.Time{s.Until, s.OpensAt} {
		if t != nil {
			shown += " " + t.Format(time.RFC3339)
		}
	}
	noteShown(ctx, shown)
}
