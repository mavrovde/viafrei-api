package httpapi

import (
	"context"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// MapTownsInput asks the map's town layer.
type MapTownsInput struct {
	BBox          string `query:"bbox" maxLength:"80" pattern:"^-?[0-9]{1,3}(\\.[0-9]+)?(,-?[0-9]{1,3}(\\.[0-9]+)?){3}$" example:"6.5,50.5,7.5,51.2" doc:"Only the towns within this box: west,south,east,north in WGS 84 degrees (west below east, south below north). Omit for every town."`
	MinPopulation int    `query:"min_population" minimum:"0" maximum:"10000000" doc:"Only the Gemeinden of at least this many people (the platform's overview map: 100000); default 0. The population ranks the layer and is not answered."`
	Limit         int    `query:"limit" minimum:"1" maximum:"12000" doc:"Most towns, the largest first; default 400 (the labels one map frame weighs). 12000 is above the gazetteer's Gemeinden, so a client may hold the whole layer."`
	box           *places.Box
}

// Resolve reads the box.
func (in *MapTownsInput) Resolve(huma.Context) []error {
	if in.BBox == "" {
		return nil
	}
	var v [4]float64
	for i, part := range strings.Split(in.BBox, ",") {
		v[i], _ = strconv.ParseFloat(part, 64) // the pattern holds four numbers
	}
	b := places.Box{West: v[0], South: v[1], East: v[2], North: v[3]}
	if b.West < -180 || b.East > 180 || b.South < -90 || b.North > 90 || b.West >= b.East || b.South >= b.North {
		return []error{&huma.ErrorDetail{Location: "query.bbox", Message: "west,south,east,north within ±180 and ±90, west below east and south below north", Value: in.BBox}}
	}
	in.box = &b
	return nil
}

// MapTownGeometry is a town's label point as GeoJSON.
type MapTownGeometry struct {
	Type        string    `json:"type" enum:"Point"`
	Coordinates []float64 `json:"coordinates" minItems:"2" maxItems:"2" doc:"[longitude, latitude] in WGS 84, rounded to six decimals."`
}

// MapTownProperties name a town on the map.
type MapTownProperties struct {
	AGS  string  `json:"ags" pattern:"^[0-9]{8}$" example:"05315000" doc:"The Gemeinde's official key (AGS)."`
	Name string  `json:"name" example:"Köln" doc:"The Gemeinde's official name, as the BKG gazetteer writes it."`
	Slug *string `json:"slug" nullable:"true" example:"koeln" doc:"The slug of the Gemeinde's place page; null when none is assigned."`
}

// MapTownFeature is one town on the map.
type MapTownFeature struct {
	Type       string            `json:"type" enum:"Feature"`
	Geometry   MapTownGeometry   `json:"geometry"`
	Properties MapTownProperties `json:"properties"`
}

// MapTowns is the GeoJSON FeatureCollection of getMapTowns.
type MapTowns struct {
	Type     string           `json:"type" enum:"FeatureCollection"`
	Features []MapTownFeature `json:"features" doc:"One feature a town: the largest first, then by name and key."`
}

// MapTownsEnvelope is the enveloped answer of getMapTowns.
type MapTownsEnvelope struct {
	Data  MapTowns `json:"data"`
	Meta  DataMeta `json:"meta"`
	Links Links    `json:"links"`
}

// MapTownsOutput is the response of getMapTowns.
type MapTownsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         MapTownsEnvelope
}

func registerMapTowns(api huma.API, s *server, op huma.Operation) {
	op.Summary = "The towns a map draws as context"
	op.Description = "The town layer the platform's maps draw under their marks: the open Gemeinden of the BKG gazetteer (GN250, the official name and label point; never a GeoNames, station or road row), the largest first, as GeoJSON Points with the official key, the name and the place page slug, in data as a FeatureCollection. bbox cuts one map frame, min_population the overview's towns; the population ranks the layer and is not answered. The layer changes when the gazetteer is reloaded; the ETag follows its version, so a revalidation answers 304 until then. Its credit is in meta.attribution. Needs the scope places."
	featureResponses(api, &op, featureOffDoc)
	huma.Register(api, op, func(ctx context.Context, in *MapTownsInput) (*MapTownsOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		q := places.MapTownsQuery{Box: in.box, MinPopulation: in.MinPopulation, Limit: in.Limit}
		if q.Limit == 0 {
			q.Limit = places.MapTownsDefault
		}
		a, err := s.features.MapTowns(ctx, principalFrom(ctx).Key, q)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		fs := make([]MapTownFeature, len(a.Towns))
		for i, t := range a.Towns {
			fs[i] = MapTownFeature{Type: "Feature",
				Geometry:   MapTownGeometry{Type: "Point", Coordinates: []float64{geo.Round(t.At.Lon, geo.Decimals), geo.Round(t.At.Lat, geo.Decimals)}},
				Properties: MapTownProperties{AGS: t.AGS, Name: t.Name, Slug: t.Slug}}
		}
		return &MapTownsOutput{CacheControl: noStore, Body: MapTownsEnvelope{
			Data: MapTowns{Type: "FeatureCollection", Features: fs},
			Meta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Links: s.selfLink(ctx)}}, nil
	})
}
