package parking

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/contact"
	"github.com/mavrovde/viafrei-api/internal/domain/openinghours"
)

// Facts are what a site's own publisher states of it beside its occupancy.
// Nil is not stated, which is never no: a site that states 0 bays for the
// disabled has none, one that states nothing may have some.
type Facts struct {
	// Hours are its opening hours; its Land is not published, so on a day
	// that is a holiday in some Länder only the hours may be unknown.
	Hours         *openinghours.Hours
	Fee           *Fee
	MaxStay       *MaxStay
	Note          *string
	Address       *Address
	CapacityTotal *int
	// CapacityDisabled are the bays for disabled drivers.
	CapacityDisabled *int
	// UpdatedAt is when the publisher last changed its record, as it states
	// it; ReadAt when the record was last read from it.
	UpdatedAt, ReadAt *time.Time
}

// Fee is what a site costs.
type Fee struct {
	// Charged is whether parking costs money; nil when the words do not say.
	Charged *bool
	Text    *string
	// Hours are the hours a fee is due in, as published; nil when not stated.
	Hours *string
}

// MaxStay is the longest stay allowed.
type MaxStay struct {
	Text string
	// Minutes is the stay in minutes; nil when it is unlimited or not read.
	Minutes   *int
	Unlimited bool
}

// Address is a site's address: its parts, or one line where the publisher
// writes it so.
type Address struct {
	Street, Number, Postcode, Place, Text *string
}

var (
	free     = regexp.MustCompile(`(?i)^\s*(?:kostenlos|kostenfrei|gebührenfrei|frei|free)\s*$`)
	charged  = regexp.MustCompile(`(?i)(?:gebühren|kosten)pflichtig|\d\s*(?:€|eur\b|euro\b|cent\b|ct\b)|€\s*\d`)
	noLimit  = regexp.MustCompile(`(?i)^\s*(?:unbegrenzt|unbeschränkt|unlimited)\s*$`)
	stayTime = regexp.MustCompile(`^\s*(\d{1,3}):([0-5]\d)\s*$`)
	stayUnit = regexp.MustCompile(`(?i)^\s*(\d{1,4})\s*(min|minuten|h|std\.?|stunden?|tage?)\s*$`)
)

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

// ReadFacts reads the stored opening and address of a site into f.
func (f *Facts) ReadFacts(opening, address []byte) {
	w := wordsOf(opening)
	if hours := w.first("opening_hours", "hours", "text"); hours != nil && openinghours.Stated(*hours) {
		f.Hours = &openinghours.Hours{Text: *hours, AsOf: f.ReadAt}
	}
	if text, hours := w.first("fees"), w.first("fee_hours"); text != nil || hours != nil {
		f.Fee = &Fee{Text: text, Hours: hours, Charged: chargedOf(text, hours)}
	}
	if stay := w.first("max_stay"); stay != nil {
		f.MaxStay = maxStayOf(*stay)
	}
	f.Note = w.first("note")
	a := wordsOf(address)
	v := Address{Street: a.first("street"), Number: a.first("house_number", "houseNumber"), Postcode: a.first("postcode"),
		Place: a.first("city", "locality"), Text: a.first("text")}
	if v != (Address{}) {
		f.Address = &v
	}
}

// chargedOf is whether the words say that parking costs money: hours a fee is
// due in say so by themselves.
func chargedOf(text, hours *string) *bool {
	yes, no := true, false
	switch {
	case hours != nil || charged.MatchString(*text):
		return &yes
	case free.MatchString(*text):
		return &no
	}
	return nil
}

// maxStayOf reads a longest stay: hours and minutes ("13:00"), a number with
// its unit ("15 min"), or none ("unbegrenzt").
func maxStayOf(text string) *MaxStay {
	out := &MaxStay{Text: text, Unlimited: noLimit.MatchString(text)}
	if m := stayTime.FindStringSubmatch(text); m != nil {
		h, _ := strconv.Atoi(m[1])
		n, _ := strconv.Atoi(m[2])
		n += h * 60
		out.Minutes = &n
	} else if m := stayUnit.FindStringSubmatch(text); m != nil {
		n, _ := strconv.Atoi(m[1])
		switch strings.ToLower(m[2])[0] {
		case 'h', 's':
			n *= 60
		case 't':
			n *= 24 * 60
		}
		out.Minutes = &n
	}
	return out
}
