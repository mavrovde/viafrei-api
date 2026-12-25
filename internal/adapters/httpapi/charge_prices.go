package httpapi

import (
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

// ChargeAmount is one published price of a charge point.
type ChargeAmount struct {
	Amount   float64  `json:"amount" example:"0.1" doc:"As published, never converted, up to six decimals."`
	Currency string   `json:"currency" example:"EUR" doc:"ISO 4217."`
	Tax      string   `json:"tax" enum:"included,excluded,not_stated" doc:"Whether the operator says that the amount includes VAT."`
	TaxRate  *float64 `json:"taxRate" nullable:"true" example:"19" doc:"The published VAT rate in percent."`
}

// ChargePrices are the published prices of one charge point. A price that is
// null is not published, which does not say that nothing is due.
type ChargePrices struct {
	PerKwh     *ChargeAmount   `json:"perKwh" doc:"Per kWh charged."`
	PerMinute  *ChargeAmount   `json:"perMinute" doc:"Per minute, from the first."`
	PerSession *ChargeAmount   `json:"perSession" doc:"Once a charging session (a start fee)."`
	TimeFees   []ChargeTimeFee `json:"timeFees" nullable:"false" doc:"Fees above zero for the time the point is taken, such as a blocking or a parking fee. Empty: none is published, which does not say that there is none."`
	UpdatedAt  *time.Time      `json:"updatedAt" nullable:"true" format:"date-time" doc:"When the operator last changed the prices, as it states (UTC); null when it does not."`
}

// ChargeTimeFee is a fee for the time a charge point is taken.
type ChargeTimeFee struct {
	PerMinute       ChargeAmount        `json:"perMinute"`
	CapAmount       *float64            `json:"capAmount" nullable:"true" example:"12" doc:"The most the fee can come to, in the currency and with the tax of perMinute; null when no such limit is published."`
	FromMinute      *int                `json:"fromMinute" nullable:"true" example:"240" doc:"The minute the fee starts at; what it is counted from is countsFrom."`
	ToMinute        *int                `json:"toMinute" nullable:"true" doc:"The minute the fee ends at."`
	CountsFrom      string              `json:"countsFrom" enum:"end_of_charging,start_of_charging,not_stated" doc:"What the minutes count from, only as the operator's own sentence says it. not_stated: it does not say; never take it for the start of charging."`
	Hours           []ChargeFeeHours    `json:"hours" nullable:"false" doc:"The times of day it applies in; empty: all day, every day."`
	ValidFrom       *time.Time          `json:"validFrom" nullable:"true" format:"date-time"`
	ValidUntil      *time.Time          `json:"validUntil" nullable:"true" format:"date-time"`
	Texts           []ChargeFeeText     `json:"texts" nullable:"false" doc:"The operator's own sentence about the fee, verbatim, in each language it writes."`
	TextTranslation *MessageTranslation `json:"textTranslation,omitempty" doc:"The German sentence in the language asked (lang), as descriptionTranslation: done, pending or none; absent when lang is German or not asked, the operator writes that language itself, or the source may not be translated."`
}

// ChargeFeeHours are times of day a fee applies in.
type ChargeFeeHours struct {
	From string   `json:"from" example:"09:00"`
	To   string   `json:"to" example:"22:00" doc:"At or before from: on the next day."`
	Days []string `json:"days" nullable:"false" enum:"monday,tuesday,wednesday,thursday,friday,saturday,sunday" doc:"The days of the week; empty: every day. Open enumeration."`
	Zone string   `json:"zone" enum:"local,utc" doc:"The clock from and to are written in: Berlin time, or UTC where the operator marks them so; they are never converted."`
}

// ChargeFeeText is an operator's sentence in one language.
type ChargeFeeText struct {
	Language string `json:"language" example:"de"`
	Text     string `json:"text"`
}

func chargePrices(p *energy.Prices) *ChargePrices {
	if p == nil {
		return nil
	}
	amount := func(a *energy.Amount) *ChargeAmount {
		if a == nil {
			return nil
		}
		v := chargeAmount(*a)
		return &v
	}
	out := &ChargePrices{PerKwh: amount(p.PerKwh), PerMinute: amount(p.PerMinute), PerSession: amount(p.PerSession), TimeFees: []ChargeTimeFee{}, UpdatedAt: utc(p.UpdatedAt)}
	for _, f := range p.Fees {
		fee := ChargeTimeFee{PerMinute: chargeAmount(f.PerMinute), CapAmount: f.Cap, FromMinute: f.FromMin, ToMinute: f.ToMin, CountsFrom: string(f.CountsFrom),
			Hours: []ChargeFeeHours{}, ValidFrom: utc(f.ValidFrom), ValidUntil: utc(f.ValidTo), Texts: []ChargeFeeText{}, TextTranslation: messageTranslation(f.Translation)}
		for _, h := range f.Hours {
			fee.Hours = append(fee.Hours, ChargeFeeHours{From: h.From, To: h.To, Days: append([]string{}, h.Days...), Zone: string(h.Zone)})
		}
		for _, t := range f.Texts {
			fee.Texts = append(fee.Texts, ChargeFeeText{Language: t.Lang, Text: t.Text})
		}
		out.TimeFees = append(out.TimeFees, fee)
	}
	return out
}

func chargeAmount(a energy.Amount) ChargeAmount {
	tax := "not_stated"
	if a.TaxIncluded != nil {
		if tax = "excluded"; *a.TaxIncluded {
			tax = "included"
		}
	}
	return ChargeAmount{Amount: a.Value, Currency: a.Currency, Tax: tax, TaxRate: a.TaxRate}
}
