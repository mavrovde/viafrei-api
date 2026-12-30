package energy_test

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

var (
	rankNow = time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	compare = energy.Comparison{Kwh: 30, VATPercent: 19, MaxAge: 90 * 24 * time.Hour, MaxAhead: time.Hour, ACKw: 11, DCKw: 50}
)

func ptr[T any](v T) *T { return &v }

// priced is a point of current and kw whose price says that VAT is included.
func priced(current energy.Current, kw, perKwh float64) energy.ChargePoint {
	return energy.ChargePoint{ID: "p", Current: &current, MaxPowerKw: &kw, Prices: &energy.Prices{
		PerKwh:    &energy.Amount{Value: perKwh, Currency: "EUR", TaxIncluded: ptr(true)},
		UpdatedAt: ptr(rankNow.Add(-24 * time.Hour)),
	}}
}

func TestAPointsPowerClassIsWhatItsSourceStates(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	for _, c := range []struct {
		current *energy.Current
		kw      *float64
		want    energy.PowerClass
	}{
		{ptr(energy.CurrentAC), ptr(22.0), energy.ClassAC},
		{ptr(energy.CurrentAC), nil, energy.ClassAC},
		{ptr(energy.CurrentDC), ptr(149.9), energy.ClassDC},
		{ptr(energy.CurrentDC), ptr(150.0), energy.ClassFrom150},
		{nil, ptr(150.0), energy.ClassFrom150},
		{ptr(energy.CurrentAC), ptr(150.0), energy.ClassFrom150},
		{nil, ptr(50.0), ""},
		{ptr(energy.CurrentDC), nil, ""},
		{ptr(energy.CurrentDC), ptr(0.0), ""},
		{nil, nil, ""},
	} {
		if got := energy.ClassOf(c.current, c.kw); got != c.want {
			t.Errorf("%v of %v: %q, want %q", c.current, c.kw, got, c.want)
		}
	}
}

