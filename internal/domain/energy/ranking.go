package energy

import (
	"cmp"
	"math"
	"slices"
	"time"
)

// PowerClass is the class of charge points whose prices are compared with one
// another: slow charging is always cheaper than fast.
type PowerClass string

// The classes.
const (
	ClassAC      PowerClass = "ac"
	ClassDC      PowerClass = "dc_below_150"
	ClassFrom150 PowerClass = "from_150"
)

// PowerClasses are the classes in their order.
var PowerClasses = []PowerClass{ClassAC, ClassDC, ClassFrom150}

// classFromKw is the power from which a point is of the fastest class,
// whatever its current is called.
const classFromKw = 150

// ClassOf is the class of a point; "" when its source does not state enough to
// tell: neither a power of the fastest class nor its current, or direct current
// of no stated power.
func ClassOf(current *Current, kw *float64) PowerClass {
	stated := kw != nil && *kw > 0
	switch {
	case stated && *kw >= classFromKw:
		return ClassFrom150
	case current != nil && *current == CurrentAC:
		return ClassAC
	case current != nil && *current == CurrentDC && stated:
		return ClassDC
	}
	return ""
}

// UnrankedReason is why a point's price is shown and not compared.
type UnrankedReason string

// The reasons, in the order they are looked for.
const (
	NoPricePerKwh      UnrankedReason = "no_price_per_kwh"
	PriceNotPlausible  UnrankedReason = "price_not_plausible"
	ClassNotStated     UnrankedReason = "class_not_stated"
	OtherCurrency      UnrankedReason = "other_currency"
	ZeroNotConfirmed   UnrankedReason = "zero_not_confirmed"
	TaxNotStated       UnrankedReason = "tax_not_stated"
	PriceDateNotStated UnrankedReason = "price_date_not_stated"
	PriceOld           UnrankedReason = "price_old"
	FeeByTime          UnrankedReason = "fee_by_time"
	FeeNotReadable     UnrankedReason = "fee_not_readable"
)

// UnrankedReasons are the reasons.
var UnrankedReasons = []UnrankedReason{NoPricePerKwh, PriceNotPlausible, ClassNotStated, OtherCurrency, ZeroNotConfirmed, TaxNotStated, PriceDateNotStated, PriceOld, FeeByTime, FeeNotReadable}

// Comparison is what charging prices are compared by (charging.compare_*): one
// charge of Kwh, so that a fee per charge counts in it, the VAT added to a price
// that is stated without it and names no rate, how old a price may be, and how far
// after now its date may lie (a source's clock beside ours). The
// charge takes as long as the point needs for it, at most at the power a usual
// car takes: ACKw at an AC point, DCKw at any other.
type Comparison struct {
	Kwh        float64
	VATPercent float64
	MaxAge     time.Duration
	MaxAhead   time.Duration
	ACKw, DCKw float64
}

// Ranking is a point's price as it is compared, or why it is not.
type Ranking struct {
	Class PowerClass
	// Reason is empty for a price that is compared.
	Reason UnrankedReason
	// PerKwh is what a kWh of the compared charge costs in EUR, VAT and the fee
	// per charge in it; of a price that is compared alone.
	PerKwh float64
	// VATAdded is set when the VAT in it was added here.
	VATAdded bool
	// PricedAt is when the price was last changed, as its source states it.
	PricedAt *time.Time
}

// Ranked is whether the price is compared.
func (r Ranking) Ranked() bool { return r.Reason == "" }

// Rank is the price of the point p as it is compared at now.
func (c Comparison) Rank(p ChargePoint, now time.Time) Ranking {
	r := c.rankUndated(p, now)
	if r.Reason == "" || slices.Index(UnrankedReasons, r.Reason) > slices.Index(UnrankedReasons, PriceDateNotStated) {
		r.Reason = cmp.Or(c.dated(r.PricedAt, now), r.Reason)
	}
	if r.Reason != "" {
		r.PerKwh, r.VATAdded = 0, false
	}
	return r
}

// dated is why a price last changed at at is not compared at now; empty when its
// date lets it.
func (c Comparison) dated(at *time.Time, now time.Time) UnrankedReason {
	switch {
	case at == nil:
		return PriceDateNotStated
	case at.After(now.Add(c.MaxAhead)):
		return PriceNotPlausible
	case at.Before(now.Add(-c.MaxAge)):
		return PriceOld
	}
	return ""
}

