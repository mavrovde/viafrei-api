package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// MotorwayPlanJunction is a junction of the motorway's register a plan is
// placed at.
type MotorwayPlanJunction struct {
	Code   int     `json:"code" doc:"Its location code in the BASt location code list; the platform's motorway page anchors the junction's row by it."`
	Number *string `json:"number" nullable:"true" doc:"Its number in the list; null when it has none."`
	Name   string  `json:"name"`
	Kind   string  `json:"kind" enum:"interchange,triangle,junction" doc:"interchange (AK), triangle (AD) or junction (AS and any other point of the list)."`
}

// MotorwayPlanPlace is where on the motorway a plan lies.
type MotorwayPlanPlace struct {
	From     MotorwayPlanJunction `json:"from" doc:"The junction the plan lies after, in the direction of travel when the plan states one direction, else in the register's order."`
	To       MotorwayPlanJunction `json:"to" doc:"The junction it lies before; equal to from when it lies at one junction."`
	Town     *SituationTown       `json:"town" doc:"The town of the stretch, as RoadSituation.town names it; null when neither junction has one."`
	Land     *string              `json:"land" nullable:"true" doc:"The two-digit key of the Land of the stretch: the Land of the junction whose town is named, else of the second junction; null when none was read."`
	PlacedBy string               `json:"placer" enum:"viafrei,publisher" doc:"Who placed it: viafrei by the plan's location codes or point on the BASt location code list (the platform says the placement is its own), publisher by the two junctions the plan's title names."`
}

// MotorwayPlanWhat is what a plan is, as the platform's entry says it.
type MotorwayPlanWhat struct {
	Code               *string             `json:"code" nullable:"true" doc:"The publisher's record type when it is one of the codes the platform says in plain words (maintenanceWorks, roadOrCarriagewayOrLaneManagement, …); null otherwise. A key, never words to show."`
	Measure            *string             `json:"measure" nullable:"true" doc:"The measure in the publisher's words (German): its works type where it states one (Sonstiges states none), else its title's measure said once, without the road number, the stretch von X nach Y, a version tail, and the names of the junctions it is placed between; null when none is stated."`
	Terms              []string            `json:"terms" doc:"The road-works terms the measure is made of, in order and each once (surfaceRepair, surfaceRenewal, vergeCare, structureWorks, bridgeWorks, …, works): what a page in another language says term by term. Open enumeration."`
	MeasureTranslation *MessageTranslation `json:"measureTranslation,omitempty" doc:"The measure in the language asked (lang), as a road situation's descriptionTranslation: done, pending or none; absent when lang is German or not asked, or the source may not be translated."`
}

// MotorwayPlanDirection is which way a plan runs.
type MotorwayPlanDirection struct {
	Kind   string  `json:"kind" enum:"toward,both,unknown" doc:"toward: its one Alert-C sense points to an end of the motorway's register (positive toward the last junction); both: both senses; unknown otherwise, and for a key that may not read the location code list."`
	Toward *string `json:"toward" nullable:"true" doc:"For toward: the town of that end junction, else its name; null otherwise."`
}

// MotorwayPlanImpact is one impact a plan's record states.
type MotorwayPlanImpact struct {
	Code string `json:"code" enum:"full_closure,carriageway_closed,lanes_closed,lanes_restricted,narrow_lanes,contraflow,alternate_one_lane,hard_shoulder_closed,detour_signed,jam,danger,speed_limit" doc:"What the publisher's fields state, as the platform's entry says it. Open enumeration."`
	N    *int   `json:"n,omitempty" doc:"For lanes_closed and lanes_restricted: how many lanes."`
	Of   *int   `json:"of,omitempty" doc:"For lanes_closed and lanes_restricted: of how many; absent when not stated."`
	Kmh  *int   `json:"kmh,omitempty" doc:"For speed_limit: the limit in km/h."`
}

