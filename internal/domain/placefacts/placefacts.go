// Package placefacts reads what a place states of itself, whatever its kind and
// its source: the columns that every table of places shares (viafrei-database,
// "The facts of a place"). What a column does not hold is not stated, which is
// never "no".
package placefacts

import (
	"encoding/json"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/contact"
	"github.com/mavrovde/viafrei-api/internal/domain/germany"
	"github.com/mavrovde/viafrei-api/internal/domain/openinghours"
)

// Columns are the shared columns of a place as its row holds them; nil is an
// empty one.
type Columns struct {
	OpeningHours, Phone, Website, Wheelchair, Fee, PriceText *string
	Payment, Kind                                            []byte
	StatedOn                                                 *time.Time
}

// Facts are what a place states of itself. Nil is not stated.
type Facts struct {
	Hours *openinghours.Hours
	// Phone and Website are given as stored: which may be, was decided before
	// they were written. No mobile number and no e-mail address leaves in any
	// text all the same (package contact).
	Phone, Website *string
	// Wheelchair is one of Wheelchairs.
	Wheelchair *string
	Payment    *Payment
	Fee        *Fee
	MaxStay    *MaxStay
	MaxHeight  *MaxHeight
	// Spaces are a place's own spaces, SpacesDisabled those for disabled
	// drivers.
	Spaces, SpacesDisabled *int
	// Cuisine are the words of the source for what is cooked.
	Cuisine []string
	// More are the facts of its kind that no field above holds, by name: words
	// of the source and numbers.
	More map[string]any
	// StatedOn is the day the facts were last confirmed.
	StatedOn *time.Time
}

// Why no operator of a place is shown, where more is known than that none is
// stated.
const (
	// OperatorWithheld: one is stated and not shown, for it may be a person.
	OperatorWithheld = "withheld"
	// OperatorPrivate: all that is stated is that the place is run privately.
	OperatorPrivate = "private"
)

// OperatorMark is why no operator is shown (OperatorWithheld,
// OperatorPrivate); "" where none is stated.
func (f Facts) OperatorMark() string {
	for _, mark := range []string{OperatorWithheld, OperatorPrivate} {
		if f.More["operator_"+mark] == "yes" {
			return mark
		}
	}
	return ""
}

// Wheelchairs is the closed list of what is said of a wheelchair user's use of
// a place.
var Wheelchairs = []string{"yes", "limited", "no", "designated"}

// OtherMeans stands for a means of payment that Means does not name.
const OtherMeans = "other"

// Means is the closed list of the means of payment, in the order an answer
// names them.
var Means = []string{"cash", "coins", "notes", "cards", "girocard", "debit_cards", "credit_cards", "visa", "mastercard", "maestro", "american_express",
	"contactless", "apple_pay", "google_pay", "app", "electronic_purses", "fuel_cards", "account_cards", "invoice", OtherMeans}

// Payment is the means of payment a place takes and those it does not, of
// Means; one in neither list is not stated.
type Payment struct{ Accepted, Refused []string }

// Fee is what the use of a place costs.
type Fee struct {
	// Charged is whether it costs money, whenever and for everybody; nil when
	// that is not said, or when the statement says both.
	Charged *bool
	Text    *string
	// Hours are the hours a fee is due in, as published; nil when not stated.
	Hours *string
	// Condition is a statement that is neither a plain one nor its hours, as
	// written ("no @ (stay < 2 h)").
	Condition *string
}

// MaxStay is the longest stay allowed.
type MaxStay struct {
	Text string
	// Minutes is the stay in minutes; nil when it is unlimited or not read.
	Minutes   *int
	Unlimited bool
}

// MaxHeight is the greatest height of a vehicle.
type MaxHeight struct {
	// Centimetres is nil when there is no limit.
	Centimetres *int
	Unlimited   bool
}

// none is what the facts say where the source states that there is no limit.
const none = "none"

// Read reads the columns of a place in the Land of the two-digit key land (""
// when not known), last read at readAt.
func (c Columns) Read(land string, readAt *time.Time) Facts {
	out := Facts{Phone: contact.Text(c.Phone), Website: contact.Web(c.Website), Payment: paymentOf(c.Payment), Fee: feeOf(c.Fee, c.PriceText), StatedOn: c.StatedOn}
	if hours := contact.Text(c.OpeningHours); hours != nil && openinghours.Stated(*hours) {
		out.Hours = &openinghours.Hours{Text: *hours, Land: land, AsOf: readAt}
	}
	if c.Wheelchair != nil && slices.Contains(Wheelchairs, *c.Wheelchair) {
		out.Wheelchair = c.Wheelchair
	}
	out.kind(c.Kind)
	return out
}

