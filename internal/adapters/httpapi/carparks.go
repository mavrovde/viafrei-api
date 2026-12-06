package httpapi

import (
	"context"
	"fmt"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/domain/parking"
)

// MotorwayCarPark is an OpenStreetMap car park at a junction of a motorway.
type MotorwayCarPark struct {
	ID          string            `json:"id" doc:"OpenStreetMap's element (node/123, way/456)."`
	Name        string            `json:"name"`
	Street      *string           `json:"street" nullable:"true"`
	HouseNumber *string           `json:"houseNumber" nullable:"true"`
	Location    Position          `json:"location"`
	DistanceM   int               `json:"distanceM" doc:"Distance from its junction, in metres."`
	ExtractDate *string           `json:"extractDate" nullable:"true" doc:"The date of the OpenStreetMap extract the car park was read from."`
	Junction    *MotorwayJunction `json:"junction" doc:"The junction it is listed at; null when the key may not read the junctions' register."`
}

// MotorwayCarParksData is the data of listMotorwayCarParks.
type MotorwayCarParksData struct {
	Road     string            `json:"road" doc:"The motorway, as the register names it."`
	CarParks []MotorwayCarPark `json:"carParks" doc:"By the road's junction order, then name in German order."`
}

// MotorwayCarParksEnvelope is the enveloped answer of listMotorwayCarParks.
type MotorwayCarParksEnvelope struct {
	Data  MotorwayCarParksData `json:"data"`
	Meta  CardMeta             `json:"meta"`
	Links Links                `json:"links"`
}

// MotorwayCarParksOutput is the response of listMotorwayCarParks.
type MotorwayCarParksOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         MotorwayCarParksEnvelope
}

func registerMotorwayCarParks(api huma.API, s *server, op huma.Operation) {
	op.Summary = "OpenStreetMap's car parks at a motorway's junctions"
	op.Description = fmt.Sprintf("OpenStreetMap's car parks off one motorway, as the platform's motorway page lists them beside its parking sites: at each junction of the road's location codes the 3 nearest within 1 km that are named, not named for one group of users only (residents, staff, lorries, bicycles and the like) and open to the public by their access tags; two of one parking name within 150 m are one, the one read first (by the junctions' location codes, then distance). The page also drops a car park that is one of the parking sites it shows beside them (one within %d m of such a site, or within %d m of one of the same parking name); this list does not read those sites, so that cut is left to the client, by that rule, against the rows of listMotorwayParking it shows. The list is ODbL: its credit is in meta.attribution. An empty list credits no family. Needs the scope parking.", parking.OSMTwinM, parking.OSMNamedTwinM)
	featureResponses(api, &op, motorwayNotFoundDoc)
	cardResponses(api, &op)
	huma.Register(api, op, func(ctx context.Context, in *MotorwayCardInput) (*MotorwayCarParksOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		vs, versioned := s.cardVersions(ctx)
		a, err := s.features.CarParksAlong(ctx, principalFrom(ctx).Key, in.road)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		tag, err := s.stableCardTag(ctx, vs, versioned)
		if err != nil {
			return nil, err
		}
		from, to, page, err := pageCardWithTag(ctx, len(a.CarParks), tag, in.CardPageQuery)
		if err != nil {
			return nil, err
		}
		out := make([]MotorwayCarPark, to-from)
		for i, c := range a.CarParks[from:to] {
			out[i] = MotorwayCarPark{ID: c.ID, Name: c.Name, Street: c.Street, HouseNumber: c.HouseNumber,
				Location: position(c.At), DistanceM: c.Metres, ExtractDate: c.ExtractDate}
			if a.Junctions {
				j := motorwayJunction(c.Exit)
				out[i].Junction = &j
			}
		}
		return &MotorwayCarParksOutput{CacheControl: noStore, Body: MotorwayCarParksEnvelope{
			Data: MotorwayCarParksData{Road: a.Road, CarParks: out},
			Meta: CardMeta{DataMeta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Page: page}, Links: s.selfLink(ctx)}}, nil
	})
}
