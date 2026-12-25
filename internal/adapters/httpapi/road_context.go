package httpapi

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// RoadContextInput is the input of listRoadContext.
type RoadContextInput struct {
	AtPosition
	Kinds  []string `query:"kinds" uniqueItems:"true" minLength:"1" maxLength:"63" example:"detour,winter_service" doc:"The kinds to answer, comma-separated, at most 32; every one when absent. An open word: beside detour, motorway_detour, winter_service, loading_zone, pedestrian_zone_access, traffic_signal, signal_installation and border_crossing, a source brings its own kinds with it (taxi ranks, say), and they are answered from the day it is connected, with no new version of this service. So a word no source answers here is no error: it has no entry, and meta.warnings says so (unknown_kind). One answer reads at most roads.context_other_kinds_max of the kinds the sources bring, and names the ones it left out (kinds_left_out). The cameras are answered either way."`
	Limit  int      `query:"limit" minimum:"1" maximum:"20" doc:"Most entries of each kind, and most cameras (1 to 20). Default roads.context_limit, 5, and roads.context_other_limit, 5, for a kind a source brings with it. The totals count every one."`
	Street string   `query:"street" minLength:"2" maxLength:"100" example:"Am Markt" doc:"Only the entries of this street, whatever its case and umlauts and with str. for straße: their name, or a part of a crossing's or route's name. Ask one street at a time: two in one, as in A / B, match no entry of either. The totals then count those. A kind that is not in the answer has no entry of that street from any source held, which is no statement about the street. The cameras are answered either way."`
}

// RoadContextItem is one entry of the road context around a position.
type RoadContextItem struct {
	ID           string  `json:"id"`
	SourceFamily string  `json:"sourceFamily" doc:"The source family of the entry; its attribution is in meta.attribution."`
	Variant      *string `json:"variant" nullable:"true" doc:"The variant of the kind: detour: who it is for (cars, cycles, lorries, motor_vehicles); winter_service: priority_1 or priority_2, the order the streets are cleared in; traffic_signal: acoustic or plain; signal_installation: junction or pedestrian_crossing; loading_zone: load_deliver (loading and delivering alone), load_deliver_work (also for tradesmen at work), alternating (the two by the hour) or other (the publisher names no use); any other kind: the source's own word. Open; null when none."`
	Name         *string `json:"name" nullable:"true" doc:"The street, crossing or route as published; null when none is."`
	Ref          *string `json:"ref" nullable:"true" doc:"The road or route number (U 21, B 113); null when none is published."`
	Detail       *string `json:"detail" nullable:"true" doc:"What else the publisher states in words, verbatim in German; null when nothing."`
	// DetailTranslation is additive.
	DetailTranslation *MessageTranslation `json:"detailTranslation,omitempty" doc:"detail in the language asked (lang), names as published: done, pending or none; absent when it is a name (a border crossing's, the street of a motorway's detour), when lang is German or not asked, and when the source may not be translated."`
	DetourState       *string             `json:"detourState" nullable:"true" enum:"standby,dated" doc:"What a detour is. standby (motorway_detour): a route signed for the case that the motorway is closed. dated (detour): a route published for works, between validFrom and validTo. Neither says that traffic is sent along it now: whether a road is closed is listRoadConditions' answer. null for a kind that is no detour. Open enumeration."`
	ValidFrom         *string             `json:"validFrom" nullable:"true" format:"date" doc:"The first day the publisher states; null when none."`
	ValidTo           *string             `json:"validTo" nullable:"true" format:"date" doc:"The last day the publisher states; null when none. An entry is listed on the Berlin days between the two alone."`
	Facts             map[string]any      `json:"facts" nullable:"true" doc:"The publisher's facts as held, among them for a detour extra_km, extra_min, max_height_m and max_weight_t; for a border crossing country, far_road, far_side and far_side_de (the town across the border in its own and in the German spelling); for a pedestrian zone signs, loading_days and loading_windows; for a signal installation provisional and bus_request; for a loading zone always length_m, its length in metres, and emission_free_only, whether it is only for vehicles without emissions, each null when not published."`
	Location          Position            `json:"location" doc:"The point of the entry nearest the asked position."`
	DistanceM         int                 `json:"distanceM"`
	SeenAt            time.Time           `json:"publishedSeenAt" doc:"When the entry was last taken from its source, not a date of the publisher in spite of the name: it stands still while the source answers that nothing has changed. Read lastReadAt."`
	LastReadAt        time.Time           `json:"lastReadAt" doc:"When its source was last read successfully with the entry in the list, also when it answered that nothing had changed; not a date the publisher gives (providerUpdatedAt is that one)."`
	ProviderUpdatedAt *time.Time          `json:"providerUpdatedAt" nullable:"true" doc:"The publisher's own date of the entry, or of the list it stands in; null when the source states none. A day stated without a time is the midnight in Berlin that begins it (2024-04-28T22:00:00Z is 29 April 2024): show the day in Berlin time."`
}