// LandOf is the two-digit key of the Land a row of OpenStreetMap names by the
// name of its extract; "" for none.
func LandOf(extract *string) string {
	if extract == nil {
		return ""
	}
	l, _ := germany.LandOf(func(l germany.Land) bool { return l.Slug == *extract })
	return l.Key
}

// kind reads the facts of the place's kind: those with a field of their own
// into it, every other word or number into More. A text that holds a person's
// detail is left out, and so is what is neither.
func (f *Facts) kind(raw []byte) {
	var values map[string]any
	_ = json.Unmarshal(raw, &values)
	take := func(name string) any {
		v := values[name]
		delete(values, name)
		return v
	}
	count := func(name string) *int {
		n, ok := take(name).(float64)
		if !ok || n < 0 || n != float64(int(n)) {
			return nil
		}
		v := int(n)
		return &v
	}
	f.Spaces, f.SpacesDisabled = count("capacity"), count("capacity_disabled")
	// No time and no height at all is no limit but a source's way to leave it open.
	positive := func(name string) *int {
		if n := count(name); n != nil && *n > 0 {
			return n
		}
		return nil
	}
	stay, anyStay := positive("max_stay_min"), take("max_stay") == none
	switch {
	case stay != nil:
		f.MaxStay = &MaxStay{Text: strconv.Itoa(*stay) + " min", Minutes: stay}
	case anyStay:
		f.MaxStay = &MaxStay{Text: "unlimited", Unlimited: true}
	}
	height, anyHeight := positive("max_height_cm"), take("max_height") == none
	if height != nil || anyHeight {
		f.MaxHeight = &MaxHeight{Centimetres: height, Unlimited: height == nil}
	}
	if text, ok := take("cuisine").(string); ok && contact.Text(&text) != nil {
		for word := range strings.SplitSeq(text, ";") {
			if word = strings.TrimSpace(word); word != "" && !slices.Contains(f.Cuisine, word) {
				f.Cuisine = append(f.Cuisine, word)
			}
		}
	}
	for name, v := range values {
		switch v := v.(type) {
		case string:
			if contact.Text(&v) == nil {
				continue
			}
		case float64, bool:
		default:
			continue
		}
		if f.More == nil {
			f.More = map[string]any{}
		}
		f.More[name] = v
	}
}

// paymentOf reads the means of payment, each with yes or no; nil when none is
// stated.
func paymentOf(raw []byte) *Payment {
	var stated map[string]any
	_ = json.Unmarshal(raw, &stated)
	said := map[string]string{}
	for name, v := range stated {
		answer, _ := v.(string)
		if answer != "yes" && answer != "no" {
			continue
		}
		if !slices.Contains(Means, name) {
			if answer == "no" {
				continue // "other means are refused" says nothing
			}
			name = OtherMeans
		}
		said[name] = answer
	}
	if len(said) == 0 {
		return nil
	}
	out := &Payment{}
	for _, m := range Means {
		switch said[m] {
		case "yes":
			out.Accepted = append(out.Accepted, m)
		case "no":
			out.Refused = append(out.Refused, m)
		}
	}
	return out
}

// Common is what the places stated as one state alike: a fact stays where all
// that state it say the same.
func Common(all []Facts) Facts {
	return Facts{
		Hours:          alike(all, func(f Facts) *openinghours.Hours { return f.Hours }),
		Phone:          alike(all, func(f Facts) *string { return f.Phone }),
		Website:        alike(all, func(f Facts) *string { return f.Website }),
		Wheelchair:     alike(all, func(f Facts) *string { return f.Wheelchair }),
		Payment:        alike(all, func(f Facts) *Payment { return f.Payment }),
		Fee:            alike(all, func(f Facts) *Fee { return f.Fee }),
		MaxStay:        alike(all, func(f Facts) *MaxStay { return f.MaxStay }),
		MaxHeight:      alike(all, func(f Facts) *MaxHeight { return f.MaxHeight }),
		Spaces:         alike(all, func(f Facts) *int { return f.Spaces }),
		SpacesDisabled: alike(all, func(f Facts) *int { return f.SpacesDisabled }),
		StatedOn:       alike(all, func(f Facts) *time.Time { return f.StatedOn }),
		Cuisine: deref(alike(all, func(f Facts) *[]string {
			if f.Cuisine == nil {
				return nil
			}
			return &f.Cuisine
		})),
		More: deref(alike(all, func(f Facts) *map[string]any {
			if f.More == nil {
				return nil
			}
			return &f.More
		})),
	}
}

// alike is the fact of that every one of all that states it states alike; nil
// when none does or two differ.
func alike[T any](all []Facts, of func(Facts) *T) (out *T) {
	for _, f := range all {
		v := of(f)
		if v == nil {
			continue
		}
		if out != nil && !reflect.DeepEqual(out, v) {
			return nil
		}
		out = v
	}
	return out
}

