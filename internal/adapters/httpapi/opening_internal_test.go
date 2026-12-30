package httpapi

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/openinghours"
)

// TestThePublishedExceptionsStandInTheAnswer: each exception that is not
// over with its time, its state and its words, in the published order; one
// that cannot be read says so by its nulls, and words that hold a mobile
// number are kept back.
func TestThePublishedExceptionsStandInTheAnswer(t *testing.T) {
	at := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	o := openingHours(openinghours.Hours{Text: "Mo-Sa 7-20 Uhr", Land: "05", Exceptions: openinghours.Exceptions{
		"31.12.2026, 06:00:00 - 31.12.2026, 20:00:00: geöffnet",
		"01.01.2027, 00:00:00 - 01.01.2027, 23:59:59: geschlossen",
		"zum Jahreswechsel bitte anrufen: 0171 5550100",
	}}, at)
	if o == nil || len(o.Exceptions) != 3 {
		t.Fatalf("the answer holds %+v, want three exceptions", o)
	}
	open, closed, unread := o.Exceptions[0], o.Exceptions[1], o.Exceptions[2]
	if open.Open == nil || !*open.Open || open.From == nil || !open.From.Equal(time.Date(2026, 12, 31, 5, 0, 0, 0, time.UTC)) ||
		open.To == nil || !open.To.Equal(time.Date(2026, 12, 31, 19, 0, 0, 0, time.UTC)) || open.Text == nil {
		t.Errorf("the open day is %+v", open)
	}
	if closed.Open == nil || *closed.Open || closed.From == nil || closed.Text == nil {
		t.Errorf("the closed day is %+v", closed)
	}
	if unread.Open != nil || unread.From != nil || unread.To != nil || unread.Text != nil {
		t.Errorf("the exception nobody can read is %+v, want nulls alone", unread)
	}
}

// TestHoursThatNeverChangeKeepNoAnswerShort: an answer notes when its hours
// change next and what they say now; hours that say nothing of a next change
// leave the time the answer may be kept, and its tag, as they are.
func TestHoursThatNeverChangeKeepNoAnswerShort(t *testing.T) {
	next := time.Date(2026, 12, 30, 21, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		s     openinghours.Status
		until time.Time
		shown []string
	}{
		"never":   {openinghours.Status{State: "open"}, time.Time{}, nil},
		"tonight": {openinghours.Status{State: "open", Until: &next, AsksAgainAt: &next}, next, []string{"opening s:1 open 2026-12-30T21:00:00Z"}},
	} {
		n := &cacheNote{}
		noteOpening(context.WithValue(t.Context(), cacheNoteKey{}, n), "s:1", c.s)
		if !n.until.Equal(c.until) || !slices.Equal(n.shown, c.shown) {
			t.Errorf("%s: kept until %v with %q, want %v with %q", name, n.until, n.shown, c.until, c.shown)
		}
	}
}
