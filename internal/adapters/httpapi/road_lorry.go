package httpapi

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// RoadLorry is data.lorry of listRoadConditions with include=lorry: what
// holds for a lorry around the position, as the platform's road card reads
// it. Each network is its own block with its own credit and its own ODbL
// databases (an ODbL database is never joined to another); one offer of the
// ODbL copies covers every block.
type RoadLorry struct {
	Networks             []RoadLorryNetwork  `json:"networks" doc:"Every lorry network read, in the card's order (sevas: SEVAS, NRW; ivm: Frankfurt RheinMain; hb: Bremen's heights; city: Cologne's, Dresden's and Hamburg's networks), each as its own block."`
	LongRoads            []RoadLorryLongRoad `json:"longLorryRoads" doc:"The roads of the long-lorry network (Lang-Lkw) within 25 km, nearest first, six at most; empty when none."`
	LongCreditedFamilies []string            `json:"longCreditedFamilies" doc:"The families the long-lorry roads are credited to; empty when none is listed."`
	OdblOffer            *string             `json:"odblOffer" nullable:"true" doc:"The offer of a machine-readable copy of the ODbL databases the networks' blocks credit, once for every block; null when no block credits one."`
	Note                 string              `json:"note" doc:"That the entries are for information only: the signs on site are binding, the data is not meant for route guidance."`
}

// RoadLorryNetwork is one lorry network's block.
type RoadLorryNetwork struct {
	Network          string                 `json:"network" enum:"sevas,ivm,hb,city" doc:"The network."`
	Covered          bool                   `json:"covered" doc:"Whether the network holds a row of the families the key may read within 10 km; false: the network says nothing about the position."`
	CoveredFamilies  []string               `json:"coveredFamilies" doc:"For the city network, the families holding a row within 10 km; empty for any other network."`
	CreditedFamilies []string               `json:"creditedFamilies" doc:"The families this block's facts are credited to, each once; covering the position and stating nothing, the families whose silence it is."`
	OdblDatabases    []string               `json:"odblDatabases" doc:"The ODbL databases among the credited families, named as the copy offer names them; empty when none."`
	Kinds            []RoadLorryKind        `json:"kinds" doc:"How many restrictions of each kind lie within 5 km and the nearest one's distance."`
	Groups           []RoadLorryGroup       `json:"groups" doc:"The restrictions within 5 km by group of kinds."`
	Restrictions     []RoadLorryRestriction `json:"restrictions" doc:"The nearest named restrictions of each group, three at most a group, each once."`
	Priority         []RoadLorryPriority    `json:"priority" doc:"The priority sections within 5 km by family and category, nearest first: a route the publisher recommends for lorries, neither an obligation nor a permission."`
	ReadDates        []RoadLorryRead        `json:"readDates" doc:"When each lorry family the key may read was last read."`

	Publisher    *string `json:"publisher" nullable:"true" doc:"The name of the network's publisher; null when none is registered or when creditedFamilies is empty: the attributions then name it."`
	StreetsNamed bool    `json:"streetsNamed" doc:"True when the network names the streets of its priority routes; false when streets holds the name of the nearest street only."`
}

// RoadLorryKind is a kind's count.
type RoadLorryKind struct {
	Kind     string  `json:"kind" doc:"The kind, as the platform names it (max_height, max_weight, hgv_ban, ...). Open enumeration."`
	Count    int     `json:"count"`
	NearestM float64 `json:"nearestM" doc:"The nearest one's distance in metres."`
}

// RoadLorryGroup is a group's count.
type RoadLorryGroup struct {
	Group          string   `json:"group" doc:"The group of kinds. Open enumeration."`
	Count          int      `json:"count"`
	Unnamed        int      `json:"unnamed" doc:"How many of them name no street, so are counted, never listed."`
	SourceFamilies []string `json:"sourceFamilies"`
}

// RoadLorryRestriction is one named restriction.
type RoadLorryRestriction struct {
	ID             string   `json:"id"`
	SourceFamily   string   `json:"sourceFamily"`
	SourceFamilies []string `json:"sourceFamilies" doc:"Every family carrying the restriction."`
	Kind           string   `json:"kind" doc:"Open enumeration."`
	Group          string   `json:"group" doc:"Open enumeration."`
	Sign           *string  `json:"sign" nullable:"true" doc:"The sign's number in the road traffic regulations' catalogue; null when not published."`
	Value          *float64 `json:"value" nullable:"true"`
	Unit           *string  `json:"unit" nullable:"true"`
	PublishedText  *string  `json:"publishedText" nullable:"true" doc:"The publisher's own words, where it publishes them."`
	// The translations are additive.
	PublishedTextTranslation *MessageTranslation `json:"publishedTextTranslation,omitempty" doc:"publishedText in the language asked (lang), names as published: done, pending or none; absent when it is names and figures alone, when lang is German or not asked, and when the source may not be translated."`
	DaysTranslation          *MessageTranslation `json:"daysTranslation,omitempty" doc:"days in the language asked (lang), from ViaFrei's own table, no machine's (machine false); absent when lang is German or not asked, when days says anything but days and hours, and when the source may not be translated."`
	SignTranslations         []TranslatedText    `json:"signTranslations,omitempty" doc:"The additional signs that are words, not a sign's number, in the language asked (lang): original as it stands in additionalSigns. Absent when there is none, when lang is German or not asked, and when the source may not be translated."`
	AdditionalSigns          []string            `json:"additionalSigns" doc:"The additional signs' texts (exceptions); empty when none."`
	Times                    *string             `json:"times" nullable:"true"`
	Days                     *string             `json:"days" nullable:"true"`
	Street                   *string             `json:"street" nullable:"true"`
	Municipality             *string             `json:"municipality" nullable:"true"`
	Direction                *string             `json:"direction" nullable:"true"`
	Location                 Position            `json:"location" doc:"Its point nearest the position."`
	DistanceM                float64             `json:"distanceM"`
}