// RoadContextKind are the entries of one kind.
type RoadContextKind struct {
	Kind     string            `json:"kind" doc:"The kind's word, open: detour, motorway_detour, winter_service, loading_zone, pedestrian_zone_access, traffic_signal, signal_installation, border_crossing, or one a source brings with it. Show one you do not know by its name, its entries by their name and detail."`
	Name     *string           `json:"name" nullable:"true" doc:"What the kind is called in one entry's words (a taxi rank), as a source of the entries names it: in the language asked, else in that of the answer's own texts (meta.language), else in German; null when none names it, as for the kinds listed under kind."`
	Language *string           `json:"nameLanguage" nullable:"true" doc:"The language of name (BCP 47), which may be another than the one asked; null when name is."`
	RadiusM  int               `json:"radiusM" doc:"The kind's radius around the position (roads.context_*_radius_m); of a kind a source brings with it the largest radius a source states for it, else roads.context_other_radius_m."`
	Total    int               `json:"total" minimum:"1" doc:"How many there are in that radius, before the limit. detour, motorway_detour and winter_service: the routes or streets by name, each once in however many parts it is published. Every other kind: each entry, so two loading bays of one street are two."`
	Variants map[string]int    `json:"variants" nullable:"true" doc:"total by variant, a route or street under the variant of its item; null when the kind has none."`
	Items    []RoadContextItem `json:"items" doc:"The first of them: a kind's leading variant first (motor vehicles, priority 1, acoustic signals, junctions), then nearest first; a street, detour or route named once. A kind a source brings with it: nearest first."`
}

