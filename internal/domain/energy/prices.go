package energy

import (
	"encoding/json"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// PublishedPrices are a charge point's prices as they are stored; Fees are its
// fees by time, each read apart (feeOf).
type PublishedPrices struct {
	PerKwh      *float64   `json:"perKwh"`
	PerMinute   *float64   `json:"perMinute"`
	PerSession  *float64   `json:"perSession"`
	TaxIncluded *bool      `json:"taxIncluded"`
	TaxRate     *float64   `json:"taxRate"`
	Currency    *string    `json:"currency"`
	UpdatedAt   *time.Time `json:"updatedAt"`
	Fees        FeeList    `json:"fees"`
}

// FeeList are a point's fees by time in the publisher's form.
type FeeList []json.RawMessage

// unreadFee is a fee of no readable form.
var unreadFee = json.RawMessage(`[]`)

// FeesOf are the fees of a published value: none for null, and for a value that
// is no list one that cannot be read, never none and never an error: a point
// does not spoil the read of the others.
func FeesOf(raw []byte) FeeList {
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		return FeeList{unreadFee}
	}
	return list
}

// UnmarshalJSON is FeesOf.
func (l *FeeList) UnmarshalJSON(raw []byte) error {
	*l = FeesOf(raw)
	return nil
}

// Amount is a published price: never converted, with what its source says of
// the tax.
type Amount struct {
	Value    float64
	Currency string
	// TaxIncluded is nil when the source does not say.
	TaxIncluded *bool
	// TaxRate is in percent; nil when not published.
	TaxRate *float64
}

// The VAT rates, in percent, a stated rate is taken for. One outside them says
// nothing that can be reckoned with: a zero is how sources fill a field they do
// not use.
const (
	leastVATPercent = 2
	mostVATPercent  = 30
)

// Gross is what is paid for the amount and what is known of the tax in it: the
// amount itself when its source says that the tax is included, whatever rate
// stands beside; with the tax of the stated rate added when the source says
// that it is not. Without such a rate it stays net, and an amount whose source
// does not say either stays as it is, its tax not stated: a rate alone does not
// tell.
func (a Amount) Gross() (float64, PriceBasis) {
	if a.TaxIncluded == nil {
		return a.Value, PriceNotStated
	}
	if *a.TaxIncluded {
		return a.Value, PriceGross
	}
	if a.TaxRate == nil || !(*a.TaxRate >= leastVATPercent && *a.TaxRate <= mostVATPercent) {
		return a.Value, PriceNet
	}
	return a.Value * (1 + *a.TaxRate/100), PriceGross
}

// Prices are all prices of one charge point; nil is not published.
type Prices struct {
	PerKwh, PerMinute, PerSession *Amount
	Fees                          []TimeFee
	// FeesUnread is set when a fee above zero could not be read (feeOf).
	FeesUnread bool
	UpdatedAt  *time.Time
}

// free is whether every price published is zero, and each could be read: a part
// that is not listed is not charged.
func (p *Prices) free() bool {
	return p.PerKwh != nil && p.PerKwh.Value == 0 && !hasFee(p) && !p.FeesUnread
}

// negative is whether an amount published is below zero, which nobody pays.
func (p *Prices) negative() bool {
	return slices.ContainsFunc([]*Amount{p.PerKwh, p.PerMinute, p.PerSession}, func(a *Amount) bool { return a != nil && a.Value < 0 })
}

// FeeStart is what the minutes of a fee count from.
type FeeStart string

// The starts: not stated is every fee whose operator does not say so in words.
const (
	FeeFromChargeEnd   FeeStart = "end_of_charging"
	FeeFromChargeStart FeeStart = "start_of_charging"
	FeeFromNotStated   FeeStart = "not_stated"
)

// FeeZone is the clock a fee's hours are written in.
type FeeZone string

// The zones: hours an operator marks as UTC are not turned into local ones.
const (
	FeeLocal FeeZone = "local"
	FeeUTC   FeeZone = "utc"
)

// TimeFee is a fee above zero for the time a point is taken (a blocking fee, a
// parking fee).
type TimeFee struct {
	PerMinute Amount
	// Cap is the most the fee can come to, in the currency and tax of PerMinute.
	Cap                *float64
	FromMin, ToMin     *int
	CountsFrom         FeeStart
	Hours              []FeeHours
	ValidFrom, ValidTo *time.Time
	// Texts are the operator's own sentences, by language.
	Texts []FeeText
	// Translation is of the German sentence, where the operator writes none in
	// the language asked.
	Translation *translation.Result
}

// FeeHours are times of day a fee applies in ("HH:MM"); Days empty is every day.
type FeeHours struct {
	From, To string
	Days     []string
	Zone     FeeZone
}

// FeeText is an operator's sentence about its fee.
type FeeText struct{ Lang, Text string }

// German is the fee's German sentence; nil when it has none.
func (f *TimeFee) German() *string { return f.In("de") }

