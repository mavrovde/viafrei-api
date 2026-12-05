package httpapi

import (
	"context"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// ------------------------------------------------------------- motorway lines

// MotorwayLineGeometry is a motorway's line as GeoJSON.
type MotorwayLineGeometry struct {
	Type        string        `json:"type" enum:"MultiLineString"`
	Coordinates [][][]float64 `json:"coordinates" doc:"The road's chains of location-code points, each in the order of the road and of two points or more, every position [longitude, latitude] in WGS 84 rounded to six decimals, at the list's full resolution (a client simplifies for its scale)."`
}

// MotorwayLineProperties name a motorway's line.
type MotorwayLineProperties struct {
	Road string `json:"road" example:"A3" doc:"The motorway, as the location code list names it."`
}

// MotorwayLineFeature is one motorway's line.
type MotorwayLineFeature struct {
	Type       string                 `json:"type" enum:"Feature"`
	Geometry   MotorwayLineGeometry   `json:"geometry"`
	Properties MotorwayLineProperties `json:"properties"`
}

// MotorwayLines is the GeoJSON FeatureCollection of getMapMotorways.
type MotorwayLines struct {
	Type     string                `json:"type" enum:"FeatureCollection"`
	Features []MotorwayLineFeature `json:"features" doc:"One feature a motorway, by reference (its length, then as written: A1, A2, A10, A100)."`
}

// MapMotorwaysEnvelope is the enveloped answer of getMapMotorways.
type MapMotorwaysEnvelope struct {
	Data  MotorwayLines `json:"data"`
	Meta  DataMeta      `json:"meta"`
	Links Links         `json:"links"`
}

// MapMotorwaysOutput is the response of getMapMotorways.
type MapMotorwaysOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         MapMotorwaysEnvelope
}

func registerMapMotorways(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Every motorway's line on the live map"
	op.Description = "The live map's motorway layer, as the platform's map draws it: every German motorway of the BASt location code list with a chain of two points or more, its chains of location-code points (each point's positive-direction neighbour) as a GeoJSON MultiLineString at full resolution, in data as a FeatureCollection. The motorways' states are listMotorwayStates' own answer. The list changes when the location code list is reloaded; the ETag follows its version, so a revalidation answers 304 until then. Its credit is in meta.attribution. Needs the scope roads."
	featureResponses(api, &op, featureOffDoc)
	huma.Register(api, op, func(ctx context.Context, _ *struct{}) (*MapMotorwaysOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		a, err := s.features.MapMotorways(ctx, principalFrom(ctx).Key)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		fs := make([]MotorwayLineFeature, len(a.Lines))
		for i, l := range a.Lines {
			chains := make([][][]float64, len(l.Chains))
			for j, ch := range l.Chains {
				line := make([][]float64, len(ch))
				for k, p := range ch {
					line[k] = []float64{geo.Round(p.Lon, geo.Decimals), geo.Round(p.Lat, geo.Decimals)}
				}
				chains[j] = line
			}
			fs[i] = MotorwayLineFeature{Type: "Feature", Geometry: MotorwayLineGeometry{Type: "MultiLineString", Coordinates: chains},
				Properties: MotorwayLineProperties{Road: l.Road}}
		}
		return &MapMotorwaysOutput{CacheControl: noStore, Body: MapMotorwaysEnvelope{
			Data: MotorwayLines{Type: "FeatureCollection", Features: fs},
			Meta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Links: s.selfLink(ctx)}}, nil
	})
}

// ------------------------------------------------------------ motorway states

// MotorwayStatesInput asks the motorway states now or at a past hour.
type MotorwayStatesInput struct {
	Hour int `query:"hour" minimum:"0" maximum:"23" doc:"A past full hour of the current Berlin day (0 to 23), one of data.hours; omit for now. An hour still to come, the current one before it has begun, and the hour the clocks skip in spring answer 404."`
	hour *int
}

// Resolve reads whether an hour is asked.
func (in *MotorwayStatesInput) Resolve(ctx huma.Context) []error {
	if ctx.Query("hour") != "" {
		in.hour = &in.Hour
	}
	return nil
}