// RoadCamera is a public traffic camera.
type RoadCamera struct {
	ID                string     `json:"id"`
	Label             *string    `json:"label" nullable:"true" doc:"Where it stands, as the publisher names it; null when unnamed."`
	Location          Position   `json:"location"`
	DistanceM         int        `json:"distanceM"`
	SeenAt            time.Time  `json:"publishedSeenAt" doc:"When the entry was last taken from its source, not a date of the publisher in spite of the name: it stands still while the source answers that nothing has changed. Read lastReadAt."`
	LastReadAt        time.Time  `json:"lastReadAt" doc:"When its source was last read successfully with the entry in the list, also when it answered that nothing had changed; not a date the publisher gives (providerUpdatedAt is that one)."`
	ProviderUpdatedAt *time.Time `json:"providerUpdatedAt" nullable:"true" doc:"The publisher's own date of the entry, or of the list it stands in; null when the source states none. A day stated without a time is the midnight in Berlin that begins it (2024-04-28T22:00:00Z is 29 April 2024): show the day in Berlin time."`
	SourceFamily      string     `json:"sourceFamily" doc:"The source family; its attribution is in meta.attribution."`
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
	Kinds    []RoadContextKind `json:"kinds" doc:"One entry per kind with an entry in its radius, in the order the parameter kinds names them, then the kinds the sources bring with them by their word; a kind not named has none there from any source held, which is no statement that there is none."`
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

// ContextOthers reads the radii and counts of the kinds of places the sources
// state themselves.
func ContextOthers(c config.Roads) roads.ContextOthers {
	return roads.ContextOthers{RadiusM: c.ContextOtherRadiusM, Limit: c.ContextOtherLimit, Max: c.ContextOtherKindsMax,
		Radii: map[string]int{roads.ContextMotorhome: c.ContextMotorhomeRadiusM}}
}

// maxKindsAsked is the most kinds one question names: four times those with a
// rule in the code.
const maxKindsAsked = 32

// unknownKindDetail says that kinds asked are of no source. It says the same
// of a kind a source has that this key may not read: a held source is not
// told apart from none.
const unknownKindDetail = "No source answered here has entries of the kind %s: the word is not known, so nothing was looked for. This is no statement that there is none."

// kindsLeftDetail says which kinds the answer had no room for.
const kindsLeftDetail = "Not read, because one answer reads no more kinds: %s. Ask for them by name with kinds."

func registerRoadContext(api huma.API, s *server, op huma.Operation) {
	op.Summary = "What stands on the roads around a position"
	op.Description = "What road authorities publish around a position beside their messages: detours published for works, the standby routes of the motorways, the streets of the winter service, loading zones (load_deliver, load_deliver_work, alternating or other), the entrances of pedestrian zones, traffic signals, the road border crossings, and where public traffic cameras stand. A source may bring further kinds with it (taxi ranks, bicycle stands), each answered with the name the source gives it. Each kind has a radius of its own, with its count and its nearest entries. A detour here is a planned route, never one in force: road closures are listRoadConditions' answer. A source is answered while it was checked within three of its cadences. Needs the scope roads."
	featureResponses(api, &op, featureOffDoc)
	huma.Register(api, op, func(ctx context.Context, in *RoadContextInput) (*RoadContextOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		if len(in.Kinds) > maxKindsAsked {
			return nil, outOfBounds(ctx, "query.kinds", "expected at most "+strconv.Itoa(maxKindsAsked)+" kinds")
		}
		q := roads.ContextQuery{At: in.point, Rules: contextRules(s.cfg.Roads, in.Kinds), Limit: cmp.Or(in.Limit, s.cfg.Roads.ContextLimit),
			CameraM: float64(s.cfg.Roads.ContextCameraRadiusM), Street: in.Street, Kinds: in.Kinds,
			Others: ContextOthers(s.cfg.Roads)}
		q.Others.Limit = cmp.Or(in.Limit, q.Others.Limit)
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
		meta := s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail)
		for _, w := range []struct {
			code, detail string
			kinds        []string
		}{{"unknown_kind", unknownKindDetail, a.Unknown}, {"kinds_left_out", kindsLeftDetail, a.LeftOut}} {
			if len(w.kinds) > 0 {
				said := DataWarning{Code: w.code, Detail: fmt.Sprintf(w.detail, strings.Join(w.kinds, ", "))}
				meta.Warnings = append(meta.Warnings, said)
				noteShown(ctx, said.Detail)
			}
		}
		return &RoadContextOutput{CacheControl: noStore, Body: RoadContextEnvelope{Data: data, Meta: meta, Links: s.selfLink(ctx)}}, nil
	})
}

func roadContextData(a features.RoadContextAnswer, q roads.ContextQuery) RoadContextData {
	data := RoadContextData{Location: position(q.At), Kinds: make([]RoadContextKind, len(a.Groups)),
		Cameras: RoadCameras{RadiusM: int(q.CameraM), Total: a.CamerasTotal, Items: make([]RoadCamera, len(a.Cameras))}}
	for i, g := range a.Groups {
		k := RoadContextKind{Kind: g.Kind, Name: g.Name, Language: g.Language, RadiusM: g.RadiusM, Total: g.Total, Variants: g.Variants, Items: roadContextItems(g)}
		data.Kinds[i] = k
	}
	for i, c := range a.Cameras {
		data.Cameras.Items[i] = RoadCamera{ID: c.ID, Label: c.Label, Location: position(c.At), DistanceM: c.DistanceM, SeenAt: c.SeenAt.UTC(), LastReadAt: c.ReadAt.UTC(), ProviderUpdatedAt: utc(c.ProviderUpdatedAt), SourceFamily: c.Family}
	}
	return data
}

// roadContextItems are the entries of one kind as they are answered.
func roadContextItems(g roads.ContextGroup) []RoadContextItem {
	out := make([]RoadContextItem, len(g.Items))
	for j, v := range g.Items {
		out[j] = RoadContextItem{ID: v.ID, SourceFamily: v.Family, Variant: v.Variant, Name: v.Name, Ref: v.Ref, Detail: v.Detail, DetailTranslation: messageTranslation(v.DetailTranslation),
			ValidFrom: v.Fact("valid_from"), ValidTo: v.Fact("valid_to"), Facts: v.FactsOf(g.Kind), Location: position(v.At),
			DistanceM: int(math.Round(v.DistanceM)), SeenAt: v.SeenAt.UTC(), LastReadAt: v.ReadAt.UTC(), ProviderUpdatedAt: utc(v.ProviderUpdatedAt)}
		if st := roads.DetourStateOf(v.Kind); st != "" {
			out[j].DetourState = &st
		}
	}
	return out
}
