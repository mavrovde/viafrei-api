package httpapi

import (
	"context"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// AlongPlace is a town along a motorway.
type AlongPlace struct {
	PlaceItem
	Class     string              `json:"class" enum:"big,mid,small" doc:"The town's class by its population, as the platform's towns card marks it: big from 100,000 inhabitants, mid from 20,000, small any other."`
	Exit      MotorwayExit        `json:"exit" doc:"The junction of the road the town is along: the road's junction nearest the town's point, with its kilometre and order along the road (listMotorways' exits)."`
	ExitM     int                 `json:"exitM" minimum:"0" doc:"How far the town's point lies from that junction, in metres."`
	Website   *string             `json:"website" nullable:"true" format:"uri" doc:"The town's official website, as Wikidata states it (P856, CC0) and the platform checked on load: an https address. Null when none is held; the platform then links its own place page."`
	Motorways []NeighbourMotorway `json:"motorways" doc:"Every motorway the town is along (this one too), nearest first, each with its lamp at the town's nearest junction of it, as listNeighbouringPlaces states it."`
	Lamp      *string             `json:"lamp" nullable:"true" enum:"green,amber,red" doc:"The town's state on the platform's card: the worst lamp of its motorways; null when none was judged."`
}

// AlongPlacesEnvelope is the enveloped answer of listMotorwayPlaces.
type AlongPlacesEnvelope struct {
	Data  []AlongPlace `json:"data" doc:"In the order of the road, then the larger town first."`
	Meta  CardMeta     `json:"meta"`
	Links Links        `json:"links"`
}

// AlongPlacesOutput is the response of listMotorwayPlaces.
type AlongPlacesOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         AlongPlacesEnvelope
}

func registerMotorwayPlaces(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Which towns lie along a motorway"
	op.Description = "The towns along one motorway, as the platform's motorway page lists them on its towns card: the open Gemeinden of the BKG gazetteer whose point lies within its class's reach of a junction (Anschlussstelle) of the road (15 km for a town of 100,000 or more, 8 km for one of 20,000 or more, else 3 km), each once at its nearest junction, in the order of the road and the larger first; each with its official website where one is held, the motorways it is along with their lamps at its nearest junction of each, and the worst of them. The card is read from the gazetteer and the location code list (BASt): a key that may not read both is refused (source-not-permitted). Needs the scope roads."
	featureResponses(api, &op, motorwayNotFoundDoc)
	cardResponses(api, &op)
	huma.Register(api, op, func(ctx context.Context, in *MotorwayCardInput) (*AlongPlacesOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		a, err := s.features.MotorwayPlaces(ctx, principalFrom(ctx).Key, in.road)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		from, to, page, err := pageCard(ctx, s, len(a.Places), a.Meta.Families, in.CardPageQuery)
		if err != nil {
			return nil, err
		}
		out := make([]AlongPlace, to-from)
		for i, x := range a.Places[from:to] {
			p := x.Place
			out[i] = AlongPlace{PlaceItem: PlaceItem{
				PlaceSummary: PlaceSummary{ID: p.ID, Name: p.Name, Kind: string(p.Kind), Location: position(p.Location), SourceFamily: p.Family},
				DistrictCode: p.RegionCode, AGS: p.AGS(), Population: p.Population, Slug: p.Slug,
			}, Class: roads.TownClass(p.Population), Exit: MotorwayExit{MotorwayJunction: motorwayJunction(x.Exit), Km: x.Exit.Km, Order: x.Exit.Order},
				ExitM: x.ExitM, Website: x.Website, Motorways: make([]NeighbourMotorway, len(x.Roads)), Lamp: lampText(x.Neighbour().Lamp())}
			for k, r := range x.Roads {
				out[i].Motorways[k] = NeighbourMotorway{Road: r.Road, Lamp: lampText(r.Lamp)}
			}
		}
		return &AlongPlacesOutput{CacheControl: noStore, Body: AlongPlacesEnvelope{Data: out,
			Meta: CardMeta{DataMeta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Page: page}, Links: s.selfLink(ctx)}}, nil
	})
}
