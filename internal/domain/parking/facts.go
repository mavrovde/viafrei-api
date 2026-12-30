package parking

import (
	"cmp"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/contact"
	"github.com/mavrovde/viafrei-api/internal/domain/openinghours"
	"github.com/mavrovde/viafrei-api/internal/domain/placefacts"
)

// Facts are what a site's own publisher states of it beside its occupancy.
// Nil is not stated, which is never no: a site that states 0 bays for the
// disabled has none, one that states nothing may have some.
//
// The shared ones are read from the columns every table of places has; the
// Land of its hours is not published, so on a day that is a holiday in some
// Länder only they may be unknown.
type Facts struct {
	placefacts.Facts
	Note          *string
	Address       *Address
	CapacityTotal *int
	// CapacityDisabled are the bays for disabled drivers.
	CapacityDisabled *int
	// UpdatedAt is when the publisher last changed its record, as it states
	// it; ReadAt when the record was last read from it.
	UpdatedAt, ReadAt *time.Time
}

// Address is a site's address: its parts, or one line where the publisher
// writes it so.
type Address struct {
	Street, Number, Postcode, Place, Text *string
}

// words are the texts of a stored object, by their name, none that holds a
// person's detail (contact.Text); anything else than a text is not stated.
type words map[string]string

func wordsOf(raw []byte) words {
	var values map[string]any
	_ = json.Unmarshal(raw, &values)
	out := words{}
	for k, v := range values {
		if text, ok := v.(string); ok {
			if text = strings.TrimSpace(text); contact.Text(&text) != nil {
				out[k] = text
			}
		}
	}
	return out
}

// first is the first of the names that is stated; nil for none.
func (w words) first(names ...string) *string {
	for _, n := range names {
		if v, ok := w[n]; ok {
			return &v
		}
	}
	return nil
}

// webAddress is what may stand as a site's web page.
var webAddress = regexp.MustCompile(`^https?://\S+$`)

// ReadFacts reads the stored facts of a site into f. shared are the columns
// every table of places has, the home of each fact; opening holds the hours and,
// of a source not yet moved, what those columns now hold: an old key is read only
// where its new home is empty, so a row of either form, or of both, is right.
//
//	fee, price_text                     before opening.fees, opening.fee_hours
//	facts.max_stay_min, facts.max_stay  before opening.max_stay
//	website                             before opening.url
func (f *Facts) ReadFacts(shared placefacts.Columns, opening, address []byte) {
	f.Facts = shared.Read("", f.ReadAt)
	w := wordsOf(opening)
	if hours := w.first("opening_hours", "hours", "text"); f.Hours == nil && hours != nil && openinghours.Stated(*hours) {
		f.Hours = &openinghours.Hours{Text: *hours, AsOf: f.ReadAt}
	}
	text, hours := w.first("fees"), w.first("fee_hours")
	if f.Fee != nil {
		text = cmp.Or(f.Fee.Text, text)
	}
	switch {
	case shared.Fee != nil:
		f.Fee.Text = text
		if c := f.Fee.Charged; c != nil && *c && f.Fee.Condition == nil {
			f.Fee.Hours = cmp.Or(f.Fee.Hours, hours)
		}
	case text != nil || hours != nil:
		f.Fee = &placefacts.Fee{Text: text, Hours: hours, Charged: placefacts.Charged(text, hours)}
	}
	if stay := w.first("max_stay"); f.MaxStay == nil && stay != nil {
		f.MaxStay = placefacts.StayOf(*stay)
	}
	if link := w.first("url"); f.Website == nil && link != nil && webAddress.MatchString(*link) {
		f.Website = link
	}
	f.CapacityTotal, f.CapacityDisabled = cmp.Or(f.CapacityTotal, f.Spaces), cmp.Or(f.CapacityDisabled, f.SpacesDisabled)
	f.Note = w.first("note")
	a := wordsOf(address)
	v := Address{Street: a.first("street"), Number: a.first("house_number", "houseNumber"), Postcode: a.first("postcode"),
		Place: a.first("city", "locality"), Text: a.first("text")}
	if v != (Address{}) {
		f.Address = &v
	}
}