// rankUndated is Rank without the age of the price.
func (c Comparison) rankUndated(p ChargePoint, now time.Time) Ranking {
	r := Ranking{Class: ClassOf(p.Current, p.MaxPowerKw)}
	if p.Prices != nil {
		r.PricedAt = p.Prices.UpdatedAt
	}
	if p.Prices == nil || p.Prices.PerKwh == nil {
		r.Reason = NoPricePerKwh
		return r
	}
	kwh, added, basis := c.paid(*p.Prices.PerKwh)
	r.PerKwh, r.VATAdded = kwh, added
	if s := p.Prices.PerSession; s != nil && s.Value > 0 {
		fee, _, _ := c.paid(*s)
		r.PerKwh += fee / c.Kwh
	}
	r.PerKwh = sixDecimals(r.PerKwh)
	switch {
	case p.Prices.negative():
		r.Reason = PriceNotPlausible
	case r.Class == "":
		r.Reason = ClassNotStated
	case p.Prices.PerKwh.Currency != "EUR":
		r.Reason = OtherCurrency
	// A zero is a price only at a point that is free: a source also writes one
	// where another part costs, or where it has no price. No tax changes it.
	case kwh == 0 && !slices.Contains(p.Terms, "free"):
		r.Reason = ZeroNotConfirmed
	case kwh != 0 && basis == PriceNotStated:
		r.Reason = TaxNotStated
	case c.feeByTime(p, r.Class, now):
		r.Reason = FeeByTime
	case p.Prices.FeesUnread:
		r.Reason = FeeNotReadable
	}
	return r
}

// paid is an amount with its VAT, whether that was added here, and what its
// source says of the tax.
func (c Comparison) paid(a Amount) (eur float64, added bool, basis PriceBasis) {
	eur, basis = a.Gross()
	if basis == PriceNet {
		eur, basis = eur*(1+c.VATPercent/100), PriceGross
	}
	return eur, basis == PriceGross && !*a.TaxIncluded && a.Value > 0, basis
}

// feeByTime is whether a fee for the time at the point can fall due while the
// compared charge runs: a price per minute, or a fee by time in force that
// starts before the charge is done. One that counts from the end of the
// charging never does, and one that does not say what it counts from is taken
// at its earliest.
func (c Comparison) feeByTime(p ChargePoint, class PowerClass, now time.Time) bool {
	if m := p.Prices.PerMinute; m != nil && m.Value > 0 {
		return true
	}
	minutes := c.minutes(p.MaxPowerKw, class)
	return slices.ContainsFunc(p.Prices.Fees, func(f TimeFee) bool {
		return f.CountsFrom != FeeFromChargeEnd && (f.FromMin == nil || float64(*f.FromMin) < minutes) &&
			(f.ValidTo == nil || f.ValidTo.After(now)) && (f.ValidFrom == nil || !f.ValidFrom.After(now))
	})
}

// minutes is how long the compared charge takes at a point of kw.
func (c Comparison) minutes(kw *float64, class PowerClass) float64 {
	power := c.DCKw
	if class == ClassAC {
		power = c.ACKw
	}
	if kw != nil && *kw > 0 {
		power = math.Min(power, *kw)
	}
	return c.Kwh * 60 / power
}

// BestPrice is the compared price a site stands in an order by price with.
type BestPrice struct {
	Ranking
	// PointID is the point it is the price of, Published the price per kWh as
	// that point's source states it.
	PointID   string
	Published Amount
}

// RankPrices sets the site's prices as c compares them at now.
func (s *Site) RankPrices(c Comparison, now time.Time) {
	for i := range s.Points {
		p := &s.Points[i]
		r := c.Rank(*p, now)
		p.Ranking = &r
		if r.Ranked() && (s.Best == nil || r.PerKwh < s.Best.PerKwh) {
			s.Best = &BestPrice{Ranking: r, PointID: p.ID, Published: *p.Prices.PerKwh}
		}
	}
}

// KeepClass drops the points that are not of class; an empty one keeps them.
func (s *Site) KeepClass(class PowerClass) {
	if class != "" {
		s.Points = slices.DeleteFunc(s.Points, func(p ChargePoint) bool { return ClassOf(p.Current, p.MaxPowerKw) != class })
	}
}

// FreeFirst puts, in each block of size sites of an order by price, those whose
// live reports say that no point is free after the others whose price is
// compared as theirs is or is not. Among those the lowest price comes first as
// the sites were read: it can have changed since the order was made.
func FreeFirst(sites []Site, size int, now time.Time, limit func(family string) time.Duration) {
	yields := make(map[string]int, len(sites))
	for _, s := range sites {
		if s.Best == nil {
			yields[s.ID] = 2
		}
		if s.FreeNow(now, limit) == NotFree {
			yields[s.ID]++
		}
	}
	for block := range slices.Chunk(sites, size) {
		slices.SortStableFunc(block, func(a, b Site) int {
			by := yields[a.ID] - yields[b.ID]
			if by == 0 && a.Best != nil && b.Best != nil {
				by = cmp.Compare(a.Best.PerKwh, b.Best.PerKwh)
			}
			return by
		})
	}
}
