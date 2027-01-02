package httpapi

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/openinghours"
	"github.com/mavrovde/viafrei-api/internal/domain/placefacts"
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

// TestTheOpeningNoteOfAChargingPlaceNamesItsItem: what the cache is told of a
// place's hours names the place as the answer does, also where its source is
// read under another name than its references have.
func TestTheOpeningNoteOfAChargingPlaceNamesItsItem(t *testing.T) {
	for _, source := range []string{"autobahn", "autobahn_charging", "src-alpha-energy"} {
		n := &cacheNote{}
		a := features.PlacesAnswer{Answer: features.Answer[energy.Place]{At: time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC), Items: []energy.Place{{
			Members: []energy.Judged{{Record: energy.PlaceRecord{Source: source, SiteID: "29804"}}},
			Facts:   placefacts.Facts{Hours: &openinghours.Hours{Text: "Mo-Sa 7-20 Uhr", Land: "05"}}}}}}
		items, _ := chargingPlaces(context.WithValue(t.Context(), cacheNoteKey{}, n), a)
		if len(items) != 1 || items[0].ID != energy.SiteRef(source, "29804") || len(n.shown) == 0 || !strings.HasPrefix(n.shown[0], "opening "+items[0].ID+" ") {
			t.Errorf("%s: %+v, noted %q", source, items, n.shown)
		}
	}
}

// TestTheRecordOfAChargePointIsNamedAsItsSiteIs: of the point's own site
// where it has one, else of the record's, by the public name of the source.
func TestTheRecordOfAChargePointIsNamedAsItsSiteIs(t *testing.T) {
	own := "29805"
	for source, public := range map[string]string{"autobahn": "autobahn", "autobahn_charging": "autobahn", "src-alpha-energy": "src-alpha-energy"} {
		r := energy.PlaceRecord{Source: source, SiteID: "29804"}
		if got := *recordID(r, energy.PlacePoint{}); got != public+":29804" {
			t.Errorf("%s: %q", source, got)
		}
		if got := *recordID(r, energy.PlacePoint{SiteID: &own}); got != public+":29805" {
			t.Errorf("%s, a point with a site of its own: %q", source, got)
		}
	}
}