// MotorwayState is one motorway's state on the live map.
type MotorwayState struct {
	Road   string          `json:"road" example:"A3"`
	State  *string         `json:"state" nullable:"true" enum:"free,roadworks,jam,closure" doc:"A closure over a jam over roadworks, else free; null without a current count, which the platform's map draws as a line coloured by nothing, never as free."`
	Works  bool            `json:"works" doc:"Whether it has roadworks in force: the platform's map draws them in their own layer."`
	Counts *MotorwayCounts `json:"counts" doc:"Its situations in force by the four kinds the motorway summary counts; null without a current count."`
}

// MotorwayStateHour is an hour the live map's slider offers.
type MotorwayStateHour struct {
	Hour int       `json:"hour" minimum:"0" maximum:"23" doc:"The hour on the Berlin clock."`
	At   time.Time `json:"at" doc:"Its instant (UTC); the doubled autumn hour is its later occurrence."`
}

// MotorwayStatesData is the data of listMotorwayStates.
type MotorwayStatesData struct {
	At    *time.Time          `json:"at" nullable:"true" doc:"The frame's instant (UTC); null now."`
	Hours []MotorwayStateHour `json:"hours" doc:"The past full hours of the current Berlin day, in order: the hours the platform's slider offers. They change at the next full hour."`
	Roads []MotorwayState     `json:"roads" doc:"Every motorway of getMapMotorways, in its order; none when the key may not read the location code list."`
}

// MotorwayStatesEnvelope is the enveloped answer of listMotorwayStates.
type MotorwayStatesEnvelope struct {
	Data  MotorwayStatesData `json:"data"`
	Meta  DataMeta           `json:"meta"`
	Links Links              `json:"links"`
}

// MotorwayStatesOutput is the response of listMotorwayStates.
type MotorwayStatesOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         MotorwayStatesEnvelope
}

func registerMotorwayStates(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Every motorway's state on the live map, now or at a past hour of today"
	op.Description = "The live map's motorway states, as the platform's map colours its lines: every motorway of getMapMotorways with its state by its situations in force (a closure over a jam over roadworks, else free) and their counts. Now, the counts are the motorway summary's (written once per Autobahn GmbH sweep) while it is at most roads.motorway_summary_fresh old (30 minutes by default); a road without a row has no state. At hour, a past full hour of the current Berlin day, each road is counted at its latest Autobahn GmbH sweep within 30 minutes before that hour, as the summary counts it; a road without a sweep then counts nothing and is free, and when no road was swept then, no road has a state. A past hour's frame is read once and kept for the rest of the day, except the hour now is in, whose frame (it may still gain a late sweep) is at most a minute old. A key that may not read the location code list lists no road; one that may not read Autobahn GmbH's situations counts none. The credits are in meta.attribution. Needs the scope roads."
	featureResponses(api, &op, "The operation is switched off on this instance (feature-disabled), or hour is not a past full hour of the current Berlin day (not-found).")
	huma.Register(api, op, func(ctx context.Context, in *MotorwayStatesInput) (*MotorwayStatesOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		a, err := s.features.MapMotorwayStates(ctx, principalFrom(ctx).Key, in.hour)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		// The hours on offer move with the clock alone: the answer changes
		// then, and its validator with the hours it states.
		noteChangesAt(ctx, a.ChangesAt)
		hours := make([]MotorwayStateHour, len(a.Hours))
		shown := "map hours none"
		for i, h := range a.Hours {
			hours[i] = MotorwayStateHour{Hour: h.Hour, At: h.At.UTC()}
			shown = "map hours to " + h.At.UTC().Format(time.RFC3339)
		}
		noteShown(ctx, shown)
		out := make([]MotorwayState, len(a.Roads))
		for i, r := range a.Roads {
			out[i] = MotorwayState{Road: r.Road, Works: r.Works}
			if r.State != nil {
				st := string(*r.State)
				out[i].State = &st
			}
			if r.Counts != nil {
				out[i].Counts = &MotorwayCounts{Closures: r.Counts.Closures, Jams: r.Counts.Jams, Warnings: r.Counts.Warnings, Roadworks: r.Counts.Roadworks}
			}
		}
		var at *time.Time
		if a.At != nil {
			t := a.At.UTC()
			at = &t
		}
		return &MotorwayStatesOutput{CacheControl: noStore, Body: MotorwayStatesEnvelope{
			Data: MotorwayStatesData{At: at, Hours: hours, Roads: out},
			Meta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Links: s.selfLink(ctx)}}, nil
	})
}
