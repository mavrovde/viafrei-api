package httpapi

import (
	"context"
	"math"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

// MotorwayChargingInput is the input of listMotorwayCharging: the motorway,
// the motorway page's charging filter and the page of the list.
type MotorwayChargingInput struct {
	MotorwayCardInput
	Operator      string   `query:"operator" minLength:"1" maxLength:"80" doc:"Only sites of this operator brand, as listChargingOptions operator takes it: spellings of one brand match together (its brand key). - asks for the sites whose source names no operator. A brand no site along the motorway has is not applied (the list is not filtered by operator), as the platform's motorway page drops a value its corridor does not offer. Default: every site."`
	PowerBands    []string `query:"power_bands" enum:"ac,mid,fast,hpc" doc:"Only sites with a point in one of these power bands, comma-separated: ac (up to 22.2 kW), mid (above 22.2 and under 50 kW), fast (50 to under 150 kW), hpc (150 kW and more); a point with no stated power is in none. A band no site along the motorway has is not applied. Default: every site."`
	Connector     []string `query:"connector" enum:"ccs2,type2,chademo,mcs" doc:"Only sites with a point of one of these plugs, comma-separated, as listChargingOptions connector names them; with power_bands or conditions, on the same point. A plug no site along the motorway has is not applied. Default: every site."`
	OnlyAvailable bool     `query:"only_available" doc:"Only sites with one of the points the other filters keep reported available now, as listChargingOptions only_available judges it. When no site along the motorway carries a live status, every site is listed, as the platform's motorway page lists them. Default false."`
	Conditions    []string `query:"conditions" enum:"open247,card,free,public" doc:"Only sites with one point that meets every listed term, as listChargingOptions conditions: open247, card, free, public; with power_bands or connector, on the same point. A term no site along the motorway meets is not applied. Default: every site."`
	operatorKey   string
}

// Resolve reads the road, refuses an operator that names no brand and
// keeps its key.
func (in *MotorwayChargingInput) Resolve(ctx huma.Context) []error {
	in.MotorwayRoadInput.Resolve(ctx)
	if u := ctx.URL(); in.Operator == "" && !u.Query().Has("operator") {
		return nil
	}
	if in.Operator == energy.NoOperatorKey {
		in.operatorKey = energy.NoOperatorKey
		return nil
	}
	k, ok := energy.OperatorKey(in.Operator)
	if !ok {
		return []error{&huma.ErrorDetail{Location: "query.operator", Message: "names no operator, only legal-form or generic words: name the brand", Value: in.Operator}}
	}
	in.operatorKey = k
	return nil
}

// filter is the motorway page's charging filter the input asks.
func (in *MotorwayChargingInput) filter() energy.HeldFilter {
	f := energy.HeldFilter{Bands: in.PowerBands, Plugs: in.Connector, Terms: in.Conditions, FreeNow: in.OnlyAvailable}
	if in.operatorKey != "" {
		f.Operators = []string{in.operatorKey}
	}
	return f
}

// MotorwayChargingSite is a charging site along a motorway.
type MotorwayChargingSite struct {
	SiteID          string               `json:"siteId" doc:"The platform's key of the site within its source family."`
	Name            *string              `json:"name" nullable:"true"`
	Operator        *string              `json:"operator" nullable:"true"`
	Address         *ChargingAddress     `json:"address"`
	Location        Position             `json:"location"`
	DistanceM       int                  `json:"distanceM" doc:"Distance from the nearest point of the motorway's line that found it, in metres."`
	Points          *int                 `json:"points" nullable:"true" doc:"Its charge points; null when none is published."`
	MaxPowerKw      *float64             `json:"maxPowerKw" nullable:"true" doc:"The highest power of its points in kW; null when none is published."`
	Plugs           []string             `json:"plugs" enum:"ccs2,type2,chademo,mcs" doc:"The plugs its points publish, as the connector filter names them, in that order; a plug spelled otherwise is not named. Empty when none is."`
	Status          *ChargingPlaceStatus `json:"status" doc:"null: no point has a status (unknown, never 0)."`
	SourceEnded     bool                 `json:"sourceEnded" doc:"Its source was ended by its publisher and answers until its window ends; its points carry no status."`
	LastPublishedAt *time.Time           `json:"lastPublishedAt" nullable:"true" format:"date-time" doc:"With sourceEnded: when its source last published (UTC); null otherwise or when unknown."`
	SourceFamily    string               `json:"sourceFamily" doc:"The source family of the site; its attribution is in meta.attribution."`
	AlsoFamilies    []string             `json:"alsoFamilies" doc:"The other families the site credits: the master sources whose copy of one of its points its own stands for, and the status sources whose reports decided a state; their attribution is in meta.attribution."`
	Slug            *string              `json:"slug" nullable:"true" doc:"The slug of the site's charging page, the page of its place, as listChargingOptions states it: getChargingSite takes it as chargingId. null when none is assigned, and for a site whose source ended."`
	Junction        *MotorwayJunction    `json:"junction" doc:"The junction nearest the site within 15 km, where the platform's page places it; null when none is, or the key may not read the junctions' register."`
}

// MotorwayChargingData is the data of listMotorwayCharging.
type MotorwayChargingData struct {
	Road  string                 `json:"road" doc:"The motorway, as the register names it."`
	Sites []MotorwayChargingSite `json:"sites" doc:"By the road's junction order (a site placed at none last), then name, else operator, in German order."`
}

// MotorwayChargingEnvelope is the enveloped answer of listMotorwayCharging.
type MotorwayChargingEnvelope struct {
	Data  MotorwayChargingData `json:"data"`
	Meta  CardMeta             `json:"meta"`
	Links Links                `json:"links"`
}

// MotorwayChargingOutput is the response of listMotorwayCharging.
type MotorwayChargingOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         MotorwayChargingEnvelope
}

