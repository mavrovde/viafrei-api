package httpapi

import (
	"cmp"
	"context"
	"math"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// RoadContextInput is the input of listRoadContext.
type RoadContextInput struct {
	AtPosition
	Kinds  []string `query:"kinds" uniqueItems:"true" enum:"detour,motorway_detour,winter_service,loading_zone,pedestrian_zone_access,traffic_signal,signal_installation,border_crossing" doc:"The kinds to answer, comma-separated; every one when absent. The cameras are answered either way."`
	Limit  int      `query:"limit" minimum:"1" maximum:"20" doc:"Most entries of each kind, and most cameras (1 to 20). Default roads.context_limit, 5. The totals count every one."`
	Street string   `query:"street" minLength:"2" maxLength:"100" example:"Am Markt" doc:"Only the entries of this street, whatever its case and umlauts and with str. for straße: their name, or a part of a crossing's or route's name. Ask one street at a time: two in one, as in A / B, match no entry of either. The totals then count those. A kind that is not in the answer has no entry of that street from any source held, which is no statement about the street. The cameras are answered either way."`
}

// RoadContextItem is one entry of the road context around a position.
type RoadContextItem struct {
	ID           string         `json:"id"`
	SourceFamily string         `json:"sourceFamily" doc:"The source family of the entry; its attribution is in meta.attribution."`
	Variant      *string        `json:"variant" nullable:"true" doc:"The variant of the kind: detour: who it is for (cars, cycles, lorries, motor_vehicles); winter_service: priority_1 or priority_2, the order the streets are cleared in; traffic_signal: acoustic or plain; signal_installation: junction or pedestrian_crossing. Open; null when none."`
	Name         *string        `json:"name" nullable:"true" doc:"The street, crossing or route as published; null when none is."`
	Ref          *string        `json:"ref" nullable:"true" doc:"The road or route number (U 21, B 113); null when none is published."`
	Detail       *string        `json:"detail" nullable:"true" doc:"What else the publisher states in words, verbatim in German; null when nothing."`
	DetourState  *string        `json:"detourState" nullable:"true" enum:"standby,dated" doc:"What a detour is. standby (motorway_detour): a route signed for the case that the motorway is closed. dated (detour): a route published for works, between validFrom and validTo. Neither says that traffic is sent along it now: whether a road is closed is listRoadConditions' answer. null for a kind that is no detour. Open enumeration."`
	ValidFrom    *string        `json:"validFrom" nullable:"true" format:"date" doc:"The first day the publisher states; null when none."`
	ValidTo      *string        `json:"validTo" nullable:"true" format:"date" doc:"The last day the publisher states; null when none. An entry is listed on the Berlin days between the two alone."`
	Facts        map[string]any `json:"facts" nullable:"true" doc:"The publisher's facts as held, among them for a detour extra_km, extra_min, max_height_m and max_weight_t; for a border crossing country, far_road, far_side and far_side_de (the town across the border in its own and in the German spelling); for a pedestrian zone signs, loading_days and loading_windows; for a signal installation provisional and bus_request."`
	Location     Position       `json:"location" doc:"The point of the entry nearest the asked position."`
	DistanceM    int            `json:"distanceM"`
	SeenAt       time.Time      `json:"publishedSeenAt" doc:"When the source last published the entry."`
}

// RoadContextKind are the entries of one kind.
type RoadContextKind struct {
	Kind     string            `json:"kind" enum:"detour,motorway_detour,winter_service,loading_zone,pedestrian_zone_access,traffic_signal,signal_installation,border_crossing" doc:"Open enumeration; treat an unknown value as other."`
	RadiusM  int               `json:"radiusM" doc:"The kind's radius around the position (roads.context_*_radius_m)."`
	Total    int               `json:"total" minimum:"1" doc:"How many there are in that radius, before the limit. detour, motorway_detour and winter_service: the routes or streets by name, each once in however many parts it is published. Every other kind: each entry, so two loading bays of one street are two."`
	Variants map[string]int    `json:"variants" nullable:"true" doc:"total by variant, a route or street under the variant of its item; null when the kind has none."`
	Items    []RoadContextItem `json:"items" doc:"The first of them: a kind's leading variant first (motor vehicles, priority 1, acoustic signals, junctions), then nearest first; a street, detour or route named once."`
}

// RoadCamera is a public traffic camera.
type RoadCamera struct {
	ID           string    `json:"id"`
	Label        *string   `json:"label" nullable:"true" doc:"Where it stands, as the publisher names it; null when unnamed."`
	Location     Position  `json:"location"`
	DistanceM    int       `json:"distanceM"`
	SeenAt       time.Time `json:"publishedSeenAt" doc:"When the source last published the entry."`
	SourceFamily string    `json:"sourceFamily" doc:"The source family; its attribution is in meta.attribution."`
}

// RoadCameras are the traffic cameras around a position.
type RoadCameras struct {
	RadiusM int          `json:"radiusM" doc:"roads.context_camera_radius_m."`
	Total   int          `json:"total" minimum:"0" doc:"Every camera in the radius."`
	Items   []RoadCamera `json:"items" doc:"The nearest of them, at most the limit: where a public camera stands. No picture is stored or served."`
}

// RoadContextData is the data of listRoadContext.
type RoadContextData struct {
	Location Position          `json:"location" doc:"The position asked."`
	Kinds    []RoadContextKind `json:"kinds" doc:"One entry per kind with an entry in its radius, in the order of the parameter kinds' values; a kind not named has none there from any source held, which is no statement that there is none."`
	Cameras  RoadCameras       `json:"cameras"`
}

// RoadContextEnvelope is the enveloped answer of listRoadContext.
type RoadContextEnvelope struct {
	Data  RoadContextData `json:"data"`
	Meta  DataMeta        `json:"meta"`
	Links Links           `json:"links"`
}

// RoadContextOutput is the response of listRoadContext.
type RoadContextOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         RoadContextEnvelope
}