// A price is compared with VAT and the fee per charge in it, and one that
// cannot be says why.
func TestAPriceIsComparedOrSaysWhyNot(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	fee := func(perMinute float64, edit func(*energy.TimeFee)) func(*energy.ChargePoint) {
		return func(p *energy.ChargePoint) {
			f := energy.TimeFee{PerMinute: energy.Amount{Value: perMinute}, CountsFrom: energy.FeeFromNotStated}
			edit(&f)
			p.Prices.Fees = []energy.TimeFee{f}
		}
	}
	for name, c := range map[string]struct {
		edit   func(*energy.ChargePoint)
		reason energy.UnrankedReason
		perKwh float64
		added  bool
	}{
		"gross":        {func(*energy.ChargePoint) {}, "", 0.5, false},
		"net, no rate": {func(p *energy.ChargePoint) { p.Prices.PerKwh.TaxIncluded = ptr(false) }, "", 0.595, true},
		"net, a stated rate": {func(p *energy.ChargePoint) {
			p.Prices.PerKwh.TaxIncluded, p.Prices.PerKwh.TaxRate = ptr(false), ptr(20.0)
		}, "", 0.6, true},
		"a fee per charge": {func(p *energy.ChargePoint) {
			p.Prices.PerSession = &energy.Amount{Value: 3, Currency: "EUR", TaxIncluded: ptr(true)}
		}, "", 0.6, false},
		"a fee per charge of zero": {func(p *energy.ChargePoint) {
			p.Prices.PerSession = &energy.Amount{Currency: "EUR", TaxIncluded: ptr(true)}
		}, "", 0.5, false},
		"no prices":           {func(p *energy.ChargePoint) { p.Prices = nil }, energy.NoPricePerKwh, 0, false},
		"no price per kWh":    {func(p *energy.ChargePoint) { p.Prices.PerKwh = nil }, energy.NoPricePerKwh, 0, false},
		"no class":            {func(p *energy.ChargePoint) { p.Current = nil }, energy.ClassNotStated, 0, false},
		"another currency":    {func(p *energy.ChargePoint) { p.Prices.PerKwh.Currency = "CHF" }, energy.OtherCurrency, 0, false},
		"tax not stated":      {func(p *energy.ChargePoint) { p.Prices.PerKwh.TaxIncluded = nil }, energy.TaxNotStated, 0, false},
		"no date":             {func(p *energy.ChargePoint) { p.Prices.UpdatedAt = nil }, energy.PriceDateNotStated, 0, false},
		"of the last day":     {func(p *energy.ChargePoint) { p.Prices.UpdatedAt = ptr(rankNow.Add(-compare.MaxAge)) }, "", 0.5, false},
		"too old":             {func(p *energy.ChargePoint) { p.Prices.UpdatedAt = ptr(rankNow.Add(-compare.MaxAge - time.Second)) }, energy.PriceOld, 0, false},
		"tax before the date": {func(p *energy.ChargePoint) { p.Prices.PerKwh.TaxIncluded, p.Prices.UpdatedAt = nil, nil }, energy.TaxNotStated, 0, false},
		"the date before a fee": {func(p *energy.ChargePoint) {
			p.Prices.PerMinute, p.Prices.UpdatedAt = &energy.Amount{Value: 0.1}, nil
		}, energy.PriceDateNotStated, 0, false},
		"per minute":         {func(p *energy.ChargePoint) { p.Prices.PerMinute = &energy.Amount{Value: 0.1} }, energy.FeeByTime, 0, false},
		"per minute of zero": {func(p *energy.ChargePoint) { p.Prices.PerMinute = &energy.Amount{} }, "", 0.5, false},
		"a fee unread":       {func(p *energy.ChargePoint) { p.Prices.FeesUnread = true }, energy.FeeNotReadable, 0, false},
		// Every part zero is free, whatever is known of its tax.
		"zero":                 {func(p *energy.ChargePoint) { p.Prices.PerKwh.Value = 0 }, "", 0, false},
		"zero, tax not stated": {func(p *energy.ChargePoint) { p.Prices.PerKwh.Value, p.Prices.PerKwh.TaxIncluded = 0, nil }, "", 0, false},
		"all parts zero, tax not stated": {func(p *energy.ChargePoint) {
			p.Prices.PerKwh.Value, p.Prices.PerKwh.TaxIncluded = 0, nil
			p.Prices.PerSession, p.Prices.PerMinute = &energy.Amount{Currency: "EUR"}, &energy.Amount{Currency: "EUR"}
		}, "", 0, false},
		"zero beside a fee per charge, tax not stated": {func(p *energy.ChargePoint) {
			p.Prices.PerKwh.Value, p.Prices.PerKwh.TaxIncluded, p.Prices.PerSession = 0, nil, &energy.Amount{Value: 1, Currency: "EUR"}
		}, energy.TaxNotStated, 0, false},
		"zero beside a price per minute, tax not stated": {func(p *energy.ChargePoint) {
			p.Prices.PerKwh.Value, p.Prices.PerKwh.TaxIncluded, p.Prices.PerMinute = 0, nil, &energy.Amount{Value: 0.1, Currency: "EUR"}
		}, energy.TaxNotStated, 0, false},
		"zero beside a fee by time, tax not stated": {func(p *energy.ChargePoint) {
			fee(0.1, func(f *energy.TimeFee) { f.FromMin = ptr(600) })(p)
			p.Prices.PerKwh.Value, p.Prices.PerKwh.TaxIncluded = 0, nil
		}, energy.TaxNotStated, 0, false},
		"zero beside a fee unread, tax not stated": {func(p *energy.ChargePoint) {
			p.Prices.PerKwh.Value, p.Prices.PerKwh.TaxIncluded, p.Prices.FeesUnread = 0, nil, true
		}, energy.TaxNotStated, 0, false},
		"zero beside a fee per charge": {func(p *energy.ChargePoint) {
			p.Prices.PerKwh.Value, p.Prices.PerSession = 0, &energy.Amount{Value: 1, Currency: "EUR", TaxIncluded: ptr(true)}
		}, energy.ZeroNotConfirmed, 0, false},
		"zero, old": {func(p *energy.ChargePoint) {
			p.Prices.PerKwh.Value, p.Prices.UpdatedAt = 0, ptr(rankNow.Add(-compare.MaxAge-time.Second))
		}, energy.PriceOld, 0, false},
		"below zero":           {func(p *energy.ChargePoint) { p.Prices.PerKwh.Value = -0.01 }, energy.PriceNotPlausible, 0, false},
		"a charge below zero":  {func(p *energy.ChargePoint) { p.Prices.PerSession = &energy.Amount{Value: -1} }, energy.PriceNotPlausible, 0, false},
		"a minute below zero":  {func(p *energy.ChargePoint) { p.Prices.PerMinute = &energy.Amount{Value: -1} }, energy.PriceNotPlausible, 0, false},
		"below zero, no class": {func(p *energy.ChargePoint) { p.Prices.PerKwh.Value, p.Current = -1, nil }, energy.PriceNotPlausible, 0, false},
		"below zero, no date":  {func(p *energy.ChargePoint) { p.Prices.PerKwh.Value, p.Prices.UpdatedAt = -1, nil }, energy.PriceNotPlausible, 0, false},
		"a little ahead":       {func(p *energy.ChargePoint) { p.Prices.UpdatedAt = ptr(rankNow.Add(compare.MaxAhead)) }, "", 0.5, false},
		"dated after now":      {func(p *energy.ChargePoint) { p.Prices.UpdatedAt = ptr(rankNow.Add(compare.MaxAhead + time.Second)) }, energy.PriceNotPlausible, 0, false},
		"the tax before a date": {func(p *energy.ChargePoint) {
			p.Prices.PerKwh.TaxIncluded, p.Prices.UpdatedAt = nil, ptr(rankNow.Add(compare.MaxAhead+time.Second))
		}, energy.TaxNotStated, 0, false},
		"zero, free": {func(p *energy.ChargePoint) {
			p.Prices.PerKwh.Value, p.Prices.PerKwh.TaxIncluded, p.Terms = 0, ptr(false), []string{"free"}
		}, "", 0, false},
		// 30 kWh at 50 kW are 36 minutes, at a point of 20 kW 90.
		"a fee at once":           {fee(0.1, func(*energy.TimeFee) {}), energy.FeeByTime, 0, false},
		"a fee within the charge": {fee(0.1, func(f *energy.TimeFee) { f.FromMin = ptr(35) }), energy.FeeByTime, 0, false},
		"a fee after the charge":  {fee(0.1, func(f *energy.TimeFee) { f.FromMin = ptr(36) }), "", 0.5, false},
		"a fee within a slow charge": {func(p *energy.ChargePoint) {
			fee(0.1, func(f *energy.TimeFee) { f.FromMin = ptr(89) })(p)
			p.MaxPowerKw = ptr(20.0)
		}, energy.FeeByTime, 0, false},
		"a fee after an AC charge": {func(p *energy.ChargePoint) {
			fee(0.1, func(f *energy.TimeFee) { f.FromMin = ptr(164) })(p)
			p.Current, p.MaxPowerKw = ptr(energy.CurrentAC), nil
		}, "", 0.5, false},
		"a fee within an AC charge": {func(p *energy.ChargePoint) {
			fee(0.1, func(f *energy.TimeFee) { f.FromMin = ptr(163) })(p)
			p.Current, p.MaxPowerKw = ptr(energy.CurrentAC), ptr(0.0)
		}, energy.FeeByTime, 0, false},
		"a fee from the end": {fee(0.1, func(f *energy.TimeFee) { f.CountsFrom = energy.FeeFromChargeEnd }), "", 0.5, false},
		"a fee that ended":   {fee(0.1, func(f *energy.TimeFee) { f.ValidTo = ptr(rankNow) }), "", 0.5, false},
		"a fee to come":      {fee(0.1, func(f *energy.TimeFee) { f.ValidFrom = ptr(rankNow.Add(time.Second)) }), "", 0.5, false},
		"a fee in force": {fee(0.1, func(f *energy.TimeFee) {
			f.ValidFrom, f.ValidTo = ptr(rankNow), ptr(rankNow.Add(time.Second))
		}), energy.FeeByTime, 0, false},
	} {
		p := priced(energy.CurrentDC, 50, 0.5)
		c.edit(&p)
		got := compare.Rank(p, rankNow)
		if got.Reason != c.reason || got.PerKwh != c.perKwh || got.VATAdded != c.added || got.Ranked() != (c.reason == "") {
			t.Errorf("%s: %+v, want %q %v %v", name, got, c.reason, c.perKwh, c.added)
		}
	}
}

