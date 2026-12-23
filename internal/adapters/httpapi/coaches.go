package httpapi

import (
	"cmp"
	"context"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// CoachesInput is the input of listCoachDepartures.
type CoachesInput struct {
	AtPosition
	RadiusM int `query:"radius_m" minimum:"100" maximum:"20000" doc:"How far from the position, in metres, the stops may lie (100 to 20000). Default transit.coach_radius_m, 5000."`
	Limit   int `query:"limit" minimum:"1" maximum:"20" doc:"Most departures to list, the earliest planned first (1 to 20). Default transit.coach_limit, 5."`
}

// CoachStop is the stop a coach leaves from.
type CoachStop struct {
	ID        string   `json:"id" doc:"The stop's id in the coach timetable; no other operation takes it."`
	Name      string   `json:"name" doc:"The stop's name, as the coach timetable writes it."`
	Location  Position `json:"location"`
	DistanceM int      `json:"distanceM"`
}

// CoachDeparture is one long-distance coach or private train departure.
type CoachDeparture struct {
	Line         string     `json:"line" example:"N1335" doc:"The line number, without the brand in front of it; empty when none is published. A private train the departure boards list too has the same line and planned time there."`
	Vehicle      string     `json:"vehicle" enum:"coach,train" doc:"Open enumeration; treat an unknown value as other."`
	Operator     *string    `json:"operator" nullable:"true" doc:"The operator's name, as published; null when none is."`
	Destination  *string    `json:"destination" nullable:"true" doc:"The trip's last stop, as the coach timetable writes it; null when it names none."`
	Planned      time.Time  `json:"planned" doc:"The planned departure (UTC)."`
	PlannedLocal string     `json:"plannedLocal" format:"date-time" doc:"planned in Europe/Berlin."`
	Expected     *time.Time `json:"expected" nullable:"true" doc:"The predicted departure (UTC); null without a prediction (planned is then a timetable time) and when cancelled."`
	DelayMinutes *int       `json:"delayMinutes" nullable:"true" doc:"The predicted delay in whole minutes, negative when early; null without a prediction."`
	PredictedAt  *time.Time `json:"predictedAt" nullable:"true" doc:"When the operator made the prediction, or said the departure is cancelled (UTC); null without one."`
	Cancelled    bool       `json:"cancelled" doc:"True when the operator cancelled the trip or skips the stop."`
	Stop         CoachStop  `json:"stop"`
	SourceFamily string     `json:"sourceFamily" doc:"The source family of the departure; its credit, with its share-alike offer, is in meta.attribution."`
}

// CoachesWindow is the window the departures lie in.
type CoachesWindow struct {
	From  time.Time `json:"from"`
	Until time.Time `json:"until" doc:"End of the window (excluded): transit.coach_window after from."`
}

// CoachesData is the data of listCoachDepartures.
type CoachesData struct {
	Location   Position         `json:"location" doc:"The position asked."`
	RadiusM    int              `json:"radiusM"`
	Window     CoachesWindow    `json:"window"`
	Departures []CoachDeparture `json:"departures" doc:"The departures, the earliest planned first; empty when none leaves a stop in the radius within the window."`
}

// CoachesEnvelope is the enveloped answer of listCoachDepartures.
type CoachesEnvelope struct {
	Data  CoachesData `json:"data"`
	Meta  DataMeta    `json:"meta"`
	Links Links       `json:"links"`
}

// CoachesOutput is the response of listCoachDepartures.
type CoachesOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         CoachesEnvelope
}

func registerCoaches(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Long-distance coach and private train departures around a position"
	op.Description = "The next departures of the long-distance coaches, and of the private trains their timetable holds, from the stops around the position, with the operator's prediction where it makes one. It is an answer of its own beside listStopBoards, whose timetable holds no long-distance coach of these operators and some of these trains: the coach timetable is a share-alike database (ODbL), which is never joined to another. Needs the scope transit."
	featureResponses(api, &op, featureOffDoc)
	huma.Register(api, op, func(ctx context.Context, in *CoachesInput) (*CoachesOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		c := s.cfg.Transit
		q := transit.CoachQuery{At: in.point, RadiusM: cmp.Or(in.RadiusM, c.CoachRadiusM), Limit: cmp.Or(in.Limit, c.CoachLimit), Window: c.CoachWindow,
			Late: c.CoachLate, RealtimeFloor: c.CoachRealtimeMaxAge}
		a, err := s.features.CoachDepartures(ctx, principalFrom(ctx).Key, q)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		at := a.Meta.At
		data := CoachesData{Location: position(q.At), RadiusM: q.RadiusM, Window: CoachesWindow{From: at.UTC(), Until: at.Add(q.Window).UTC()},
			Departures: make([]CoachDeparture, len(a.Departures))}
		for i, d := range a.Departures {
			data.Departures[i] = CoachDeparture{Line: d.Line(), Vehicle: d.Vehicle(), Operator: d.Operator, Destination: d.Destination,
				Planned: d.Planned.UTC(), PlannedLocal: local(d.Planned), Expected: utc(d.Expected()), DelayMinutes: d.DelayMin(), PredictedAt: utc(d.SaidAt),
				Cancelled: d.Cancelled, Stop: CoachStop{ID: d.StopID, Name: d.Stop, Location: position(d.StopAt), DistanceM: d.DistanceM}, SourceFamily: d.Family}
			// A departure leaves the list when its coach has left.
			noteChangesAt(ctx, d.Leaves())
		}
		// A prediction may come for a departure that has none, or cancel it,
		// and a departure enters the window at its end with the clock.
		noteRead(ctx, "transit", a.Read)
		noteContent(ctx, data.Departures)
		noteEmpty(ctx, "transit", a.Meta.Families, data.Departures)
		return &CoachesOutput{CacheControl: noStore, Body: CoachesEnvelope{Data: data,
			Meta: s.dataMeta(ctx, a.Meta.Families, at, a.Meta.Partial, partialDetail), Links: s.selfLink(ctx)}}, nil
	})
}
