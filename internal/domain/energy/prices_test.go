package energy

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// feesOf reads fees as the store hands them.
func feesOf(t *testing.T, fees string) []TimeFee {
	t.Helper()
	var p PublishedPrices
	if err := json.Unmarshal([]byte(`{"perKwh": 0.52, "currency": "EUR", "fees": [`+fees+`]}`), &p); err != nil {
		t.Fatal(err)
	}
	return PricesOf(&p).Fees
}

// Every kind of fee the operators publish is told whole: its cap, its minutes,
// what they count from only where the operator says it, its hours and its own
// sentence; never a fee of the whole day whose hours were not read.
func TestAFeeByTimeIsToldAsItsOperatorDoes(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	bare := func(value float64) TimeFee {
		return TimeFee{PerMinute: Amount{Value: value, Currency: "EUR"}, CountsFrom: FeeFromNotStated}
	}
	with := func(value float64, set func(*TimeFee)) []TimeFee {
		f := bare(value)
		set(&f)
		return []TimeFee{f}
	}
	when := func(s string) *time.Time { v, _ := time.Parse(time.RFC3339, s); v = v.UTC(); return &v }
	const de = "Blockiergebühr 0,1€/min (max 12€). Gilt erst nach Ende des Ladevorgangs: ab 240min nach Ladeende, nicht ab Ladebeginn."
	const en = "Blocking fee 0.10€/min (max 12.00€). Applies only after charging has ended: from 240min after end of charging, not from start of charging."
	said := func(text string) string {
		return `{"value": 0.1, "additionalInformation": {"values": [{"lang": "de", "value": "` + text + `"}]}}`
	}
	for name, c := range map[string]struct {
		fees string
		want []TimeFee
	}{
		"after charging, with a cap, in two languages": {
			`{"value": 0.10000000149, "priceCap": 12, "taxIncluded": true, "taxRate": 19, "priceType": {"value": "pricePerMinute"}, "timeBasedApplicability": {"fromMinute": 240},
			  "overallPeriod": {"overallStartTime": "2026-12-24T19:48:11+01:00"}, "additionalInformation": {"values": [{"lang": "de", "value": "` + de + `"}, {"lang": "EN", "value": "` + en + `"}]}}`,
			with(0.1, func(f *TimeFee) {
				f.PerMinute.TaxIncluded, f.PerMinute.TaxRate, f.Cap, f.FromMin = bp(true), fp(19), fp(12), ip(240)
				f.CountsFrom, f.ValidFrom, f.Texts = FeeFromChargeEnd, when("2026-12-24T18:48:11Z"), []FeeText{{"de", de}, {"en", en}}
			})},
		"from minute 240, of what is not said": {said("Blockiergebühr ab Minute 240"), with(0.1, func(f *TimeFee) { f.Texts = []FeeText{{"de", "Blockiergebühr ab Minute 240"}} })},
		"the first minutes are free":           {said("5.39 EUR/h, die ersten 240 Minuten kostenlos"), with(0.1, func(f *TimeFee) { f.Texts = []FeeText{{"de", "5.39 EUR/h, die ersten 240 Minuten kostenlos"}} })},
		"from the start of charging":           {said("Ab Ladebeginn"), with(0.1, func(f *TimeFee) { f.CountsFrom, f.Texts = FeeFromChargeStart, []FeeText{{"de", "Ab Ladebeginn"}} })},
		"both":                                 {said("ab Ladebeginn und nach Ladeende"), with(0.1, func(f *TimeFee) { f.Texts = []FeeText{{"de", "ab Ladebeginn und nach Ladeende"}} })},
		"whom to call":                         {said("Fragen: Tel. 0381 1234567"), with(0.1, func(*TimeFee) {})},
		"minutes from and to, tax without a rate": {`{"value": 0.05, "taxIncluded": false, "taxRate": 0.19, "timeBasedApplicability": {"fromMinute": 60, "toMinute": 210}}`,
			with(0.05, func(f *TimeFee) {
				f.PerMinute.TaxIncluded, f.PerMinute.TaxRate, f.FromMin, f.ToMin = bp(false), fp(19), ip(60), ip(210)
			})},
		"by day, in local time": {`{"value": 0.1, "overallPeriod": {"validPeriod": [{"recurringTimePeriodOfDay": [{"startTimeOfPeriod": "09:00:00+01:00", "endTimeOfPeriod": "22:00:00+01:00"}]}]}}`,
			with(0.1, func(f *TimeFee) { f.Hours = []FeeHours{{"09:00", "22:00", nil, FeeLocal}} })},
		"by day, marked UTC, on weekdays, until a day": {`{"value": 0.1, "overallPeriod": {"overallEndTime": "2050-12-31T23:00:00+00:00", "validPeriod": [{"recurringTimePeriodOfDay": [{"startTimeOfPeriod": "06:00:00Z", "endTimeOfPeriod": "23:59:00Z"}],
			"recurringDayWeekMonthPeriod": [{"comDayWeekMonth": {"applicableDay": [{"value": "Monday"}, {"value": "tuesday"}]}}]}]}}`,
			with(0.1, func(f *TimeFee) {
				f.ValidTo, f.Hours = when("2050-12-31T23:00:00Z"), []FeeHours{{"06:00", "23:59", []string{"monday", "tuesday"}, FeeUTC}}
			})},
		"on Sundays": {`{"value": 0.1, "overallPeriod": {"validPeriod": [{"recurringDayWeekMonthPeriod": [{"comDayWeekMonth": {"applicableDay": [{"value": "sunday"}]}}]}]}}`,
			with(0.1, func(f *TimeFee) { f.Hours = []FeeHours{{"00:00", "24:00", []string{"sunday"}, FeeLocal}} })},
		"the whole day": {`{"value": 0.1, "overallPeriod": {"validPeriod": [{"recurringTimePeriodOfDay": [{"startTimeOfPeriod": "00:00:00+01:00", "endTimeOfPeriod": "23:59:59+01:00"}]}]}}`, []TimeFee{bare(0.1)}},
		"hours no one can read, a fee of zero, another kind, no value, no fee": {`{"value": 0.1, "overallPeriod": {"validPeriod": [{"recurringTimePeriodOfDay": [{"startTimeOfPeriod": "morgens", "endTimeOfPeriod": "22:00:00"}]}]}},
			{"value": 0}, {"value": 2, "priceType": {"value": "flatRate"}}, {}, "x"`, nil},
	} {
		if got := feesOf(t, c.fees); !reflect.DeepEqual(got, c.want) {
			a, _ := json.Marshal(got)
			b, _ := json.Marshal(c.want)
			t.Errorf("%s:\n%s, want\n%s", name, a, b)
		}
	}
	f := feesOf(t, `{"value": 0.1, "additionalInformation": {"values": [{"lang": "de", "value": "Gebühr"}]}}`)[0]
	if f.German() == nil || *f.German() != "Gebühr" || f.In("en") != nil {
		t.Errorf("by language: %+v", f)
	}
}