func deref[T any](v *T) (out T) {
	if v != nil {
		out = *v
	}
	return out
}

// feePart is one statement of a fee, plain or with its condition.
var feePart = regexp.MustCompile(`^\s*;?\s*(yes|no)(?:\s*@\s*(?:\(([^()]*)\)|([^;()]+)))?\s*(?:;|$)`)

// feeOf reads a fee and its price; nil when neither is stated. A price alone
// says that the use costs money where its words do.
func feeOf(fee, price *string) *Fee {
	price, fee = contact.Text(price), contact.Text(fee)
	if fee == nil && price == nil {
		return nil
	}
	if fee == nil {
		return &Fee{Text: price, Charged: Charged(price, nil)}
	}
	out := &Fee{Text: price}
	// said are the statements by their form: plain, and under a condition
	said, last := map[bool][]bool{}, ""
	for rest := *fee; strings.TrimSpace(rest) != ""; {
		m := feePart.FindStringSubmatch(rest)
		if m == nil {
			return &Fee{Text: price, Condition: fee}
		}
		rest = rest[len(m[0]):]
		if last = strings.TrimSpace(m[2] + m[3]); last == "" {
			said[true] = append(said[true], m[1] == "yes")
		} else {
			said[false] = append(said[false], m[1] == "yes")
		}
	}
	plain, under := said[true], said[false]
	if len(plain) == 0 && len(under) == 1 && under[0] && isHours(last) {
		out.Charged, out.Hours = &under[0], &last
		return out.Settled()
	}
	if len(plain) > 0 && !slices.Contains(append(plain, under...), !plain[0]) {
		out.Charged = &plain[0]
	}
	if len(under) > 0 || out.Charged == nil {
		out.Condition = fee
	}
	return out.Settled()
}

// Settled is the fee f, which says neither yes nor no where its parts
// contradict each other: free beside the hours a fee is due in or a price, or
// a fee beside a word for nothing.
func (f *Fee) Settled() *Fee {
	if f.Charged == nil {
		return f
	}
	if f.Text != nil {
		if words := Charged(f.Text, nil); words != nil && *words != *f.Charged {
			f.Charged = nil
			return f
		}
	}
	if f.Hours != nil && !*f.Charged {
		f.Charged = nil
	}
	return f
}

// isHours is whether a condition is hours alone.
func isHours(text string) bool {
	_, ok := openinghours.ReadSchedule(openinghours.Hours{Text: text})
	return ok
}

var (
	free     = regexp.MustCompile(`(?i)^\s*(?:kostenlos|kostenfrei|gebührenfrei|frei|free|(?:nicht|un)\s*(?:gebühren|kosten)pflichtig|keine\s+gebühr(?:en)?)\s*$`)
	notDue   = regexp.MustCompile(`(?i)(?:nicht|un)\s*(?:gebühren|kosten)pflichtig`)
	due      = regexp.MustCompile(`(?i)(?:gebühren|kosten)pflichtig`)
	amount   = regexp.MustCompile(`(?i)(\d+(?:[.,]\d+)?)\s*(?:€|eur\b|euro\b|cent\b|ct\b)|(?:€|eur\b|euro\b)\s*(\d+(?:[.,]\d+)?)`)
	nothing  = regexp.MustCompile(`^[0.,]+$`)
	noLimit  = regexp.MustCompile(`(?i)^\s*(?:unbegrenzt|unbeschränkt|unlimited)\s*$`)
	stayTime = regexp.MustCompile(`^\s*(\d{1,3}):([0-5]\d)\s*$`)
	stayUnit = regexp.MustCompile(`(?i)^\s*(\d{1,4})\s*(min|minuten|h|std\.?|stunden?|tage?)\s*$`)
)

// Charged is whether the words say that parking costs money: an amount above
// nothing, the word for it, or hours a fee is due in. An amount of nothing
// alone is free; words that say both, or neither, are not read.
func Charged(text, hours *string) *bool {
	yes, no := true, false
	if text == nil {
		return &yes
	}
	paid, zero := false, false
	for _, m := range amount.FindAllStringSubmatch(*text, -1) {
		if nothing.MatchString(m[1] + m[2]) {
			zero = true
		} else {
			paid = true
		}
	}
	gratis := free.MatchString(*text) || (zero && strings.TrimSpace(amount.ReplaceAllString(*text, "")) == "")
	switch {
	case paid && !notDue.MatchString(*text):
		return &yes
	case gratis && !paid && hours == nil:
		return &no
	case paid || gratis || zero || notDue.MatchString(*text):
		return nil
	case hours != nil || due.MatchString(*text):
		return &yes
	}
	return nil
}

// StayOf reads a longest stay: hours and minutes ("13:00"), a number with
// its unit ("15 min"), or none ("unbegrenzt").
func StayOf(text string) *MaxStay {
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