// In is the fee's sentence in lang; nil when the operator writes none.
func (f *TimeFee) In(lang string) *string {
	for i := range f.Texts {
		if f.Texts[i].Lang == lang {
			return &f.Texts[i].Text
		}
	}
	return nil
}

// publishedFee is a fee by time in the publisher's form.
type publishedFee struct {
	Value     *float64 `json:"value"`
	PriceType *struct {
		Value string `json:"value"`
	} `json:"priceType"`
	PriceCap       *float64 `json:"priceCap"`
	TaxIncluded    *bool    `json:"taxIncluded"`
	TaxRate        *float64 `json:"taxRate"`
	Applicability  minutes  `json:"timeBasedApplicability"`
	Period         period   `json:"overallPeriod"`
	AdditionalInfo struct {
		Values []struct {
			Lang  string `json:"lang"`
			Value string `json:"value"`
		} `json:"values"`
	} `json:"additionalInformation"`
}

type minutes struct {
	From *int `json:"fromMinute"`
	To   *int `json:"toMinute"`
}

type period struct {
	Start string `json:"overallStartTime"`
	End   string `json:"overallEndTime"`
	Valid []struct {
		Times []struct {
			Start string `json:"startTimeOfPeriod"`
			End   string `json:"endTimeOfPeriod"`
		} `json:"recurringTimePeriodOfDay"`
		Days []struct {
			Week struct {
				Applicable []struct {
					Value string `json:"value"`
				} `json:"applicableDay"`
			} `json:"comDayWeekMonth"`
		} `json:"recurringDayWeekMonthPeriod"`
	} `json:"validPeriod"`
}

// perMinuteFee is the one kind of fee by time that is answered.
const perMinuteFee = "pricePerMinute"

var (
	// notFrom are the words by which a sentence rules a start out.
	notFrom   = regexp.MustCompile(`(?i)\bnicht (ab|nach) (Ladebeginn|Ladestart)|\bnot (from|after) (the )?(start|beginning) of charging`)
	feeAtEnd  = regexp.MustCompile(`(?i)nach (Ende des Ladevorgangs|Ladeende)|after (the )?(end of charging|charging has ended)`)
	feeAtOnce = regexp.MustCompile(`(?i)\b(ab|nach) (Ladebeginn|Ladestart)|\b(from|after) (the )?(start|beginning) of charging`)
	// someoneToCall is a telephone number, an e-mail address or a person.
	someoneToCall = regexp.MustCompile(`(?i)@|\btel(\.|efon)|ansprechpartner|\+49|\b0[0-9]{2,}[ /-]*[0-9]{4,}`)
	timeOfDay     = regexp.MustCompile(`^([0-2][0-9]:[0-5][0-9])(?::[0-5][0-9](?:\.[0-9]+)?)?(Z|[+-][0-9]{2}:[0-9]{2})?$`)
)

// PricesOf are the prices a point's source publishes; nil when it publishes
// none.
func PricesOf(p *PublishedPrices) *Prices {
	if p == nil {
		return nil
	}
	currency := "EUR"
	if p.Currency != nil {
		currency = *p.Currency
	}
	of := func(v *float64) *Amount {
		if v == nil {
			return nil
		}
		return &Amount{Value: sixDecimals(*v), Currency: currency, TaxIncluded: p.TaxIncluded, TaxRate: percent(p.TaxRate)}
	}
	out := Prices{PerKwh: of(p.PerKwh), PerMinute: of(p.PerMinute), PerSession: of(p.PerSession), UpdatedAt: p.UpdatedAt}
	for _, raw := range p.Fees {
		f, ok := feeOf(raw, currency)
		if ok {
			out.Fees = append(out.Fees, f)
		}
		out.FeesUnread = out.FeesUnread || !ok && !freeOfFee(raw)
	}
	if out.PerKwh == nil && out.PerMinute == nil && out.PerSession == nil && out.Fees == nil {
		return nil
	}
	return &out
}

// feeOf reads a fee by time; false for one of zero, of another kind, or whose
// hours cannot be read: it is never answered as one of the whole day.
func feeOf(raw json.RawMessage, currency string) (TimeFee, bool) {
	var p publishedFee
	if json.Unmarshal(raw, &p) != nil || p.Value == nil || *p.Value <= 0 || p.PriceType != nil && p.PriceType.Value != perMinuteFee {
		return TimeFee{}, false
	}
	hours, ok := p.Period.hours()
	if !ok {
		return TimeFee{}, false
	}
	f := TimeFee{PerMinute: Amount{Value: sixDecimals(*p.Value), Currency: currency, TaxIncluded: p.TaxIncluded, TaxRate: percent(p.TaxRate)},
		Cap: p.PriceCap, FromMin: p.Applicability.From, ToMin: p.Applicability.To, CountsFrom: FeeFromNotStated, Hours: hours,
		ValidFrom: instant(p.Period.Start), ValidTo: instant(p.Period.End)}
	for _, v := range p.AdditionalInfo.Values {
		if text := strings.TrimSpace(v.Value); text != "" && !someoneToCall.MatchString(text) {
			f.Texts = append(f.Texts, FeeText{Lang: strings.ToLower(v.Lang), Text: text})
			if s := feeStart(text); s != FeeFromNotStated {
				f.CountsFrom = s
			}
		}
	}
	return f, true
}

