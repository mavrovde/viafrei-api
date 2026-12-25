package httpapi

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
)

// -------------------------------------------------------------- rail stations

// RailStationGeometry is a station's position as GeoJSON.
type RailStationGeometry struct {
	Type        string    `json:"type" enum:"Point"`
	Coordinates []float64 `json:"coordinates" minItems:"2" maxItems:"2" doc:"[longitude, latitude] in WGS 84, rounded to six decimals."`
}

// RailStationProperties name a station on the live map.
type RailStationProperties struct {
	Slug string `json:"slug" example:"berlin-hbf" doc:"The station's page slug (getStationPage takes it)."`
	Name string `json:"name" example:"Berlin Hbf" doc:"The station's name, as DB's station register writes it."`
}

// RailStationFeature is one station on the live map.
type RailStationFeature struct {
	Type       string                `json:"type" enum:"Feature"`
	Geometry   RailStationGeometry   `json:"geometry"`
	Properties RailStationProperties `json:"properties"`
}

// RailStations is the GeoJSON FeatureCollection of getMapRailStations.
type RailStations struct {
	Type     string               `json:"type" enum:"FeatureCollection"`
	Features []RailStationFeature `json:"features" doc:"One feature a station: by category (1 first), then name, then slug."`
}

// MapRailStationsEnvelope is the enveloped answer of getMapRailStations.
type MapRailStationsEnvelope struct {
	Data  RailStations `json:"data"`
	Meta  DataMeta     `json:"meta"`
	Links Links        `json:"links"`
}

// MapRailStationsOutput is the response of getMapRailStations.
type MapRailStationsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         MapRailStationsEnvelope
}

func registerMapRailStations(api huma.API, s *server, op huma.Operation) {
	op.Summary = "The live map's railway stations"
	op.Description = "The live map's railway station layer, as the platform's map draws it: every open station of DB's station register (StaDa) of category 1 to 3 with a position and a page, as a GeoJSON Point with its page slug and name, in data as a FeatureCollection. The layer changes when the register is reloaded; the ETag follows its version, so a revalidation answers 304 until then. Its credit is in meta.attribution. Needs the scope transit."
	featureResponses(api, &op, featureOffDoc)
	huma.Register(api, op, func(ctx context.Context, _ *struct{}) (*MapRailStationsOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		a, err := s.features.MapRailStations(ctx, principalFrom(ctx).Key)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		fs := make([]RailStationFeature, len(a.Stations))
		for i, st := range a.Stations {
			fs[i] = RailStationFeature{Type: "Feature",
				Geometry:   RailStationGeometry{Type: "Point", Coordinates: []float64{geo.Round(st.At.Lon, geo.Decimals), geo.Round(st.At.Lat, geo.Decimals)}},
				Properties: RailStationProperties{Slug: st.Slug, Name: st.Name}}
		}
		return &MapRailStationsOutput{CacheControl: noStore, Body: MapRailStationsEnvelope{
			Data: RailStations{Type: "FeatureCollection", Features: fs},
			Meta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Links: s.selfLink(ctx)}}, nil
	})
}

// ---------------------------------------------------------- weather districts

// WeatherDistrictsInput asks the weather layer now or at a past hour.
type WeatherDistrictsInput struct {
	Hour int `query:"hour" minimum:"0" maximum:"23" doc:"A past full hour of the current Berlin day (0 to 23), one of listMotorwayStates' data.hours; omit for now. An hour still to come, the current one before it has begun, and the hour the clocks skip in spring answer 404."`
	hour *int
}

// Resolve reads whether an hour is asked.
func (in *WeatherDistrictsInput) Resolve(ctx huma.Context) []error {
	if ctx.Query("hour") != "" {
		in.hour = &in.Hour
	}
	return nil
}

// WeatherDistrictProperties are a Kreis's warnings on the live map.
type WeatherDistrictProperties struct {
	Level  int      `json:"level" minimum:"1" maximum:"4" doc:"The highest level of its warnings in force (DWD: 1 weather warning, 2 markedly, 3 severe, 4 extreme); a higher level is drawn as 4."`
	Events []string `json:"events" doc:"The events of its warnings, as the DWD names them (German), in order."`

	EventTranslations []EventTranslation `json:"eventTranslations,omitempty" doc:"The events in the language asked (lang), in the order of events; absent when lang is German or not asked, or the source may not be translated."`
}

// EventTranslation is a warning's event in the language asked.
type EventTranslation struct {
	Original    string             `json:"original" doc:"The event as published, one of events."`
	Translation MessageTranslation `json:"translation" doc:"As a road situation's descriptionTranslation: done, pending or none."`
}