// MotorwayPlanFacts are what a plan's record valid at its moment states.
type MotorwayPlanFacts struct {
	LocationFrom         *int                `json:"locationFrom" nullable:"true" doc:"The Alert-C primary location code (BASt location code list); null when the record is not located by one."`
	LocationTo           *int                `json:"locationTo" nullable:"true" doc:"The Alert-C secondary location code; null when none."`
	Senses               []string            `json:"senses" doc:"The Alert-C directions (positive, negative, both) of the records valid at the moment, else of every record."`
	Lanes                PlanLanes           `json:"lanes" doc:"The record's lanes."`
	HardShoulderClosed   bool                `json:"hardShoulderClosed"`
	SpeedKmh             *int                `json:"speedKmh" nullable:"true"`
	Management           []string            `json:"management" doc:"The publisher's management types of the records valid at the moment."`
	WorksType            *string             `json:"worksType" nullable:"true" doc:"The publisher's works type, verbatim (German)."`
	Ends                 []Position          `json:"ends" doc:"The line's first and last point, when the record states a line."`
	WorksTypeTranslation *MessageTranslation `json:"worksTypeTranslation,omitempty" doc:"The works type in the language asked (lang), as a road situation's descriptionTranslation: done, pending or none; absent when lang is German or not asked, or the source may not be translated."`
}

// MotorwayPlanEntry is one plan of the motorway operator's planning source.
type MotorwayPlanEntry struct {
	ID                  string                `json:"id" doc:"The recommendation's id, as the same record has it in every other answer (GET /v1/road-situations/{situationId} reads it). Opaque: it names no source."`
	SourceFamily        string                `json:"sourceFamily"`
	Now                 bool                  `json:"now" doc:"True when the instant lies inside the window given: in force by the plan (laut Planung jetzt), never said as in place; else planned with that window."`
	Window              PlanWindow            `json:"window" doc:"The plan's first window that has not ended and begins within 7 days, else its overall span."`
	MoreWindows         int                   `json:"moreWindows" doc:"How many more such windows follow the one given."`
	Where               *string               `json:"where" nullable:"true" doc:"Where it is in the publisher's words (German): its section, else its works name, cleaned by the platform's entry rule; never the bare road number; null when neither says more."`
	Title               *string               `json:"title" nullable:"true" doc:"The planning title (its works name), verbatim (German)."`
	EventType           *string               `json:"eventType" nullable:"true" doc:"The publisher's record type (roadworks, maintenanceWorks, …)."`
	WordsPhase          *WordsPhase           `json:"wordsPhase,omitempty" doc:"The phase of the works the record told here is of, when the publisher tells the works in phases with their own times: its start and end, and whether it is in force. Absent when the publisher states the works as a whole beside its phases (the name, place and cause are then the whole's), and when the record is of the whole window."`
	Location            *Position             `json:"location" doc:"The plan's point; null when none is stored."`
	PositionApproximate bool                  `json:"positionApproximate,omitempty" doc:"true when location is the point of the location code (TMC) the publisher gives, not a place it states: the position is approximate. Absent otherwise. Additive."`
	Facts               *MotorwayPlanFacts    `json:"facts" doc:"What its record valid at its moment states; null when not read."`
	Impact              []MotorwayPlanImpact  `json:"impact" doc:"Its impact, from the publisher's fields only."`
	What                MotorwayPlanWhat      `json:"what" doc:"What the plan is: its record type, its measure and the measure's terms."`
	Direction           MotorwayPlanDirection `json:"direction" doc:"Which way it runs."`
	MapPoint            *Position             `json:"mapPoint" doc:"Its point on a map: the middle of the stretch it is placed on (its own point when it has exactly one and the stretch spans two junctions), the junction it is placed at, else its own point or its line's first point; null when none."`
	Place               *MotorwayPlanPlace    `json:"place" doc:"Where on the motorway it lies (its location codes, else its point, else the two ends its title names); null when it lies on no junction of the register, or for a key that may not read the location code list."`
	WhereTranslation    *MessageTranslation   `json:"whereTranslation,omitempty" doc:"Where it is, in the language asked (lang): the connecting words translated, every name as published; absent when it holds names alone, lang is German or not asked, or the source may not be translated: show it as published."`
	TitleTranslation    *MessageTranslation   `json:"titleTranslation,omitempty" doc:"The title in the language asked (lang), as a road situation's descriptionTranslation: done, pending or none; absent when lang is German or not asked, or the source may not be translated."`
}