// What is not published is none, never 0; a published 0 is one.
func TestAPriceNotPublishedIsNone(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	for _, p := range []*PublishedPrices{nil, {Currency: sp("EUR"), TaxRate: fp(19)}} {
		if got := PricesOf(p); got != nil {
			t.Errorf("%+v: %+v", p, got)
		}
	}
	got := PricesOf(&PublishedPrices{PerSession: fp(1.99), PerKwh: fp(0), Currency: sp("CHF"), TaxRate: fp(0)})
	if want := (&Prices{PerSession: &Amount{Value: 1.99, Currency: "CHF", TaxRate: fp(0)}, PerKwh: &Amount{Currency: "CHF", TaxRate: fp(0)}}); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
}

// The prices of a place are those of one point, never one's price beside
// another's fee.
func TestAPlacesPricesAreOfOnePoint(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	point := func(kwh, session *float64, fees ...TimeFee) PlacePoint {
		p := PlacePoint{PricePerKwh: kwh, PriceTaxIncluded: bp(true), FurtherFee: len(fees) > 0 || session != nil && *session > 0}
		p.Prices = PricesOf(&PublishedPrices{PerKwh: kwh, PerSession: session, TaxIncluded: bp(true)})
		if p.Prices == nil && len(fees) > 0 {
			p.Prices = &Prices{}
		}
		if p.Prices != nil {
			p.Prices.Fees = fees
		}
		return p
	}
	now, later := judgeNow, judgeNow.Add(time.Hour)
	fee, again, dearer := TimeFee{PerMinute: Amount{Value: 0.1}, ValidFrom: &now}, TimeFee{PerMinute: Amount{Value: 0.1}, ValidFrom: &later}, TimeFee{PerMinute: Amount{Value: 0.2}}
	for name, c := range map[string]struct {
		points       []PlacePoint
		want         int
		differ, fees bool
	}{
		"none publishes any":             {[]PlacePoint{point(nil, nil)}, -1, false, false},
		"the cheapest, and its own fee":  {[]PlacePoint{point(nil, nil), point(fp(0.62), nil, fee), point(fp(0.52), nil, dearer)}, 2, true, true},
		"one price, one fee stated anew": {[]PlacePoint{point(fp(0.62), nil, fee), point(fp(0.62), nil, again)}, 0, false, false},
		"one price, one with a fee":      {[]PlacePoint{point(fp(0.62), nil), point(fp(0.62), fp(1.99)), point(fp(0.62), nil, fee)}, 1, false, true},
		"no price per kWh":               {[]PlacePoint{point(nil, nil, fee), point(nil, nil, dearer)}, 0, false, true},
	} {
		p := Place{Members: []Judged{{Record: PlaceRecord{Points: c.points[:1]}}, {Record: PlaceRecord{Points: c.points[1:]}}}}
		got, differ, fees := p.PlacePrices()
		var want *Prices
		if c.want >= 0 {
			want = c.points[c.want].Prices
		}
		if got != want || differ != c.differ || fees != c.fees {
			t.Errorf("%s: %+v, price differs %v, fees differ %v", name, got, differ, fees)
		}
	}
}