func eventTranslations(d weather.District) []EventTranslation {
	var out []EventTranslation
	for i, r := range d.EventTranslations {
		if t := messageTranslation(r); t != nil {
			out = append(out, EventTranslation{Original: d.Events[i], Translation: *t})
		}
	}
	return out
}

// NoGeometry is a GeoJSON feature's geometry left out: always null.
type NoGeometry struct{}

// MarshalJSON writes null.
func (NoGeometry) MarshalJSON() ([]byte, error) { return []byte("null"), nil }

// Schema allows null alone in practice: an object with no member, or null.
func (NoGeometry) Schema(huma.Registry) *huma.Schema {
	none := 0
	return &huma.Schema{Type: "object", Nullable: true, MaxProperties: &none, Description: "Always null: a client draws the Kreis from its own boundaries by id."}
}

// WeatherDistrictFeature is one Kreis on the live map.
type WeatherDistrictFeature struct {
	Type       string                    `json:"type" enum:"Feature"`
	ID         string                    `json:"id" pattern:"^[0-9]{5}$" example:"09162" doc:"The Kreis's official key (AGS, five digits)."`
	Geometry   NoGeometry                `json:"geometry"`
	Properties WeatherDistrictProperties `json:"properties"`
}

// WeatherDistricts is the GeoJSON FeatureCollection of
// getMapWeatherDistricts.
type WeatherDistricts struct {
	Type     string                   `json:"type" enum:"FeatureCollection"`
	At       *time.Time               `json:"at" nullable:"true" doc:"The frame's instant (UTC); null now."`
	Features []WeatherDistrictFeature `json:"features" doc:"One feature a Kreis with a warning of level 1 or above in force, by key; none at a past hour."`
}

// MapWeatherDistrictsEnvelope is the enveloped answer of
// getMapWeatherDistricts.
type MapWeatherDistrictsEnvelope struct {
	Data  WeatherDistricts `json:"data"`
	Meta  DataMeta         `json:"meta"`
	Links Links            `json:"links"`
}

// MapWeatherDistrictsOutput is the response of getMapWeatherDistricts.
type MapWeatherDistrictsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         MapWeatherDistrictsEnvelope
}

func registerMapWeatherDistricts(api huma.API, s *server, op huma.Operation) {
	op.Summary = "The live map's weather warnings by Kreis, now or at a past hour of today"
	op.Description = "The live map's weather layer, as the platform's map colours its Kreise: every Kreis (by its official key, the feature's id) with a DWD warning of level 1 or above in force, from its Gemeinde and district cells, with the highest level (at most 4) and the events, in data as a FeatureCollection whose geometries are null (a client draws each Kreis from its own boundaries). The platform's map does not replay warnings: at hour, a past full hour of the current Berlin day as listMotorwayStates offers it, the layer is empty and credits no source. The answer changes when a warning starts or ends, and its validator with the data. The credits are in meta.attribution. Needs the scope weather."
	featureResponses(api, &op, "The operation is switched off on this instance (feature-disabled), or hour is not a past full hour of the current Berlin day (not-found).")
	huma.Register(api, op, func(ctx context.Context, in *WeatherDistrictsInput) (*MapWeatherDistrictsOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		a, err := s.features.MapWeatherDistricts(ctx, principalFrom(ctx).Key, in.hour)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		// A warning starting or ending changes the answer whatever storage
		// does; a past hour's leaves the offer at the next full hour.
		if a.ChangesAt != nil {
			noteBound(ctx, *a.ChangesAt)
		}
		fs := make([]WeatherDistrictFeature, len(a.Districts))
		shown := make([]string, len(a.Districts))
		for i, d := range a.Districts {
			fs[i] = WeatherDistrictFeature{Type: "Feature", ID: d.AGS, Properties: WeatherDistrictProperties{Level: d.Level, Events: d.Events, EventTranslations: eventTranslations(d)}}
			shown[i] = d.AGS + "=" + strconv.Itoa(d.Level) + "/" + strings.Join(d.Events, "+")
		}
		var at *time.Time
		if a.At != nil {
			t := a.At.UTC()
			at = &t
		}
		// What a warning's start or end changes, the validator states.
		noteShown(ctx, "map weather "+strings.Join(shown, ","))
		return &MapWeatherDistrictsOutput{CacheControl: noStore, Body: MapWeatherDistrictsEnvelope{
			Data: WeatherDistricts{Type: "FeatureCollection", At: at, Features: fs},
			Meta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Links: s.selfLink(ctx)}}, nil
	})
}
