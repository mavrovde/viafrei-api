package httpapi

import (
	"context"
	"math"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// MotorwayAlongInput asks what lies along a motorway.
type MotorwayAlongInput struct {
	MotorwayRoadInput
	Needs []string `query:"needs" enum:"webcams" doc:"The parts to answer, comma-separated. Default: every part."`
}

// AlongWebcam is one traffic-view camera along the motorway.
type AlongWebcam struct {
	ID        string            `json:"id" doc:"The camera's id in the publisher's list."`
	Label     string            `json:"label" doc:"Its location label, in the publisher's words (German)."`
	Location  Position          `json:"location"`
	DistanceM int               `json:"distanceM" doc:"Its distance in metres from the nearest point of the motorway's line, rounded."`
	Junction  *MotorwayJunction `json:"junction" doc:"The junction nearest it within 15 km, as the platform's motorway page places it; null when none is."`
}

// AlongWebcams is the webcams part: Hamburg's traffic-view cameras along
// the motorway.
type AlongWebcams struct {
	Outcome   string        `json:"outcome" enum:"ok,empty,unavailable,timeout,withheld" doc:"ok: cameras listed; empty: none within 1 km of the line; unavailable: the read failed, or the camera list was not checked within three of its cadences (a paused refresh keeps the cameras it holds); timeout: the read did not finish within the part deadline; withheld: the key may not read the camera list."`
	CheckedAt *time.Time    `json:"lastChecked" nullable:"true" doc:"When the camera list was last checked (UTC); null unless ok or empty."`
	ViewOn    string        `json:"viewOn" format:"uri" doc:"Where a person views the images: the publisher's traffic portal. The list holds locations only, no image."`
	Items     []AlongWebcam `json:"items" doc:"The open cameras within 1 km of any point of the motorway's line, nearest first, each once; 20 at most."`
}

// MotorwayAlongData is the answer of listMotorwayAlong.
type MotorwayAlongData struct {
	Road    string        `json:"road" doc:"The motorway without spaces."`
	Webcams *AlongWebcams `json:"webcams" doc:"The webcams part; null when not asked."`
}

// MotorwayAlongEnvelope is the enveloped answer of listMotorwayAlong.
type MotorwayAlongEnvelope struct {
	Data  MotorwayAlongData `json:"data"`
	Meta  DataMeta          `json:"meta"`
	Links Links             `json:"links"`
}

// MotorwayAlongOutput is the response of listMotorwayAlong.
type MotorwayAlongOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         MotorwayAlongEnvelope
}

const alongPartialDetail = "A part was withheld under the key's licence terms: its outcome is withheld."

func alongWebcams(w *roads.Webcams) *AlongWebcams {
	if w == nil {
		return nil
	}
	out := &AlongWebcams{Outcome: w.Outcome, ViewOn: roads.WebcamsViewOn, Items: make([]AlongWebcam, len(w.Items))}
	if w.CheckedAt != nil {
		t := w.CheckedAt.UTC()
		out.CheckedAt = &t
	}
	for i, c := range w.Items {
		out.Items[i] = AlongWebcam{ID: c.ID, Label: c.Label, Location: position(c.Location), DistanceM: int(math.Round(c.DistanceM))}
		if c.Junction != nil {
			j := motorwayJunction(*c.Junction)
			out.Items[i].Junction = &j
		}
	}
	return out
}

// logAlongFailures logs each part that did not answer and marks the answer
// degraded.
func (s *server) logAlongFailures(ctx context.Context, failed []features.AlongFailure) {
	for _, f := range failed {
		s.log.WarnContext(ctx, "a part along a motorway did not answer", "requestId", RequestIDFrom(ctx), "part", f.Part, "error", f.Err)
		noteDegraded(ctx)
	}
}

func registerMotorwayAlong(api huma.API, s *server, op huma.Operation) {
	op.Summary = "What lies along a motorway"
	op.Description = "What the platform's motorway page shows along one motorway, card by card, each part asked in needs with its own outcome: webcams (Hamburg's traffic-view cameras within 1 km of the motorway's line, while the camera list is current). The parts run side by side, each within its own deadline: one that fails or does not finish answers unavailable or timeout and the others still answer; one whose sources the key may not read answers withheld, named in meta.warnings. Credited are the sources of the parts that list rows. Needs the scope roads."
	featureResponses(api, &op, motorwayNotFoundDoc)
	huma.Register(api, op, func(ctx context.Context, in *MotorwayAlongInput) (*MotorwayAlongOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		a, err := s.features.MotorwayAlong(ctx, principalFrom(ctx).Key, in.road, features.AlongQuery{Needs: in.Needs})
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		s.logAlongFailures(ctx, a.Failed)
		data := MotorwayAlongData{Road: a.Road, Webcams: alongWebcams(a.Webcams)}
		return &MotorwayAlongOutput{CacheControl: noStore, Body: MotorwayAlongEnvelope{Data: data,
			Meta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, alongPartialDetail), Links: s.selfLink(ctx)}}, nil
	})
}
