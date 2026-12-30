package httpapi

import (
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// TownOrPosition is where a question is asked: around a position, or in a whole
// town.
type TownOrPosition struct {
	At    string `query:"at" pattern:"^-?[0-9]{1,3}(\\.[0-9]+)?,-?[0-9]{1,3}(\\.[0-9]+)?$" example:"52.52,13.405" doc:"The position: lat,lon in decimal degrees (WGS 84). Give at or ags, not both."`
	AGS   string `query:"ags" pattern:"^[0-9]{8}$" doc:"A whole town in place of a circle: a Gemeinde by its official key (AGS). An object belongs to the town its published address names, among the Gemeinden within 20 km of it: the one of that very name first, else the nearest whose name begins the same way. One whose address names no town that can be confirmed is in no town (leavesOut says when there are any near)."`
	point geo.Point
}

// Resolve reads the position, and refuses both or neither.
func (a *TownOrPosition) Resolve(ctx huma.Context) []error {
	switch {
	case a.AGS != "" && a.At != "":
		return []error{&huma.ErrorDetail{Location: "query.ags", Message: "give either at or ags, not both", Value: a.AGS}}
	case a.AGS != "" && ctx.Query("radius_m") != "":
		return []error{&huma.ErrorDetail{Location: "query.radius_m", Message: "a town (ags) has no radius"}}
	case a.AGS != "":
		return nil
	case a.At == "":
		return []error{&huma.ErrorDetail{Location: "query.at", Message: "give a position (at) or a town (ags)"}}
	}
	at := AtPosition{At: a.At}
	errs := at.Resolve(ctx)
	a.point = at.point
	return errs
}

// EnergyTown is the town an answer is about.
type EnergyTown struct {
	AGS      string   `json:"ags" example:"05315000" doc:"Its official key."`
	Name     string   `json:"name" example:"Köln"`
	Location Position `json:"location" doc:"The point the gazetteer places it at; the distances of the items are from it."`
}

// noTownConfirmed is why a town's count leaves an object out.
const noTownConfirmed = "no_town_confirmed"

// leavesOut names what the count of the town t leaves out; never nil.
func leavesOut(t *features.EnergyTown) []string {
	if t != nil && t.Unplaced {
		return []string{noTownConfirmed}
	}
	return []string{}
}

func energyTown(t *features.EnergyTown) *EnergyTown {
	if t == nil {
		return nil
	}
	return &EnergyTown{AGS: t.AGS, Name: t.Name, Location: position(t.At)}
}

// ChargingArea is meta.area of listChargingOptions.
type ChargingArea struct {
	Town           *EnergyTown          `json:"town,omitempty" doc:"With ags: the town."`
	Matched        int                  `json:"matched" doc:"The charging sites the filters keep, over every page."`
	Sites          int                  `json:"sites" doc:"The charging sites in the town or circle whatever the filters, the records of one source at one position counted once. Those we know of: never say that there are no others."`
	Points         int                  `json:"points" doc:"Their charge points."`
	MaxPowerKw     *float64             `json:"maxPowerKw" nullable:"true" doc:"The highest power of any of them, in kW; null when none is published."`
	OpenAllDay     int                  `json:"openAroundTheClock" doc:"The sites with a point whose source states that it is open around the clock; the others are closed at times or do not say."`
	SourceFamilies []string             `json:"sourceFamilies" doc:"The sources of these figures, credited in meta.attribution: a card that shows the figures alone credits these alone."`
	LeavesOut      []string             `json:"leavesOut" enum:"no_town_confirmed" doc:"With ags, why sites near the town are not in these figures, so that nobody takes them for all of the town's: no_town_confirmed (within 20 km of it there are sites whose published address names no town that can be confirmed; they are in no town's figures). Empty: none is left out. Open enumeration."`
	Prices         []ChargingClassPrice `json:"prices,omitempty" doc:"What the points publish as a price per kWh, one entry a power class; of every point there, whatever the filters. Absent for a key of commercial use."`
	Comparison     ChargingComparison   `json:"comparison" doc:"What prices are compared by; name it wherever a site is called the cheapest."`
}

// ChargingClassPrice are the prices of one power class in an area.
type ChargingClassPrice struct {
	PowerClass string               `json:"powerClass" enum:"ac,dc_below_150,from_150" doc:"As the parameter power_class. Points whose source does not state enough to tell are in none."`
	Points     int                  `json:"points" doc:"The points of the class."`
	Priced     int                  `json:"priced" doc:"Those that publish a price per kWh; the others may be cheaper."`
	Ranked     int                  `json:"ranked" doc:"Those whose price is compared (chargePoints[].ranking)."`
	Lowest     *ChargingLowestPrice `json:"lowest" doc:"The lowest price compared; null when none is."`
}

// ChargingLowestPrice is the lowest compared price of a class.
type ChargingLowestPrice struct {
	PerKwh       float64   `json:"perKwh" example:"0.49" doc:"EUR per kWh as compared: VAT and a fee per charge in it (meta.area.comparison)."`
	VATAddedByUs bool      `json:"vatAddedByUs" doc:"Its source states the price without VAT, and we added it: say so beside it."`
	UpdatedAt    time.Time `json:"updatedAt" format:"date-time" doc:"The date its source gives the price (UTC)."`
	SourceFamily string    `json:"sourceFamily"`
}

// ChargingComparison is what charging prices are compared by.
type ChargingComparison struct {
	Kwh        float64 `json:"kwh" example:"30" doc:"One charge of so many kWh: a fee per charge is spread over it, and a price that has a fee by time which can fall due while it runs is not compared."`
	VATPercent float64 `json:"vatPercent" example:"19" doc:"The VAT added to a price that is stated without it and names no rate."`
	MaxAgeDays int     `json:"maxAgeDays" example:"90" doc:"An older price is shown and not compared."`
	AdHoc      bool    `json:"adHoc" doc:"Always true: the prices are those of charging without a contract; others apply with one."`
}

func chargingArea(a *features.ChargingArea) *ChargingArea {
	if a == nil {
		return nil
	}
	out := &ChargingArea{Town: energyTown(a.Town), Matched: a.Found, Sites: a.Sites, Points: a.Points, MaxPowerKw: a.MaxPowerKw, OpenAllDay: a.OpenAllDay,
		SourceFamilies: append([]string{}, a.Families...), LeavesOut: leavesOut(a.Town),
		Comparison: ChargingComparison{Kwh: a.Compared.Kwh, VATPercent: a.Compared.VATPercent, MaxAgeDays: int(a.Compared.MaxAge.Hours() / 24), AdHoc: true}}
	for _, p := range a.Prices {
		v := ChargingClassPrice{PowerClass: string(p.Class), Points: p.Points, Priced: p.Priced, Ranked: p.Ranked}
		if l := p.Lowest; l != nil {
			v.Lowest = &ChargingLowestPrice{PerKwh: l.PerKwh, VATAddedByUs: l.VATAdded, UpdatedAt: l.PricedAt.UTC(), SourceFamily: l.Family}
		}
		out.Prices = append(out.Prices, v)
	}
	return out
}

// PointRanking is a charge point's price as an order by price compares it.
type PointRanking struct {
	PowerClass   *string  `json:"powerClass" nullable:"true" enum:"ac,dc_below_150,from_150" doc:"The class its price is compared in; null when its source does not state enough to tell."`
	Ranked       bool     `json:"ranked" doc:"Whether its price is compared. false: show the price, and never call it cheap or cheapest."`
	Reason       *string  `json:"reason" nullable:"true" enum:"no_price_per_kwh,price_not_plausible,class_not_stated,other_currency,tax_not_stated,price_date_not_stated,price_old,fee_by_time,fee_not_readable,zero_not_confirmed" doc:"Why it is not compared: no price per kWh is published; a price is below zero or dated after now; its power class cannot be told; it is not in EUR; its source does not say whether VAT is included; the price has no date, or one older than the limit; a price per minute or a fee by time can fall due while the compared charge runs; a further fee could not be read; or it is zero per kWh beside another price, and nothing confirms it to be free of charge. null when compared. Open enumeration."`
	PerKwh       *float64 `json:"perKwh" nullable:"true" example:"0.59" doc:"EUR per kWh as compared: VAT and a fee per charge in it (meta.area.comparison); null when not compared."`
	VATAddedByUs bool     `json:"vatAddedByUs" doc:"The source states the price without VAT, and we added it: say so beside the price, with the published one (prices.perKwh)."`
}

func pointRanking(r *energy.Ranking) *PointRanking {
	if r == nil {
		return nil
	}
	out := &PointRanking{Ranked: r.Ranked(), VATAddedByUs: r.VATAdded}
	if r.Class != "" {
		c := string(r.Class)
		out.PowerClass = &c
	}
	if r.Ranked() {
		out.PerKwh = &r.PerKwh
	} else {
		why := string(r.Reason)
		out.Reason = &why
	}
	return out
}

// ChargingBestPrice is the price a site stands in an order by price with.
type ChargingBestPrice struct {
	PointID      string       `json:"chargePointId" doc:"The point of the site it is the price of."`
	PowerClass   string       `json:"powerClass" enum:"ac,dc_below_150,from_150"`
	PerKwh       float64      `json:"perKwh" example:"0.59" doc:"EUR per kWh as compared: VAT and a fee per charge in it (meta.area.comparison)."`
	Published    ChargeAmount `json:"published" doc:"The price per kWh as its source states it."`
	VATAddedByUs bool         `json:"vatAddedByUs" doc:"The source states the price without VAT, and we added it: say so beside it, with the published one."`
	UpdatedAt    time.Time    `json:"updatedAt" format:"date-time" doc:"The date its source gives the price (UTC); show it."`
}

func bestPrice(b *energy.BestPrice) *ChargingBestPrice {
	if b == nil {
		return nil
	}
	return &ChargingBestPrice{PointID: b.PointID, PowerClass: string(b.Class), PerKwh: b.PerKwh, Published: chargeAmount(b.Published), VATAddedByUs: b.VATAdded, UpdatedAt: b.PricedAt.UTC()}
}

// chargingPage is the page of an answer: by cursor when it is one of the index.
func chargingPage(a features.Answer[energy.Site], q energy.Query) ChargingPage {
	out := ChargingPage{Page: Page{Limit: q.Limit, HasMore: a.HasMore}, Total: a.InRadiusAll}
	if a.Area != nil && a.HasMore && !q.Filter.OnlyAvailable {
		next := strconv.Itoa(q.Offset + q.Limit)
		out.NextCursor = &next
	}
	return out
}

// FuelTown is meta.town of listFuelOptions.
type FuelTown struct {
	EnergyTown
	Stations       int      `json:"stations" doc:"The filling stations we know of in the town, priced or not, whatever the filters: say \"N stations we know in X\", never that there are no others. This number may be shown to anyone; prices only as the source's terms allow."`
	SourceFamilies []string `json:"sourceFamilies" doc:"The sources of this number, credited in meta.attribution."`
	LeavesOut      []string `json:"leavesOut" enum:"no_town_confirmed" doc:"Why stations near the town are not in the number: no_town_confirmed (within 20 km of it there are stations whose published address names no town that can be confirmed; they are in no town's number). Empty: none is left out. Open enumeration."`
}

func fuelTown(t *features.FuelTownAnswer) *FuelTown {
	if t == nil {
		return nil
	}
	return &FuelTown{EnergyTown: *energyTown(&t.EnergyTown), Stations: t.Stations, SourceFamilies: append([]string{}, t.Families...), LeavesOut: leavesOut(&t.EnergyTown)}
}
