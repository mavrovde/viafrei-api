package httpapi

import (
	"context"
	"encoding/json"
	"reflect"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	pagecat "github.com/mavrovde/viafrei-api/internal/domain/catalogue"
)

// RoadSituationsInput is the input of listRoadSituations: the road, its
// Land for a Land's road, and how many readings at most.
type RoadSituationsInput struct {
	Road  string `path:"road" pattern:"^[BLSbls][1-9][0-9]{0,3}[A-Za-z]?$" example:"L249" doc:"The road: a Bundesstraße (B51, B96n), a Landesstraße (L249) or a Staatsstraße (S84), case-insensitive. A motorway or a Kreisstraße is a 400."`
	State string `query:"state" pattern:"^(0[1-9]|1[0-6])$" example:"05" doc:"The Land of an L or S road, by its two-digit key (01 to 16): required for an L or S road, refused for a B road (a 400)."`
	Limit int    `query:"limit" minimum:"1" maximum:"200" doc:"The most readings listed, 1 to roads.situations_max (200 by default; a larger limit is refused). Default roads.situations_default, 40 by default, the platform's road page bound."`
	page  pagecat.RoadPage
}

// Resolve reads the road page the input asks.
func (in *RoadSituationsInput) Resolve(huma.Context) []error {
	p, err := pagecat.RoadPageOf(in.Road, in.State)
	if err != nil {
		return []error{&huma.ErrorDetail{Location: "query.state", Message: err.Error(), Value: in.State}}
	}
	in.page = p
	return nil
}

// RoadSituationGemeinde is the Gemeinde nearest a reading's point.
type RoadSituationGemeinde struct {
	AGS  string `json:"ags" example:"05515000" doc:"Its official key (AGS)."`
	Name string `json:"name" example:"Münster"`
	Slug string `json:"slug" example:"muenster" doc:"Its place page's slug, as the platform links it: the slug stored for its key, else its name made a slug."`
}

// NullableRoadSituationGemeinde is a reading's Gemeinde, or null.
type NullableRoadSituationGemeinde struct{ G *RoadSituationGemeinde }

// MarshalJSON writes the Gemeinde, or null.
func (n NullableRoadSituationGemeinde) MarshalJSON() ([]byte, error) { return json.Marshal(n.G) }

// Schema is the Gemeinde's schema, inline, with null allowed.
func (NullableRoadSituationGemeinde) Schema(r huma.Registry) *huma.Schema {
	s := huma.SchemaFromType(r, reflect.TypeFor[RoadSituationGemeinde]())
	s.Nullable = true
	return s
}

// RoadSituationItem is one source's reading of a situation on the road.
type RoadSituationItem struct {
	SourceID            string                        `json:"sourceId"`
	PublicationID       string                        `json:"publicationId" doc:"The publisher's id of the situation: one publication read by two sources is two readings, which a client folds by it. Of a city's or a Land's own roadwork, its id in its source's list."`
	EventType           *string                       `json:"eventType" nullable:"true" doc:"The publisher's record type, as published (constructionWorks, accident); null when none is, as for a city's or a Land's own roadwork."`
	Kind                string                        `json:"kind" doc:"The platform's road-now kind of the type: accident, jam, roadworks, restriction, warning or other; of a city's or a Land's own roadwork, roadworks, restriction (an event) or other. Open enumeration."`
	Closes              bool                          `json:"closes" doc:"The situation closes the road, by its type or by its own words (a lane, path or weight-limit closure alone does not)."`
	Start               *time.Time                    `json:"start" nullable:"true" doc:"The start of its overall window; null when none is published."`
	End                 *time.Time                    `json:"end" nullable:"true" doc:"The end of its overall window; null when open-ended."`
	ClosedAt            *time.Time                    `json:"closedAt" nullable:"true" doc:"When its source stopped publishing it; null while published."`
	EndedAt             *time.Time                    `json:"endedAt" nullable:"true" doc:"When it ended: when its source stopped publishing it, or the end of its window if earlier; or the end of its window once past. Null while neither."`
	FirstSeen           time.Time                     `json:"firstSeen"`
	LastSeen            time.Time                     `json:"lastSeen"`
	InForce             bool                          `json:"inForce" doc:"Published and in force now by its windows."`
	Fresh               bool                          `json:"fresh" doc:"Its source was checked within three of its cadences (or is paused after a check)."`
	Group               *string                       `json:"group" nullable:"true" enum:"now,soon,ended" doc:"Where the platform's road page shows it: now (in force, its source fresh), soon (published by a fresh source, not in force), ended (ended within the last 7 days); null when the page does not show it (an open reading of a stale source, or one that ended earlier)."`
	Lat                 *float64                      `json:"lat" nullable:"true" doc:"Its point's latitude; null when the publisher gave no point."`
	Lon                 *float64                      `json:"lon" nullable:"true"`
	PositionApproximate bool                          `json:"positionApproximate,omitempty" doc:"true when lat and lon are the point of a location code (TMC): the position is approximate. Absent otherwise. Additive."`
	PlaceText           *string                       `json:"place" nullable:"true" doc:"The publisher's own words for its place (event name, location description or road name), German; null when none."`
	DetailText          *string                       `json:"detail" nullable:"true" doc:"The publisher's own description, German, a city's or a Land's own roadwork's after its title; null when none, or when left out: a text that carries a raw exchange-format code and may not be changed is left out as a whole."`
	WordsPhase          *WordsPhase                   `json:"wordsPhase,omitempty" doc:"The phase of the works detail is of, when the publisher tells the works in phases with their own times: its start and end, and whether it is in force. Absent when detail is of the whole works: then start and end are its times."`
	DetourVia           *string                       `json:"detourVia" nullable:"true" doc:"A signed detour's roads as the publisher numbers them, comma-separated; null when none."`
	Gemeinde            NullableRoadSituationGemeinde `json:"gemeinde" doc:"The Gemeinde nearest its point within roads.situations_place_max_m (15 km by default), when the key may read the gazetteer; null without one."`
	SourceFamily        string                        `json:"sourceFamily" doc:"Its credit in meta.attribution."`
	PlaceTranslation    *MessageTranslation           `json:"placeTranslation,omitempty" doc:"The place in the language asked (lang): the connecting words translated, every name as published; absent when it holds names alone, lang is German or not asked, or the source may not be translated: show it as published."`
	DetailTranslation   *MessageTranslation           `json:"detailTranslation,omitempty" doc:"The detail in the language asked (lang), as a road situation's descriptionTranslation: done, pending or none; absent when lang is German or not asked, or the source may not be translated."`
}