// What an amount says of its tax is what its source says, however it writes the
// rate: an amount is gross only when its tax is included or can be added, net
// only when the source says that the tax is not in it, and else not stated.
func TestTheTaxOfAPriceIsWhatItsSourceSays(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	const kwh = 0.5
	// Every way a rate is written, with the percent it stands for; 0 for one
	// that says nothing.
	rates := map[string]struct {
		rate    *float64
		percent float64
	}{
		"absent": {nil, 0}, "zero": {fp(0), 0}, "negative": {fp(-19), 0}, "not a number": {fp(math.NaN()), 0},
		"percent": {fp(19), 19}, "reduced, percent": {fp(7), 7}, "fraction": {fp(0.19), 19}, "reduced, fraction": {fp(0.07), 7},
		"a fraction from a binary number": {fp(0.18999999761581421), 19}, "least": {fp(2), 2}, "most": {fp(30), 30},
		"a factor": {fp(1.19), 0}, "below the least": {fp(1.99), 0}, "above the most": {fp(30.01), 0}, "per mille": {fp(190), 0},
	}
	for name, r := range rates {
		for said, included := range map[string]*bool{"included": bp(true), "excluded": bp(false), "not said": nil} {
			want := Price{Eur: kwh, Basis: PriceNotStated}
			switch {
			case said == "included":
				want.Basis = PriceGross // whatever rate stands beside it
			case said == "excluded" && r.percent > 0:
				want = Price{Eur: kwh * (1 + r.percent/100), Basis: PriceGross}
			case said == "excluded":
				want.Basis = PriceNet
			}
			got := grossPrice(PlacePoint{PricePerKwh: fp(kwh), PriceTaxIncluded: included, PriceTaxRate: r.rate})
			if got.Basis != want.Basis || math.Abs(got.Eur-want.Eur) > 1e-6 {
				t.Errorf("tax %s, rate %s: %+v, want %+v", said, name, *got, want)
			}
		}
	}
}

// The lowest price is one that can be compared: a gross price stands before a
// net one that looks lower, and both before one whose tax is not stated.
func TestPricesOfTwoKindsAreNotCompared(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	order := []Price{{0.59, PriceGross}, {0.79, PriceGross}, {0.4, PriceNet}, {0.5, PriceNet}, {0.1, PriceNotStated}, {0.2, PriceNotStated}}
	for i, a := range order {
		if !a.Cheaper(nil) {
			t.Errorf("%+v is not taken when there is no other", a)
		}
		for k := range order {
			if got := a.Cheaper(&order[k]); got != (i < k) {
				t.Errorf("%+v before %+v: %v", a, order[k], got)
			}
		}
	}
	net := PlacePoint{PricePerKwh: fp(0.55), PriceTaxIncluded: bp(false), Prices: PricesOf(&PublishedPrices{PerKwh: fp(0.55), TaxIncluded: bp(false)})}
	gross := PlacePoint{PricePerKwh: fp(0.59), PriceTaxIncluded: bp(true), Prices: PricesOf(&PublishedPrices{PerKwh: fp(0.59), TaxIncluded: bp(true)})}
	for _, pts := range [][]PlacePoint{{net, gross}, {gross, net}} {
		p := Place{Members: []Judged{{Record: PlaceRecord{Points: pts}}}}
		if got, differ, _ := p.PlacePrices(); got != gross.Prices || !differ {
			t.Errorf("the place's prices: %+v, differ %v", got, differ)
		}
		if j := Judge([]PlaceRecord{{Points: pts}}, SourceRegister{}, nil, judgeNow, German)[0]; *j.Price != (Price{0.59, PriceGross}) {
			t.Errorf("the record's price: %+v", *j.Price)
		}
	}
}
