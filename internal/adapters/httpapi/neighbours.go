package httpapi

import (
	"context"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// NeighboursInput is the request of listNeighbouringPlaces.
type NeighboursInput struct {
	TermsAcceptance
	PlaceID       string `path:"placeId" maxLength:"80" pattern:"^[A-Za-z0-9_.-]+$" example:"100001" doc:"The place's id, as listPlaces answers it, or a Gemeinde's place page slug (koeln), as getPlaceOverview takes it."`
	MinPopulation int    `query:"min_population" minimum:"0" default:"20000" doc:"The fewest inhabitants a town listed has; the default lists the large and medium towns."`
	RadiusM       int    `query:"radius_m" minimum:"1" maximum:"100000" default:"60000" doc:"How far from the place a town may lie, in metres."`
	Limit         int    `query:"limit" minimum:"1" maximum:"20" default:"6" doc:"Most towns listed."`
}

// NeighbourMotorway is a motorway a town is along.
type NeighbourMotorway struct {
	Road string  `json:"road" doc:"The motorway (A1)."`
	Lamp *string `json:"lamp" nullable:"true" enum:"green,amber,red" doc:"Its lamp now at the town's nearest junction of it, as listMotorwayCrossings judges a junction; null when it was not judged."`
}

// NeighbourPlace is a town around a place.
type NeighbourPlace struct {
	PlaceFacts
	Motorways []NeighbourMotorway `json:"motorways" nullable:"true" doc:"The motorways the town is along (a named junction within 15 km of a town of 100,000 or more, 8 km of one of 20,000 or more, else 3 km), nearest first, each at its nearest junction, as the site's motorway pages relate towns and motorways; null when the key may not read the location code list (BASt)."`
	Lamp      *string             `json:"lamp" nullable:"true" enum:"green,amber,red" doc:"The worst lamp of its motorways; null when it is along none or none was judged."`
}

// NeighboursEnvelope is the enveloped answer of listNeighbouringPlaces.
type NeighboursEnvelope struct {
	Data  []NeighbourPlace `json:"data"`
	Meta  PagedMeta        `json:"meta"`
	Links Links            `json:"links"`
}

// NeighboursOutput is the response of listNeighbouringPlaces.
type NeighboursOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         NeighboursEnvelope
}

func registerNeighbours(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Which towns lie around a place"
	op.Description = "The towns around one place, as the site's place page lists them on its neighbouring towns card: the open Gemeinden of the BKG gazetteer of at least min_population inhabitants within radius_m of the place, its own Gemeinde left out; the limit nearest, listed the cities of 100,000 or more first, then those of 20,000 or more, then any other, each nearest first. Each carries the motorways it is along, each with its lamp now at the town's nearest junction of it, and the worst of them. The towns are the gazetteer's: a key that may not read it is refused (source-not-permitted); a key that may not read the location code list (BASt) reads no motorway, and the answer is partial. Needs the scope places."
	featureResponses(api, &op, "No place with this id (not-found), or the operation is switched off on this instance (feature-disabled).")
	huma.Register(api, op, func(ctx context.Context, in *NeighboursInput) (*NeighboursOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		q := roads.NeighboursQuery{MinPopulation: in.MinPopulation, RadiusM: in.RadiusM, Limit: in.Limit}
		a, err := s.features.PlaceNeighbours(in.with(ctx), principalFrom(ctx).Key, in.PlaceID, q)
		return s.neighboursOutput(ctx, q, a, err)
	})
}