// RoadSituationsData is the data member of listRoadSituations.
type RoadSituationsData struct {
	Road  string              `json:"road" example:"B51" doc:"The road's key, upper-cased."`
	State *string             `json:"state" nullable:"true" doc:"The Land of an L or S road; null for a B road."`
	More  bool                `json:"more" doc:"The read held more readings than limit."`
	Items []RoadSituationItem `json:"items" maxItems:"200"`
}

// RoadSituationsEnvelope is the enveloped answer of listRoadSituations.
type RoadSituationsEnvelope struct {
	Data  RoadSituationsData `json:"data"`
	Meta  PageMeta           `json:"meta"`
	Links Links              `json:"links"`
}

// RoadSituationsOutput is the response of listRoadSituations.
type RoadSituationsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         RoadSituationsEnvelope
}

func registerRoadSituations(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Closures and roadworks on a Bundesstraße or a Land's road"
	op.Description = "Which closures and roadworks are on a federal road (or a Land's road in its Land) now, announced, or ended in the last 7 days, as the platform's road page reads them: every published reading of the road by the road-event sources of the road pages the key may read (all of them for a B road, the Land's own for an L or S road), newest first (open ones first, then by start), at most limit, more saying the read held more. Among them, in the same form, the open roadworks a city or a Land publishes itself with this road's number (for an L or S road, those nearest a Gemeinde of its Land), each credited to its own source; a roadwork that a listed message of the same state tells too is not listed again, unless it alone closes the road, and one drawn twice at one spot is listed once. One reading per source: a publication read by two sources is two readings, which a client folds by publicationId. Each with the platform's kind of its type, whether it closes the road, its windows, whether it is in force and its source fresh, the road page's group, its point, the publisher's own words, and the Gemeinde nearest it. A road that exists and has none now is an empty list; one that neither the national location-code list holds nor any stored message or city roadwork names is not found (404). Credited are the sources of the readings listed and the gazetteer when a Gemeinde is named. Needs the scope roads."
	featureResponses(api, &op, "No such road: the national location-code list does not hold it and no stored message or city roadwork names it (not-found); or "+featureOffDoc)
	huma.Register(api, op, func(ctx context.Context, in *RoadSituationsInput) (*RoadSituationsOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		limit, ok := RoadSituationsLimit(s.cfg.Roads, in.Limit)
		if !ok {
			return nil, outOfBounds(ctx, "query.limit", "expected limit to be at most "+strconv.Itoa(s.cfg.Roads.SituationsMax)+" (roads.situations_max)")
		}
		a, err := s.features.RoadSituations(ctx, principalFrom(ctx).Key, in.page, limit)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		data := RoadSituationsData{Road: a.Road.Key, More: a.More, Items: make([]RoadSituationItem, len(a.Items))}
		if a.Road.Land != "" {
			data.State = &a.Road.Land
		}
		for i, v := range a.Items {
			data.Items[i] = roadSituationItem(v)
		}
		return &RoadSituationsOutput{CacheControl: noStore, Body: RoadSituationsEnvelope{Data: data,
			Meta: PageMeta{DataMeta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Page: fixedPage(a.Road.Slug())}, Links: s.selfLink(ctx)}}, nil
	})
}

// roadSituationItem is one reading of the answer.
func roadSituationItem(v features.RoadSituation) RoadSituationItem {
	utc := func(t *time.Time) *time.Time {
		if t == nil {
			return nil
		}
		u := t.UTC()
		return &u
	}
	out := RoadSituationItem{SourceID: v.SourceID, PublicationID: v.PublicationID, EventType: v.EventType, Kind: v.Kind, Closes: v.Closes,
		Start: utc(v.Start), End: utc(v.End), ClosedAt: utc(v.ClosedAt), EndedAt: utc(v.EndedAt), FirstSeen: v.FirstSeen.UTC(), LastSeen: v.LastSeen.UTC(),
		InForce: v.InForce, Fresh: v.Fresh, Lat: v.Lat, Lon: v.Lon, PositionApproximate: v.ByCode, PlaceText: v.PlaceText, DetailText: v.DetailText, WordsPhase: wordsPhase(v.WordsPhase), DetourVia: v.DetourVia, SourceFamily: v.Family,
		PlaceTranslation: messageTranslation(v.PlaceTranslation), DetailTranslation: messageTranslation(v.DetailTranslation)}
	if v.Group != "" {
		g := v.Group
		out.Group = &g
	}
	if v.GemAGS != nil && v.GemName != nil {
		slug := pagecat.Slugify(*v.GemName)
		if v.GemSlug != nil {
			slug = *v.GemSlug
		}
		out.Gemeinde.G = &RoadSituationGemeinde{AGS: *v.GemAGS, Name: *v.GemName, Slug: slug}
	}
	return out
}
