package httpapi

import (
	"context"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// MapRailDelaysInput asks the rail delay layer in a language.
type MapRailDelaysInput struct {
	Lang string `query:"lang" enum:"de,en" doc:"The language of data.lines' notice (de, en). Default: the instance's language."`
}

// MapRailDelayItem is a station the rail delay layer draws.
type MapRailDelayItem struct {
	Slug  string `json:"slug" example:"koeln-hbf" doc:"The station page's slug."`
	State string `json:"state" enum:"late,bad" doc:"late: the station's rail Ampel is yellow; bad: red (its departures of the next hour, as the station disruption counts them: cancelled ones, those more than five minutes late)."`
	Label string `json:"label" example:"Köln Hbf" doc:"The station's name."`
}

// MapRailDelays is the share-alike layer of getMapRailDelays.
type MapRailDelays struct {
	Licence string             `json:"licence" enum:"CC BY-SA 4.0" doc:"The licence the layer stands under: its delays are share-alike data, so whoever passes the layer on, or builds on it, releases the result under the same licence with these credits."`
	Lines   string             `json:"lines" doc:"The layer's credits as plain text, one a line: its share-alike notice in lang, then the attribution of each family it credits (meta.attribution carries the same families structured); empty when it draws no station."`
	Items   []MapRailDelayItem `json:"items" doc:"One item a station with a late or bad state, in the live map's order (category, then name, then slug); a station doing well, or with too few departures to judge, is not drawn."`
}

// MapRailDelaysEnvelope is the enveloped answer of getMapRailDelays.
type MapRailDelaysEnvelope struct {
	Data  MapRailDelays `json:"data"`
	Meta  DataMeta      `json:"meta"`
	Links Links         `json:"links"`
}

// MapRailDelaysOutput is the response of getMapRailDelays.
type MapRailDelaysOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         MapRailDelaysEnvelope
}

func registerMapRailDelays(api huma.API, s *server, op huma.Operation) {
	op.Summary = "The live map's rail delays (share-alike)"
	op.Description = "The live map's rail delay layer, as the platform's map draws it: of the stations of the rail station layer (getMapRailStations), each whose departures of the next hour (the estimated timetables' calls, as the station disruption counts them) make its rail Ampel yellow (late) or red (bad), by its page slug and name. The layer is share-alike data (CC BY-SA 4.0) and is answered apart from every other layer, with its credits in data.lines and meta.attribution, so a client can show it under its own licence. Needs the scope transit."
	featureResponses(api, &op, featureOffDoc)
	huma.Register(api, op, func(ctx context.Context, in *MapRailDelaysInput) (*MapRailDelaysOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		a, err := s.features.MapRailDelays(ctx, principalFrom(ctx).Key, in.Lang)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		items := make([]MapRailDelayItem, len(a.Items))
		for i, it := range a.Items {
			items[i] = MapRailDelayItem{Slug: it.Slug, State: string(it.State), Label: it.Label}
		}
		return &MapRailDelaysOutput{CacheControl: noStore, Body: MapRailDelaysEnvelope{
			Data: MapRailDelays{Licence: transit.MapDelayLicence, Lines: a.Lines, Items: items},
			Meta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Links: s.selfLink(ctx)}}, nil
	})
}
