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
	Name        *string           `json:"name" nullable:"true" doc:"Null for a car park without a name: nearStreet then says where it is."`
	NearStreet  *string           `json:"nearStreet" nullable:"true" doc:"For a car park without a name, its own street, or one of the nearest within 130 m: say \"near\" it, never \"in\" it. Null when it has a name, no street is known, or the list holds more such car parks than the streets one list looks up (parking.street_lookups): the first of every junction come first, then the second of every junction and so on, the same on every page."`
	Street      *string           `json:"street" nullable:"true"`
	HouseNumber *string           `json:"houseNumber" nullable:"true"`
	Location    Position          `json:"location"`
	DistanceM   int               `json:"distanceM" doc:"Distance from its junction, in metres."`
	ExtractDate *string           `json:"extractDate" nullable:"true" doc:"The date of the OpenStreetMap extract the car park was read from."`
	Junction    *MotorwayJunction `json:"junction" doc:"The junction it is listed at; null when the key may not read the junctions' register."`
	CarParkRule
	StatedFacts
}

// MotorwayCarParksData is the data of listMotorwayCarParks.
type MotorwayCarParksData struct {
	Road      string            `json:"road" doc:"The motorway, as the register names it."`
	CarParks  []MotorwayCarPark `json:"carParks" doc:"By the road's junction order; at a junction those a visitor's car may use first (public, visitors, customers, not stated), then the others, in each part unnamed spaces along a street last, then nearest first. The unnamed spaces along one street of a junction under one rule are one entry of a page, so a page may hold fewer than its limit."`
	NotListed int               `json:"notListed" doc:"How many car parks within 1 km of the junctions are left out by the bound per junction (parking.motorway_per_junction)."`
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
	op.Description = fmt.Sprintf("OpenStreetMap's car parks off one motorway, as the platform's motorway page lists them beside its parking sites: at each junction of the road's location codes those within 1 km, whoever may park there: whoMayPark and forVehicles say it where OpenStreetMap or the car park's name does. Two of one parking name and one rule within 150 m are one, the one read first (by the junctions' location codes, then as listed). The unnamed spaces along one street of a junction under one rule are one entry, on the page of the first of them, so a page may list fewer than limit, or none, while page.nextCursor names the next. The page also drops a car park that is one of the parking sites it shows beside them (one within %d m of such a site, or within %d m of one of the same parking name); this list does not read those sites, so that cut is left to the client, by that rule, against the rows of listMotorwayParking it shows. The list is ODbL: its credit is in meta.attribution. An empty list credits no family. Needs the scope parking.", parking.OSMTwinM, parking.OSMNamedTwinM)
	featureResponses(api, &op, motorwayNotFoundDoc)
	cardResponses(api, &op)
	huma.Register(api, op, func(ctx context.Context, in *MotorwayCardInput) (*MotorwayCarParksOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		a, err := s.features.CarParksAlong(ctx, principalFrom(ctx).Key, in.road)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		from, to, page, err := pageCard(ctx, len(a.CarParks), a.Meta.Families, in.CardPageQuery)
		if err != nil {
			return nil, err
		}
		listed, err := s.features.CarParkPage(ctx, a.CarParks, from, to)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		out := make([]MotorwayCarPark, len(listed))
		for i, c := range listed {
			out[i] = MotorwayCarPark{ID: c.ID, Name: c.Name, NearStreet: c.NearStreet, Street: c.Street, HouseNumber: c.HouseNumber,
				Location: position(c.At), DistanceM: c.Metres, ExtractDate: c.ExtractDate, CarParkRule: carParkRule(c.Rule),
				StatedFacts: statedFacts(ctx, c.ID, c.Facts, a.Meta.At)}
			if a.Junctions {
				j := motorwayJunction(c.Exit)
				out[i].Junction = &j
			}
		}
		return &MotorwayCarParksOutput{CacheControl: noStore, Body: MotorwayCarParksEnvelope{
			Data: MotorwayCarParksData{Road: a.Road, CarParks: out, NotListed: a.NotListed},
			Meta: CardMeta{DataMeta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Page: page}, Links: s.selfLink(ctx)}}, nil
	})
}