// A fee of zero is none; one above zero whose hours cannot be read, and one of
// no readable form, are said to be unread.
func TestAFeeThatCannotBeReadIsSaid(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	for raw, unread := range map[string]bool{
		`{"value": 0}`: false,
		`{"value": 0.1, "priceType": {"value": "pricePerMinute"}}`: false,
		`{"value": 0.1, "priceType": {"value": "other"}}`:          true,
		`[]`: true, `{}`: true, `{"value": -1}`: false,
	} {
		p := energy.PricesOf(&energy.PublishedPrices{PerKwh: ptr(0.5), Fees: []json.RawMessage{json.RawMessage(raw)}})
		if p.FeesUnread != unread {
			t.Errorf("%s: unread %v", raw, p.FeesUnread)
		}
	}
	if p := energy.PricesOf(&energy.PublishedPrices{PerKwh: ptr(0.5), Fees: []json.RawMessage{json.RawMessage(`[]`), json.RawMessage(`{"value": 0}`)}}); !p.FeesUnread {
		t.Error("a fee of zero after an unread one hides it")
	}
}

// A site stands with the lowest compared price of its points.
func TestASitesBestPriceIsItsLowestCompared(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	a, b, c, d := priced(energy.CurrentDC, 50, 0.6), priced(energy.CurrentDC, 50, 0.5), priced(energy.CurrentDC, 50, 0.4), priced(energy.CurrentDC, 50, 0.5)
	a.ID, b.ID, c.ID, d.ID = "a", "b", "c", "d"
	b.Prices.PerKwh.TaxIncluded = ptr(false)
	c.Prices.UpdatedAt = nil
	b.Prices.PerKwh.Value = 0.42
	s := energy.Site{Points: []energy.ChargePoint{a, b, c, d}}
	s.RankPrices(compare, rankNow)
	if s.Best == nil || s.Best.PointID != "b" || s.Best.PerKwh != 0.4998 || !s.Best.VATAdded || s.Best.Published.Value != 0.42 || s.Best.Class != energy.ClassDC {
		t.Fatalf("best %+v", s.Best)
	}
	if r := s.Points[2].Ranking; r == nil || r.Reason != energy.PriceDateNotStated {
		t.Errorf("undated %+v", r)
	}
	// Of two points of one price the first is named.
	s = energy.Site{Points: []energy.ChargePoint{a, d, b}}
	b.Prices.PerKwh.Value, b.Prices.PerKwh.TaxIncluded = 0.5, ptr(true)
	if s.RankPrices(compare, rankNow); s.Best.PointID != "d" {
		t.Errorf("of one price %+v", s.Best)
	}
	none := energy.Site{Points: []energy.ChargePoint{{ID: "x"}}}
	none.RankPrices(compare, rankNow)
	if none.Best != nil || none.Points[0].Ranking == nil {
		t.Errorf("no price %+v", none)
	}
}