// motorwayChargingSite is a judged site as an item.
func motorwayChargingSite(v features.MotorwayChargingSite) MotorwayChargingSite {
	r := v.Record
	out := MotorwayChargingSite{SiteID: r.SiteID, Name: r.Name, Operator: r.Operator, Address: addressOf(r), Location: position(r.Location),
		DistanceM: int(math.Round(r.DistanceM)), MaxPowerKw: v.MaxPowerKw, Plugs: energy.PlugsOf(r), Status: placeStatus(energy.Place{Members: []energy.Judged{v.Judged}}),
		SourceEnded: v.Ended, SourceFamily: r.Source, AlsoFamilies: append([]string{}, v.AlsoFamilies...)}
	if !v.Ended {
		out.Slug = r.Slug
	}
	if n := len(r.Points); n > 0 {
		out.Points = &n
	}
	if v.LastBodyAt != nil {
		t := v.LastBodyAt.UTC()
		out.LastPublishedAt = &t
	}
	if v.Junction != nil {
		j := motorwayJunction(*v.Junction)
		out.Junction = &j
	}
	return out
}

func registerMotorwayCharging(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Charging sites along a motorway"
	op.Description = "The charging sites along one motorway, as the platform's motorway page lists them: listChargingOptions' site read with its circle replaced by the motorway's corridor, the four sites nearest each point of the motorway's location-code line within 1 km of it, of those the 250 nearest the line, a register copy of an operator's site hidden behind it as there, each site its own item with its points' status judged as listChargingOptions judges it, placed at its nearest junction within 15 km. The motorway page's charging filter (operator, power_bands, connector, conditions, only_available) narrows the sites read, with no other read: a value no site along the motorway has is not applied, and a site kept by a point filter answers only its matching points (its points, power and status are theirs). An empty list credits no family. Needs the scope energy."
	featureResponses(api, &op, motorwayNotFoundDoc)
	cardResponses(api, &op)
	huma.Register(api, op, func(ctx context.Context, in *MotorwayChargingInput) (*MotorwayChargingOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		a, err := s.features.MotorwayCharging(ctx, principalFrom(ctx).Key, in.road, in.filter())
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		from, to, page, err := pageCard(ctx, len(a.Sites), a.Meta.Families, in.CardPageQuery)
		if err != nil {
			return nil, err
		}
		out := make([]MotorwayChargingSite, to-from)
		for i, v := range a.Sites[from:to] {
			out[i] = motorwayChargingSite(v)
		}
		return &MotorwayChargingOutput{CacheControl: noStore, Body: MotorwayChargingEnvelope{
			Data: MotorwayChargingData{Road: a.Road, Sites: out},
			Meta: CardMeta{DataMeta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Page: page}, Links: s.selfLink(ctx)}}, nil
	})
}
