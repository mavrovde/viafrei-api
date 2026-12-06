package httpapi

import (
	"context"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/domain/streets"
)

// MapStreetsInput asks the street layer of one map frame.
type MapStreetsInput struct {
	X float64 `query:"x" required:"true" minimum:"-1000" maximum:"2000" example:"95" doc:"The frame's west edge in the maps' km frame: kilometres east of 280 km east in EPSG:25832 (the platform's VG2500 frame)."`
	Y float64 `query:"y" required:"true" minimum:"-1000" maximum:"2000" example:"445" doc:"The frame's north edge in the maps' km frame: kilometres south of 6110 km north in EPSG:25832."`
	W float64 `query:"w" required:"true" exclusiveMinimum:"0" maximum:"1000" example:"11.5" doc:"The frame's width in km."`
	H float64 `query:"h" required:"true" exclusiveMinimum:"0" maximum:"1000" example:"11.5" doc:"The frame's height in km."`
}

// MapStreetClass is one road class of a frame's streets.
type MapStreetClass struct {
	Class int    `json:"class" minimum:"2" maximum:"6" doc:"The road class: 2 trunk, 3 primary, 4 secondary, 5 tertiary, 6 residential. Class 1, the motorway, is never drawn: the maps' motorways are the location code list's."`
	Ways  int    `json:"ways" minimum:"1" doc:"How many OpenStreetMap ways the class collects in the frame."`
	D     string `json:"d" doc:"The class's ways merged and simplified to 2.5 m per km of the frame's larger side, as absolute SVG path data in the maps' km frame (x east, y south of the frame's origin, three decimals), unclipped: a client clips to the frame."`
}

// MapStreets is the street layer of one frame.
type MapStreets struct {
	Band    string           `json:"band" enum:"place,radius,stretch,road" doc:"The zoom band the frame's larger side chooses, as the platform's maps: place to 20 km (classes 2-6), radius to 80 km (2-4), stretch to 250 km and road beyond (2)."`
	Classes []MapStreetClass `json:"classes" doc:"The classes a map can draw, most important first: a class with no street is left out, and the list ends at the first class whose path would exceed 120,000 bytes (a map draws its classes in order and stops at the first that does not fit). Empty when none is drawn."`
}

// MapStreetsEnvelope is the enveloped answer of getMapStreets.
type MapStreetsEnvelope struct {
	Data  MapStreets `json:"data"`
	Meta  DataMeta   `json:"meta"`
	Links Links      `json:"links"`
}

// MapStreetsOutput is the response of getMapStreets.
type MapStreetsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         MapStreetsEnvelope
}

func registerMapStreets(api huma.API, s *server, op huma.Operation) {
	op.Summary = "The streets a map draws under its marks"
	op.Description = "The street layer of one map frame, as the platform's maps draw it: the OpenStreetMap streets (ODbL 1.0) of the frame's zoom band, per road class, merged, simplified and written as SVG path data in the maps' km frame. The street database is a share-alike database of its own: whenever a client draws a street it must show the credit in meta.attribution and offer the database as its share-alike offer states, as the platform prints both under every map that draws a street; both are stated exactly when a class is answered. Served to the site's own key only. Needs the scope site."
	featureResponses(api, &op, featureOffDoc)
	huma.Register(api, op, func(ctx context.Context, in *MapStreetsInput) (*MapStreetsOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		a, err := s.features.MapStreets(ctx, principalFrom(ctx).Key, streets.Frame{X: in.X, Y: in.Y, W: in.W, H: in.H})
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		cs := make([]MapStreetClass, len(a.Classes))
		for i, c := range a.Classes {
			cs[i] = MapStreetClass{Class: c.Class, Ways: c.Ways, D: *c.D}
		}
		return &MapStreetsOutput{CacheControl: noStore, Body: MapStreetsEnvelope{
			Data: MapStreets{Band: a.Band.Name, Classes: cs},
			Meta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Links: s.selfLink(ctx)}}, nil
	})
}