func TestKeepClassDropsTheOtherPoints(t *testing.T) {
	s := energy.Site{Points: []energy.ChargePoint{priced(energy.CurrentAC, 11, 1), priced(energy.CurrentDC, 300, 1)}}
	s.KeepClass("")
	if len(s.Points) != 2 {
		t.Fatalf("kept %d of any class", len(s.Points))
	}
	s.KeepClass(energy.ClassFrom150)
	if len(s.Points) != 1 || *s.Points[0].MaxPowerKw != 300 {
		t.Fatalf("kept %+v", s.Points)
	}
}

// Within a block a site with no free point yields to the others of its price
// tier, never to one of a lower tier, and never leaves its block.
func TestSitesWithNoFreePointYieldWithinTheirBlock(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	site := func(id string, compared bool, state energy.State) energy.Site {
		s := energy.Site{ID: id, Points: []energy.ChargePoint{{Availability: &energy.Availability{Family: "f", State: state, ObservedAt: rankNow}}}}
		if compared {
			s.Best = &energy.BestPrice{}
		}
		return s
	}
	sites := []energy.Site{
		site("taken", true, energy.StateOccupied), site("free", true, energy.StateAvailable), site("shown", false, energy.StateAvailable),
		site("taken2", true, energy.StateOutOfOrder), site("free2", true, energy.StateAvailable), site("shown-taken", false, energy.StateOccupied),
	}
	sites[5], sites[4] = sites[4], sites[5]
	energy.FreeFirst(sites, 3, rankNow, func(string) time.Duration { return time.Hour })
	var got []string
	for _, s := range sites {
		got = append(got, s.ID)
	}
	if want := []string{"free", "taken", "shown", "free2", "taken2", "shown-taken"}; !slices.Equal(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
}

// A price that changed since the order was made moves its site within the block.
func TestAChangedPriceMovesItsSite(t *testing.T) {
	site := func(id string, price float64) energy.Site {
		return energy.Site{ID: id, Best: &energy.BestPrice{Ranking: energy.Ranking{PerKwh: price}}}
	}
	sites := []energy.Site{site("a", 0.6), site("b", 0.5), site("c", 0.5), {ID: "d"}, {ID: "e"}}
	energy.FreeFirst(sites, 5, rankNow, func(string) time.Duration { return time.Hour })
	if sites[0].ID != "b" || sites[1].ID != "c" || sites[2].ID != "a" || sites[3].ID != "d" || sites[4].ID != "e" {
		t.Fatalf("order %+v", sites)
	}
}