// freeOfFee is whether a fee by time is stated and is none: one of zero.
func freeOfFee(raw json.RawMessage) bool {
	var p struct {
		Value *float64 `json:"value"`
	}
	return json.Unmarshal(raw, &p) == nil && p.Value != nil && *p.Value <= 0
}

// feeStart is what a sentence says the minutes count from; not stated when it
// says neither, or both.
func feeStart(text string) FeeStart {
	text = notFrom.ReplaceAllString(text, "")
	switch end, start := feeAtEnd.MatchString(text), feeAtOnce.MatchString(text); {
	case end && !start:
		return FeeFromChargeEnd
	case start && !end:
		return FeeFromChargeStart
	}
	return FeeFromNotStated
}

// hours are the times of day of the period, none for the whole of every day;
// false when one cannot be read.
func (p period) hours() ([]FeeHours, bool) {
	var out []FeeHours
	for _, v := range p.Valid {
		var days []string
		for _, d := range v.Days {
			for _, a := range d.Week.Applicable {
				days = append(days, strings.ToLower(a.Value))
			}
		}
		if len(v.Times) == 0 && days != nil {
			out = append(out, FeeHours{From: "00:00", To: "24:00", Days: days, Zone: FeeLocal})
		}
		for _, t := range v.Times {
			from, to := timeOfDay.FindStringSubmatch(t.Start), timeOfDay.FindStringSubmatch(t.End)
			if from == nil || to == nil {
				return nil, false
			}
			if days == nil && from[1] == "00:00" && (to[1] == "23:59" || to[1] == "00:00" || to[1] == "24:00") {
				return nil, true
			}
			zone := FeeLocal
			if from[2] == "Z" || from[2] == "+00:00" {
				zone = FeeUTC
			}
			out = append(out, FeeHours{From: from[1], To: to[1], Days: days, Zone: zone})
		}
	}
	return out, true
}

// instant is a published time; nil for one that is none.
func instant(text string) *time.Time {
	t, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return nil
	}
	t = t.UTC()
	return &t
}

// percent is a tax rate in percent: some sources write 0.19 for 19.
func percent(rate *float64) *float64 {
	if rate == nil || *rate <= 0 {
		return rate
	}
	r := *rate
	if r < 1 {
		r *= 100
	}
	r = sixDecimals(r)
	return &r
}

// sixDecimals takes the noise off a number a source wrote from a binary one
// (0.10000000149).
func sixDecimals(v float64) float64 { return math.Round(v*1e6) / 1e6 }

// PlacePrices are the prices of the one point of a place with the lowest price
// per kWh, taxes in where that can be told (Price.Cheaper); at one price, of
// one with a further fee. Where no point has a price per kWh, those of the
// first that publishes any; nil where none does. differ is whether its points
// differ in the price per kWh, fees whether they do in what comes beside it.
func (p Place) PlacePrices() (prices *Prices, differ, fees bool) {
	var best *Price
	var first *Prices
	for _, m := range p.Members {
		for _, pt := range m.Record.Points {
			if pt.Prices == nil {
				continue
			}
			if first == nil {
				first = pt.Prices
			}
			fees = fees || !sameFees(first, pt.Prices)
			g := grossPrice(pt)
			if g == nil {
				continue
			}
			g.Eur = sixDecimals(g.Eur)
			differ = differ || best != nil && *best != *g
			if g.Cheaper(best) || *g == *best && pt.FurtherFee && !hasFee(prices) {
				best, prices = g, pt.Prices
			}
		}
	}
	if prices == nil {
		prices = first
	}
	return prices, differ, fees
}

// hasFee is whether a fee above zero comes beside the price per kWh.
func hasFee(p *Prices) bool {
	return len(p.Fees) > 0 || p.PerMinute != nil && p.PerMinute.Value > 0 || p.PerSession != nil && p.PerSession.Value > 0
}

// sameFees is whether two points cost the same beside the price per kWh; since
// when does not count, as a source states it anew with every reading.
func sameFees(a, b *Prices) bool {
	if len(a.Fees) != len(b.Fees) || !reflect.DeepEqual(a.PerMinute, b.PerMinute) || !reflect.DeepEqual(a.PerSession, b.PerSession) {
		return false
	}
	for i := range a.Fees {
		x, y := a.Fees[i], b.Fees[i]
		x.ValidFrom, y.ValidFrom, x.Translation, y.Translation = nil, nil, nil, nil
		if !reflect.DeepEqual(x, y) {
			return false
		}
	}
	return true
}
