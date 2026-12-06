package httpapi

import (
	"context"
	"math"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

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
	Status          *ChargingPlaceStatus `json:"status" doc:"null: no point has a status (unknown, never 0)."`
	SourceEnded     bool                 `json:"sourceEnded" doc:"Its source was ended by its publisher and answers until its window ends; its points carry no status."`
	LastPublishedAt *time.Time           `json:"lastPublishedAt" nullable:"true" format:"date-time" doc:"With sourceEnded: when its source last published (UTC); null otherwise or when unknown."`
	SourceFamily    string               `json:"sourceFamily" doc:"The source family of the site; its attribution is in meta.attribution."`
	AlsoFamilies    []string             `json:"alsoFamilies" doc:"The other families the site credits: the master sources whose copy of one of its points its own stands for, and the status sources whose reports decided a state; their attribution is in meta.attribution."`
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
		DistanceM: int(math.Round(r.DistanceM)), MaxPowerKw: v.MaxPowerKw, Status: placeStatus(energy.Place{Members: []energy.Judged{v.Judged}}),
		SourceEnded: v.Ended, SourceFamily: r.Source, AlsoFamilies: append([]string{}, v.AlsoFamilies...)}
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
	op.Description = "The charging sites along one motorway, as the platform's motorway page lists them: listChargingOptions' site read with its circle replaced by the motorway's corridor, the four sites nearest each point of the motorway's location-code line within 1 km of it, of those the 250 nearest the line, a register copy of an operator's site hidden behind it as there, each site its own item with its points' status judged as listChargingOptions judges it, placed at its nearest junction within 15 km. An empty list credits no family. Needs the scope energy."
	featureResponses(api, &op, motorwayNotFoundDoc)
	cardResponses(api, &op)
	huma.Register(api, op, func(ctx context.Context, in *MotorwayCardInput) (*MotorwayChargingOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		vs, versioned := s.cardVersions(ctx)
		a, err := s.features.MotorwayCharging(ctx, principalFrom(ctx).Key, in.road)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		tag, err := s.stableCardTag(ctx, vs, versioned)
		if err != nil {
			return nil, err
		}
		from, to, page, err := pageCardWithTag(ctx, len(a.Sites), tag, in.CardPageQuery)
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