// MotorwayPlansData is the answer of listMotorwayPlans.
type MotorwayPlansData struct {
	Road           string                 `json:"road" doc:"The motorway without spaces."`
	Strategies     []RoadStatusGuidance   `json:"strategies" doc:"The switched strategies in force now, as getMotorwayConditions' roadStatus.guidance says them: the motorway operator's recommendation, never the platform's. words is the publisher's German text cleaned by the platform's entry rule."`
	Plans          []MotorwayPlanEntry    `json:"plans" doc:"The plans in force by their windows or with a window starting within 7 days, by source, window start and id; 60 at most."`
	MorePlans      int                    `json:"morePlans" doc:"The plans counted beyond those listed."`
	SourcesNotRead []RoadStatusStaleCheck `json:"sourcesNotRead" doc:"The sources read that were not checked within three of their cycles: their rows are not shown, and the page names each with its last check."`
}

// MotorwayPlansEnvelope is the enveloped answer of listMotorwayPlans.
type MotorwayPlansEnvelope struct {
	Data  MotorwayPlansData `json:"data"`
	Meta  DataMeta          `json:"meta"`
	Links Links             `json:"links"`
}

// MotorwayPlansOutput is the response of listMotorwayPlans.
type MotorwayPlansOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         MotorwayPlansEnvelope
}

func planJunction(j roads.RegisterJunction) MotorwayPlanJunction {
	return MotorwayPlanJunction{Code: j.Code, Number: j.No, Name: j.Name, Kind: *junctionKind(j.Type)}
}

func motorwayPlan(p roads.Plan) MotorwayPlanEntry {
	out := MotorwayPlanEntry{ID: p.ID, SourceFamily: p.Family, Now: p.Now, Window: planWindow(p.From, p.To), MoreWindows: p.MoreWindows,
		Where: p.Where, Title: p.Title, EventType: p.EventType, WordsPhase: wordsPhase(p.WordsPhase), Impact: make([]MotorwayPlanImpact, len(p.Impact)),
		WhereTranslation: messageTranslation(p.WhereTranslation), TitleTranslation: messageTranslation(p.TitleTranslation)}
	if p.At != nil {
		at := position(geo.Point{Lat: p.At.Lat, Lon: p.At.Lon})
		out.Location, out.PositionApproximate = &at, p.ByCode
	}
	if f := p.Facts; f != nil {
		ends := make([]Position, len(f.Ends))
		for i, e := range f.Ends {
			ends[i] = position(geo.Point{Lat: e.Lat, Lon: e.Lon})
		}
		out.Facts = &MotorwayPlanFacts{LocationFrom: f.LcdFrom, LocationTo: f.LcdTo, Senses: append([]string{}, f.Senses...), Lanes: PlanLanes{Restricted: f.LanesRestricted, Total: f.LanesTotal, Closed: f.LanesClosed},
			HardShoulderClosed: f.HardShoulderClosed, SpeedKmh: f.SpeedKmh,
			Management: append([]string{}, f.Management...), WorksType: f.WorksType, Ends: ends, WorksTypeTranslation: messageTranslation(f.WorksTypeTranslation)}
	}
	for i, m := range p.Impact {
		out.Impact[i] = MotorwayPlanImpact{Code: m.Code, N: m.N, Of: m.Of, Kmh: m.Kmh}
	}
	out.What = MotorwayPlanWhat{Code: p.What.Code, Measure: p.What.Measure, Terms: append([]string{}, p.What.Terms...), MeasureTranslation: messageTranslation(p.What.MeasureTranslation)}
	out.Direction = MotorwayPlanDirection{Kind: p.Direction.Kind, Toward: p.Direction.Toward}
	if pt := p.Place.Point; pt != nil {
		at := position(geo.Point{Lat: pt.Lat, Lon: pt.Lon})
		out.MapPoint = &at
	}
	if pl := p.Place; pl.Placed() {
		out.Place = &MotorwayPlanPlace{From: planJunction(*pl.From), To: planJunction(*pl.To), Land: pl.Land, PlacedBy: pl.By}
		if t := pl.Town; t != nil {
			out.Place.Town = &SituationTown{ID: t.ID, Name: t.Name, Slug: t.Slug}
		}
	}
	return out
}