// contextRules are the rules of the kinds asked, every one when none is.
func contextRules(c config.Roads, kinds []string) []roads.ContextNearRule {
	rules := roads.ContextNearRules(roads.ContextRadii{WinterService: c.ContextWinterRadiusM, LoadingZone: c.ContextLoadingRadiusM,
		PedestrianZone: c.ContextPedestrianRadiusM, TrafficSignal: c.ContextSignalRadiusM, BorderCrossing: c.ContextBorderRadiusM,
		WorksDetour: c.ContextDetourRadiusM, MotorwayDetour: c.ContextStandbyRadiusM})
	if len(kinds) == 0 {
		return rules
	}
	return slices.DeleteFunc(rules, func(r roads.ContextNearRule) bool { return !slices.Contains(kinds, r.Kind) })
}

func registerRoadContext(api huma.API, s *server, op huma.Operation) {
	op.Summary = "What stands on the roads around a position"
	op.Description = "What road authorities publish around a position beside their messages: detours published for works, the standby routes of the motorways, the streets of the winter service, loading bays, the entrances of pedestrian zones, traffic signals, the road border crossings, and where public traffic cameras stand. Each kind has a radius of its own, with its count and its nearest entries. A detour here is a planned route, never one in force: road closures are listRoadConditions' answer. A source is answered while it was checked within three of its cadences. Needs the scope roads."
	featureResponses(api, &op, featureOffDoc)
	huma.Register(api, op, func(ctx context.Context, in *RoadContextInput) (*RoadContextOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		q := roads.ContextQuery{At: in.point, Rules: contextRules(s.cfg.Roads, in.Kinds), Limit: cmp.Or(in.Limit, s.cfg.Roads.ContextLimit),
			CameraM: float64(s.cfg.Roads.ContextCameraRadiusM), Street: in.Street}
		a, err := s.features.RoadContext(ctx, principalFrom(ctx).Key, q)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		// An entry's days are Berlin's: the list may change at midnight.
		day := a.Meta.At.In(berlin)
		noteBound(ctx, time.Date(day.Year(), day.Month(), day.Day()+1, 0, 0, 0, 0, berlin))
		data := roadContextData(a, q)
		noteContent(ctx, data)
		noteEmpty(ctx, "roads", a.Meta.Families, data)
		return &RoadContextOutput{CacheControl: noStore, Body: RoadContextEnvelope{Data: data,
			Meta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Links: s.selfLink(ctx)}}, nil
	})
}

func roadContextData(a features.RoadContextAnswer, q roads.ContextQuery) RoadContextData {
	data := RoadContextData{Location: position(q.At), Kinds: make([]RoadContextKind, len(a.Groups)),
		Cameras: RoadCameras{RadiusM: int(q.CameraM), Total: a.CamerasTotal, Items: make([]RoadCamera, len(a.Cameras))}}
	radius := map[string]int{}
	for _, r := range q.Rules {
		radius[r.Kind] = int(r.RadiusM)
	}
	for i, g := range a.Groups {
		k := RoadContextKind{Kind: g.Kind, RadiusM: radius[g.Kind], Total: g.Total, Variants: g.Variants, Items: make([]RoadContextItem, len(g.Items))}
		for j, v := range g.Items {
			k.Items[j] = RoadContextItem{ID: v.ID, SourceFamily: v.Family, Variant: v.Variant, Name: v.Name, Ref: v.Ref, Detail: v.Detail,
				ValidFrom: v.Fact("valid_from"), ValidTo: v.Fact("valid_to"), Facts: v.Facts, Location: position(v.At),
				DistanceM: int(math.Round(v.DistanceM)), SeenAt: v.SeenAt.UTC()}
			if st := roads.DetourStateOf(v.Kind); st != "" {
				k.Items[j].DetourState = &st
			}
		}
		data.Kinds[i] = k
	}
	for i, c := range a.Cameras {
		data.Cameras.Items[i] = RoadCamera{ID: c.ID, Label: c.Label, Location: position(c.At), DistanceM: c.DistanceM, SeenAt: c.SeenAt.UTC(), SourceFamily: c.Family}
	}
	return data
}