// NeighboursAtInput is the request of listNeighbouringPlacesAround.
type NeighboursAtInput struct {
	TermsAcceptance
	At            string `query:"at" required:"true" pattern:"^-?[0-9]{1,3}(\\.[0-9]+)?,-?[0-9]{1,3}(\\.[0-9]+)?$" example:"51.31,12.3525" doc:"The position (lat,lon) the towns are listed around, as the site's block around a fuel station, a charging site or an exit lists them: on the rounded cell grid (0.005 degrees of latitude, 0.0075 of longitude; a finer one is refused). It answers this request only: never stored, never logged."`
	MinPopulation int    `query:"min_population" minimum:"0" default:"20000" doc:"The fewest inhabitants a town listed has; the default lists the large and medium towns."`
	RadiusM       int    `query:"radius_m" minimum:"1" maximum:"100000" default:"60000" doc:"How far from the position a town may lie, in metres."`
	Limit         int    `query:"limit" minimum:"1" maximum:"20" default:"6" doc:"Most towns listed."`
	at            geo.Point
}

// Resolve reads at, refusing a position off the cell grid.
func (in *NeighboursAtInput) Resolve(huma.Context) []error {
	p, err := geo.ParsePoint(in.At)
	if err == nil && !roads.OnCellGrid(roads.LatLon{Lat: p.Lat, Lon: p.Lon}) {
		err = errOffCellGrid
	}
	if err != nil {
		return []error{&huma.ErrorDetail{Location: "query.at", Message: err.Error(), Value: in.At}}
	}
	in.at = p
	return nil
}

func registerNeighboursAt(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Which towns lie around a position"
	op.Description = "The towns around a position, as the site's block around a fuel station, a charging site or a motorway exit lists them on its neighbouring towns card: listNeighbouringPlaces around the position instead of a place, the distances measured from it and the town it lies in listed too. The position must be a German place as the platform judges one (inside the national boundary with a Gemeinde within 50 km; with no boundary loaded, a Gemeinde within 15 km); a position abroad lists nothing (not-found). Needs the scope places."
	featureResponses(api, &op, "The position is no German place (not-found), or the operation is switched off on this instance (feature-disabled).")
	huma.Register(api, op, func(ctx context.Context, in *NeighboursAtInput) (*NeighboursOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		q := roads.NeighboursQuery{MinPopulation: in.MinPopulation, RadiusM: in.RadiusM, Limit: in.Limit}
		a, err := s.features.PlaceNeighboursAt(in.with(ctx), principalFrom(ctx).Key, in.at, q)
		return s.neighboursOutput(ctx, q, a, err)
	})
}

// neighboursOutput is the answer of a neighbours read.
func (s *server) neighboursOutput(ctx context.Context, q roads.NeighboursQuery, a features.NeighboursAnswer, err error) (*NeighboursOutput, error) {
	if err != nil {
		return nil, s.featureProblem(ctx, err)
	}
	data := make([]NeighbourPlace, len(a.Neighbours))
	for i, n := range a.Neighbours {
		p := n.Place
		data[i] = NeighbourPlace{PlaceFacts: PlaceFacts{
			PlaceSummary: PlaceSummary{ID: p.ID, Name: p.Name, Kind: string(p.Kind), Location: position(p.Location), SourceFamily: p.Family},
			DistrictCode: p.RegionCode, DistanceM: p.DistanceM, AGS: p.AGS(), Kreis: p.Kreis, Population: p.Population, Slug: p.Slug,
		}}
		if n.Roads != nil {
			data[i].Motorways = make([]NeighbourMotorway, len(n.Roads))
		}
		for k, r := range n.Roads {
			data[i].Motorways[k] = NeighbourMotorway{Road: r.Road, Lamp: lampText(r.Lamp)}
		}
		data[i].Lamp = lampText(n.Lamp())
	}
	return &NeighboursOutput{CacheControl: noStore, Body: NeighboursEnvelope{Data: data,
		Meta:  PagedMeta{DataMeta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Page: Page{Limit: q.Limit, HasMore: a.Meta.HasMore}},
		Links: s.selfLink(ctx)}}, nil
}

// lampText is a lamp's colour; nil for none.
func lampText(l *roads.Lamp) *string {
	if l == nil {
		return nil
	}
	s := string(*l)
	return &s
}