// RoadLorryPriority is a family's priority sections of one category.
type RoadLorryPriority struct {
	SourceFamily string   `json:"sourceFamily"`
	Category     *string  `json:"category" nullable:"true"`
	Segments     int      `json:"segments"`
	Routes       int      `json:"routes"`
	NearestM     float64  `json:"nearestM"`
	Streets      []string `json:"streets" doc:"The nearest sections' streets, where the network names them; empty when not."`
	VersionDate  *string  `json:"versionDate" nullable:"true" doc:"The network's release date, where it states one."`
}

// RoadLorryRead is a lorry family's last read.
type RoadLorryRead struct {
	SourceFamily string    `json:"sourceFamily"`
	ReadAt       time.Time `json:"readAt"`
}

// RoadLorryLongRoad is a road of the long-lorry network.
type RoadLorryLongRoad struct {
	Road         string  `json:"road"`
	SourceFamily string  `json:"sourceFamily"`
	Segments     int     `json:"segments"`
	NearestM     float64 `json:"nearestM"`
	Since        *int    `json:"since" nullable:"true" doc:"The year since which the road is permitted, where the source's list is of one year; null otherwise. The source's conditions are in meta.notesByFamily."`
}

// roadLorry is a's block of data.lorry in language.
func roadLorry(a features.PlaceLorryAnswer, language string) *RoadLorry {
	out := &RoadLorry{Networks: make([]RoadLorryNetwork, len(a.Facts.Networks)), LongRoads: make([]RoadLorryLongRoad, len(a.Facts.Long)),
		LongCreditedFamilies: a.LongCredited, Note: roads.LorryNote(language)}
	var dbs []string
	for i, n := range a.Facts.Networks {
		credited := a.Credited[i]
		by, named := lorryPublisher(credited)
		b := RoadLorryNetwork{Publisher: by, StreetsNamed: named, Network: n.Network, Covered: n.Covered, CoveredFamilies: nonNil(n.CoveredFamilies), CreditedFamilies: credited,
			OdblDatabases: roads.LorryODbLDatabases(credited), Kinds: make([]RoadLorryKind, len(n.Kinds)), Groups: make([]RoadLorryGroup, len(n.Groups)),
			Restrictions: make([]RoadLorryRestriction, len(n.Restrictions)), Priority: make([]RoadLorryPriority, len(n.Priority)), ReadDates: make([]RoadLorryRead, len(n.Reads))}
		for k, x := range n.Kinds {
			b.Kinds[k] = RoadLorryKind{Kind: x.Kind, Count: x.N, NearestM: x.NearestM}
		}
		for k, x := range n.Groups {
			b.Groups[k] = RoadLorryGroup{Group: x.Group, Count: x.N, Unnamed: x.Unnamed, SourceFamilies: nonNil(x.Families)}
		}
		for k, x := range n.Restrictions {
			b.Restrictions[k] = RoadLorryRestriction{ID: strconv.FormatInt(x.ID, 10), SourceFamily: x.Family, SourceFamilies: nonNil(x.Families), Kind: x.Kind, Group: x.Group,
				Sign: x.Sign, Value: x.Value, Unit: x.Unit, PublishedText: x.PublishedText, AdditionalSigns: nonNil(x.Exceptions), Times: x.Times, Days: x.Days,
				Street: x.Street, Municipality: x.Municipality, Direction: x.Direction, Location: Position{Lat: x.Lat, Lon: x.Lon}, DistanceM: x.DistanceM,
				PublishedTextTranslation: messageTranslation(x.PublishedTextTranslation), DaysTranslation: messageTranslation(x.DaysTranslation), SignTranslations: signTranslations(x.Signs)}
		}
		for k, x := range n.Priority {
			b.Priority[k] = RoadLorryPriority{SourceFamily: x.Family, Category: x.Category, Segments: x.Segments, Routes: x.Routes, NearestM: x.NearestM,
				Streets: nonNil(x.Streets), VersionDate: x.VersionDate}
		}
		for k, x := range n.Reads {
			b.ReadDates[k] = RoadLorryRead{SourceFamily: x.Family, ReadAt: x.ReadAt.UTC()}
		}
		for _, d := range b.OdblDatabases {
			if !slices.Contains(dbs, d) {
				dbs = append(dbs, d)
			}
		}
		out.Networks[i] = b
	}
	for i, l := range a.Facts.Long {
		out.LongRoads[i] = RoadLorryLongRoad{Since: sinceYear(l.Family), Road: l.Road, SourceFamily: l.Family, Segments: l.Segments, NearestM: l.NearestM}
	}
	if offer := roads.LorryODbLOffer(dbs, language); offer != "" {
		out.OdblOffer = &offer
	}
	return out
}

// permitFamilies are the permit families (roads.PermitFamilies) among
// fams, each once.
func permitFamilies(fams []provenance.Family) []string {
	names := make([]string, len(fams))
	for i, f := range fams {
		names[i] = f.Source.Family
	}
	return roads.PermitFamiliesOf(names)
}

// lorryPublisher is the name of the publishers of families, and whether one
// of them names the streets of its routes.
func lorryPublisher(families []string) (*string, bool) {
	var names []string
	named := false
	for _, f := range families {
		how := answers.Of(f)
		named = named || how.StreetsNamed
		if n := how.PublisherName; n != "" && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	return optional(strings.Join(names, ", ")), named
}

// sinceYear is the year the rows of family are in force since; nil when it
// states none.
func sinceYear(family string) *int {
	if y := answers.Of(family).SinceYear; y != 0 {
		return &y
	}
	return nil
}