func registerMotorwayPlans(api huma.API, s *server, op huma.Operation) {
	op.Summary = "What the motorway operator plans or recommends on a motorway"
	op.Description = "The Autobahn GmbH's switched strategies and planned works of one motorway, as the platform's motorway page lists them on the whole motorway: the strategies (the detour or guidance a strategy source recommends, in force now) and the plans of the planning source (in force by their stated windows, or with a window starting within 7 days), each placed on the motorway's junctions. A source is read only while it was checked within three of its cycles; one checked longer ago is named in sourcesNotRead and its rows are not shown. Nothing here is a closure in place, and no lamp or count reads it. A key that may read none of the sources is refused (source-not-permitted). Credited are the sources of the rows shown, and the BASt location code list beside a strategy located through it or when a plan is placed on it. Needs the scope roads."
	featureResponses(api, &op, motorwayNotFoundDoc)
	huma.Register(api, op, func(ctx context.Context, in *MotorwayRoadInput) (*MotorwayPlansOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		a, err := s.features.MotorwayPlans(ctx, principalFrom(ctx).Key, in.road)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		s.notePlansRead(ctx, a)
		return &MotorwayPlansOutput{CacheControl: noStore, Body: MotorwayPlansEnvelope{Data: motorwayPlansData(a),
			Meta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, false, partialDetail), Links: s.selfLink(ctx)}}, nil
	})
}

// notePlansRead records the plans an answer states. Their content is part of
// its validator, so a revalidation is a 304 while they are the same,
// whichever read they are from, and never one of plans that changed. Plans of
// a kept read may be older than the versions the answer is tagged with, so
// the answer also ends once the keeper's next read has landed: that read is
// due db.kept_refresh_at after the kept one, begins within a db.kept_tick
// and takes at most db.kept_timeout. While it is overdue (the keeper's reads
// fail, or wait), the answer is held for one more try each time, so a weak
// storage is not asked the answer's other reads on every request.
func (s *server) notePlansRead(ctx context.Context, a features.PlansAnswer) {
	said, _ := json.Marshal(motorwayPlansData(a)) // plain values: it cannot fail
	noteShown(ctx, fmt.Sprintf("plans %x", sha256.Sum256(said)))
	if a.KeptAt.IsZero() {
		return
	}
	due := a.KeptAt.Add(s.cfg.DB.KeptRefreshAt)
	if now := s.at(); due.Before(now) {
		due = now
	}
	noteChangesAt(ctx, due.Add(s.cfg.DB.KeptTick+s.cfg.DB.KeptTimeout))
}

// motorwayPlansData is the data of a plans answer.
func motorwayPlansData(a features.PlansAnswer) MotorwayPlansData {
	data := MotorwayPlansData{Road: a.Road, Strategies: make([]RoadStatusGuidance, len(a.Strategies)), Plans: make([]MotorwayPlanEntry, len(a.Plans)),
		MorePlans: a.More, SourcesNotRead: make([]RoadStatusStaleCheck, len(a.Stale))}
	for i, v := range a.Strategies {
		data.Strategies[i] = roadStatusGuidance(v)
	}
	for i, p := range a.Plans {
		data.Plans[i] = motorwayPlan(p)
	}
	for i, v := range a.Stale {
		data.SourcesNotRead[i] = roadStatusStaleCheck(v)
	}
	return data
}

// PlanWindow is a plan's window; either end may be unstated.
type PlanWindow struct {
	From       *time.Time `json:"from" nullable:"true" doc:"UTC; null when not stated."`
	FromLocal  *string    `json:"fromLocal" nullable:"true" format:"date-time" doc:"from in Europe/Berlin time."`
	Until      *time.Time `json:"until" nullable:"true" doc:"UTC; null when no end is stated."`
	UntilLocal *string    `json:"untilLocal" nullable:"true" format:"date-time" doc:"until in Europe/Berlin time."`
}

func planWindow(from, until *time.Time) PlanWindow {
	var w PlanWindow
	if from != nil {
		u, l := from.UTC(), local(*from)
		w.From, w.FromLocal = &u, &l
	}
	if until != nil {
		u, l := until.UTC(), local(*until)
		w.Until, w.UntilLocal = &u, &l
	}
	return w
}

// PlanLanes are a plan record's lanes.
type PlanLanes struct {
	Restricted *int `json:"restricted" nullable:"true" doc:"The lanes the record restricts; null when not stated."`
	Total      *int `json:"total" nullable:"true" doc:"The carriageway's lanes; null when not stated."`
	Closed     *int `json:"closed" nullable:"true" doc:"The lanes closed by the platform's one rule: the lanes in use taken from the total, else the closed lanes the record lists; null when neither says."`
}
