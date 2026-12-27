package httpapi

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
)

// NowInput is the input of getGermanyNow.
type NowInput struct {
	Needs []string `query:"needs" enum:"punctuality,station,reports,jams" doc:"The tiles to answer, comma-separated. Default: every tile."`
}

// NowSeen is the newest figure behind a tile or an area.
type NowSeen struct {
	At          *time.Time `json:"at" nullable:"true" doc:"When the figure was last seen current (UTC); null when never."`
	AgeS        *int64     `json:"ageS" nullable:"true" doc:"The figure's age in whole seconds when the tiles were read; null when at is. That read may lie before meta.generatedAt, so meta.generatedAt minus at can be more."`
	StaleAfterS int64      `json:"staleAfterS" doc:"The age above which the figure is stale."`
	Stale       bool       `json:"stale" doc:"True when ageS is above staleAfterS, or at is null: show the value with its age and the stale mark, never as current."`
}

// NowArea is one area of the punctuality tile.
type NowArea struct {
	Code            string   `json:"code" doc:"A Land's two-digit key, a Kreis's five-digit key."`
	Name            *string  `json:"name" nullable:"true" doc:"A city's name as the gazetteer spells it; null for a Land, which the site names."`
	Observed        int      `json:"observed" doc:"Trips observed."`
	Late            int      `json:"late"`
	SharePct        int      `json:"sharePct" doc:"Whole percent of the observed trips that were late."`
	Skipped         int      `json:"skipped" doc:"Trips with a cancelled stop."`
	TypicalDelayMin *int     `json:"typicalDelayMin" nullable:"true" doc:"The median of each trip's worst delay, whole minutes; null when no trip carried a delay."`
	Stops           int      `json:"stops"`
	Untimed         int      `json:"untimed" doc:"Trips left out because their timetable gives every stop one time."`
	Withheld        *string  `json:"withheld" nullable:"true" enum:"untimed,implausible" doc:"Why the share is not shown; null when it is."`
	Seen            *NowSeen `json:"seen" doc:"A Land's newest observation; null for a city."`
	Slug            *string  `json:"slug" nullable:"true" doc:"A city's place page slug; null for a Land."`
}

// NowPunctuality are the punctuality tile's figures.
type NowPunctuality struct {
	WindowMinutes int       `json:"windowMinutes"`
	Reporting     int       `json:"reporting" doc:"Länder that reported a trip."`
	Trips         *int      `json:"trips" nullable:"true" doc:"Distinct trips observed nationwide (a trip crossing a border once); null when unknown, never a sum of the Länder."`
	Stops         int       `json:"stops"`
	Lands         []NowArea `json:"lands" doc:"All sixteen Länder in key order, one with nothing reported included with zeros."`
	Cities        []NowArea `json:"cities" doc:"The three kreisfreie Städte with the most observed trips."`
}

// NowMainStation is one main station of the station tile.
type NowMainStation struct {
	Dhid            string  `json:"dhid"`
	Name            string  `json:"name"`
	Observed        int     `json:"observed"`
	Late            int     `json:"late"`
	SharePct        int     `json:"sharePct"`
	Skipped         int     `json:"skipped"`
	TypicalDelayMin *int    `json:"typicalDelayMin" nullable:"true"`
	Untimed         int     `json:"untimed"`
	StopsKnown      int     `json:"stopsKnown" doc:"Timetable stops the station resolves to; 0: the timetable holds none of its ids."`
	Withheld        *string `json:"withheld" nullable:"true" enum:"untimed,implausible"`
	Slug            *string `json:"slug" nullable:"true" doc:"The station page's slug on the site; null when the station has no page."`
}

// NowStations are the station tile's figures.
type NowStations struct {
	WindowMinutes int              `json:"windowMinutes"`
	Reporting     int              `json:"reporting"`
	Stations      []NowMainStation `json:"stations" doc:"All eight, by the cities' population."`
}

// PunctualityTile is the punctuality topic's tile.
type PunctualityTile struct {
	Outcome        string          `json:"outcome" enum:"ok,empty,unavailable,timeout,withheld" doc:"ok: it has figures; empty: it was read and holds nothing to state (the site says so in words, never as 0); unavailable: its read failed; timeout: its read missed its deadline; withheld: the licence gate left nothing it may state. The other tiles answer either way."`
	CadenceSeconds int64           `json:"cadenceSeconds" doc:"How often the tile's figure can change, in seconds: the interval the site asks it again in."`
	Seen           NowSeen         `json:"seen" doc:"The newest figure behind the tile."`
	Sources        []string        `json:"sources" doc:"The source families the tile credits, in the order the site shows their lines; each has its attribution in meta.attribution, with the conditions its licence attaches."`
	MissingSources []string        `json:"missingSources" doc:"The source families the key may read that the tile asked and that did not answer; the figures leave them out. One the key may not read is never named: meta.warnings says withheld."`
	Figures        *NowPunctuality `json:"figures,omitempty" doc:"Present when the outcome is ok."`
}

// StationTile is the station topic's tile.
type StationTile struct {
	Outcome        string       `json:"outcome" enum:"ok,empty,unavailable,timeout,withheld" doc:"ok: it has figures; empty: it was read and holds nothing to state (the site says so in words, never as 0); unavailable: its read failed; timeout: its read missed its deadline; withheld: the licence gate left nothing it may state. The other tiles answer either way."`
	CadenceSeconds int64        `json:"cadenceSeconds" doc:"How often the tile's figure can change, in seconds: the interval the site asks it again in."`
	Seen           NowSeen      `json:"seen" doc:"The newest figure behind the tile."`
	Sources        []string     `json:"sources" doc:"The source families the tile credits, in the order the site shows their lines; each has its attribution in meta.attribution, with the conditions its licence attaches."`
	MissingSources []string     `json:"missingSources" doc:"The source families the key may read that the tile asked and that did not answer; the figures leave them out. One the key may not read is never named: meta.warnings says withheld."`
	Figures        *NowStations `json:"figures,omitempty" doc:"Present when the outcome is ok."`
}

// NowDirection is the carriageway a report's publisher states.
type NowDirection struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// NowPlace is where a report is, in words.
type NowPlace struct {
	Kind string  `json:"kind" enum:"section,note,junction,none" doc:"section: the stretch the publisher names (text); note: the publisher's second line (text); junction: the nearest named junction of the road (name, metres); none: no place, and why."`
	Text *string `json:"text" nullable:"true"`
	// TextTranslation is additive.
	TextTranslation *MessageTranslation `json:"textTranslation,omitempty" doc:"text in the language asked (lang), names as published: done, pending or none; absent when lang is German or not asked, or when a source that wrote or carries it may not be translated."`
	Name            *string             `json:"name" nullable:"true"`
	Metres          *int                `json:"metres" nullable:"true"`
	Why             *string             `json:"why" nullable:"true" enum:"no_coordinates,no_place_nearby,lookup_unavailable,gazetteer_not_loaded,gazetteer_not_attributable" doc:"For kind none: the publisher sent no point; no named junction is near; the lookup failed; no gazetteer is loaded; the publisher's licence does not let a junction name stand beside its report."`
	ExitSlugs       []*string           `json:"exitSlugs" doc:"One per named end of the place, in the order its text names them (section: each end; note and junction: the one junction): the motorway exit page's path segment, null when no junction of that name on the road has one. Empty when the location-code list is not among the key's families."`
}

// NowReport is one ranked report.
type NowReport struct {
	Rank int     `json:"rank" doc:"Its place in the ranking, 1 first."`
	Kind string  `json:"kind" doc:"The situation kind: closure, accident, jam, roadworks, restriction, warning, other. Open enumeration."`
	What *string `json:"what" nullable:"true" doc:"What is happening, in the publisher's words with its internal references taken out; null when the title says nothing beyond the road."`
	// WhatTranslation and WhereRawTranslation are additive.
	WhatTranslation     *MessageTranslation `json:"whatTranslation,omitempty" doc:"what in the language asked (lang), names as published: done, pending or none; absent when lang is German or not asked, or when a source that wrote or carries it may not be translated. whatVerbatim has none: it is the publisher's own title."`
	WhereRawTranslation *MessageTranslation `json:"whereRawTranslation,omitempty" doc:"whereRaw in the language asked (lang), names as published: done, pending or none; absent when it is names alone, when lang is German or not asked, or when a source that wrote or carries it may not be translated."`
	WhatVerbatim        string              `json:"whatVerbatim" doc:"The publisher's title exactly as it arrived; empty when it gives none, or when left out (a text that carries a raw exchange-format code and may not be changed is left out as a whole): kind says what the report is."`
	Road                *string             `json:"road" nullable:"true" example:"A9"`
	Place               NowPlace            `json:"place"`
	Direction           *NowDirection       `json:"direction" doc:"The direction the publisher states; null when none."`
	WhereRaw            *string             `json:"whereRaw" nullable:"true" doc:"Where, in the publisher's raw words (its extent or referents); null when none."`
	Since               *time.Time          `json:"since" nullable:"true"`
	Until               *time.Time          `json:"until" nullable:"true"`
	DelaySeconds        *int                `json:"delaySeconds" nullable:"true" doc:"The delay the publisher states, in seconds; null when none."`
	Seen                NowSeen             `json:"seen" doc:"When the report was last seen current: the freshness of the claim, not of the event."`
	SourceFamily        string              `json:"sourceFamily"`
	AlsoSourceFamilies  []string            `json:"alsoSourceFamilies" doc:"The other families that publish the same event, credited beside sourceFamily."`
	Location            *NowPoint           `json:"location" doc:"Where it is; null when the publisher sends no point."`
	PositionApproximate bool                `json:"positionApproximate,omitempty" doc:"true when location is the point of the location code (TMC) the publisher gives, not a place it states: the position is approximate. Absent otherwise. Additive."`
}

// NowPoint is a report's point.
type NowPoint struct {
	Lat float64 `json:"lat" minimum:"-90" maximum:"90" doc:"Latitude in decimal degrees."`
	Lon float64 `json:"lon" minimum:"-180" maximum:"180" doc:"Longitude in decimal degrees."`
}

// NowReports are the reports tile's figures.
type NowReports struct {
	Items []NowReport `json:"items" doc:"The ranked reports, at most ten, at most two per road."`
}

// ReportsTile is the reports topic's tile.
type ReportsTile struct {
	Outcome        string      `json:"outcome" enum:"ok,empty,unavailable,timeout,withheld" doc:"ok: it has figures; empty: it was read and holds nothing to state (the site says so in words, never as 0); unavailable: its read failed; timeout: its read missed its deadline; withheld: the licence gate left nothing it may state. The other tiles answer either way."`
	CadenceSeconds int64       `json:"cadenceSeconds" doc:"How often the tile's figure can change, in seconds: the interval the site asks it again in."`
	Seen           NowSeen     `json:"seen" doc:"The newest figure behind the tile."`
	Sources        []string    `json:"sources" doc:"The source families the tile credits, in the order the site shows their lines; each has its attribution in meta.attribution, with the conditions its licence attaches."`
	MissingSources []string    `json:"missingSources" doc:"The source families the key may read that the tile asked and that did not answer; the figures leave them out. One the key may not read is never named: meta.warnings says withheld."`
	Figures        *NowReports `json:"figures,omitempty" doc:"Present when the outcome is ok."`
}

// NowJamCity is one city's jam count.
type NowJamCity struct {
	Key     string  `json:"key" doc:"berlin, hamburg, muenchen, koeln, frankfurt, duesseldorf, stuttgart, leipzig, dortmund, essen."`
	PlaceID *string `json:"placeId" nullable:"true" doc:"The city's place, whose page its name links to; null when the gazetteer holds none or its terms do not give it to the key."`
	Count   int     `json:"count" doc:"The jams reported within the radius of the city's point: one jam can count in two cities."`
}

// NowJam is one of the longest jams.
type NowJam struct {
	City               string   `json:"city" doc:"The key of the city it is nearest to."`
	Origin             string   `json:"origin" enum:"police,autobahn" doc:"police: a police traffic message; autobahn: a road operator jam warning no police message tells."`
	SourceFamily       string   `json:"sourceFamily"`
	AlsoSourceFamilies []string `json:"alsoSourceFamilies" doc:"The other families that carry the same message, credited beside sourceFamily."`
	Roads              []string `json:"roads" doc:"The motorway or federal road numbers the message opens with; the warning's road."`
	Where              string   `json:"where" doc:"Where, in the publisher's own words: the message's lines joined, or the warning's title and second line."`
	Text               *string  `json:"text" nullable:"true" doc:"The police message as published; null for a road operator warning."`
	// TextTranslation is additive.
	TextTranslation *MessageTranslation `json:"textTranslation,omitempty" doc:"text in the language asked (lang), names as published: done, pending or none; absent when lang is German or not asked, or when a source that wrote or carries it may not be translated. where is the message's own lines joined, so this is its translation too."`
	Since           *time.Time          `json:"since" nullable:"true"`
	DistanceM       int                 `json:"distanceM" doc:"From the city's point."`
	Direction       *string             `json:"direction" nullable:"true" doc:"The direction the message's first line states."`
	QueueKm         *float64            `json:"queueKm" nullable:"true" doc:"The queue the message states, in kilometres; null when it states none."`
	DelaySeconds    *int                `json:"delaySeconds" nullable:"true" doc:"The road operator's delay for this jam, its own warning's or its twin's."`
	JamType         *string             `json:"jamType" nullable:"true" doc:"The publisher's jam type. Open enumeration."`
}

// NowJams are the jams tile's figures.
type NowJams struct {
	Current  bool         `json:"current" doc:"The nationwide police source was checked inside its window; false is never an all-clear, and then cities and longest are empty."`
	RadiusKm float64      `json:"radiusKm"`
	RVWD     bool         `json:"rvwd" doc:"True when the Baden-Württemberg police source was asked: its note rides with its line."`
	Cities   []NowJamCity `json:"cities" doc:"The ten largest cities, by population."`
	Longest  []NowJam     `json:"longest" doc:"The longest jams, each once under its nearest city: the longest queue first, then the longer delay, then the nearer."`
}

// JamsTile is the jams topic's tile.
type JamsTile struct {
	Outcome        string   `json:"outcome" enum:"ok,empty,unavailable,timeout,withheld" doc:"ok: it has figures; empty: it was read and holds nothing to state (the site says so in words, never as 0); unavailable: its read failed; timeout: its read missed its deadline; withheld: the licence gate left nothing it may state. The other tiles answer either way."`
	CadenceSeconds int64    `json:"cadenceSeconds" doc:"How often the tile's figure can change, in seconds: the interval the site asks it again in."`
	Seen           NowSeen  `json:"seen" doc:"The newest figure behind the tile."`
	Sources        []string `json:"sources" doc:"The source families the tile credits, in the order the site shows their lines; each has its attribution in meta.attribution, with the conditions its licence attaches."`
	MissingSources []string `json:"missingSources" doc:"The source families the key may read that the tile asked and that did not answer; the figures leave them out. One the key may not read is never named: meta.warnings says withheld."`
	Figures        *NowJams `json:"figures,omitempty" doc:"Present when the outcome is ok."`
}

// NowTopics are the asked topics' tiles.
type NowTopics struct {
	Punctuality *PunctualityTile `json:"punctuality,omitempty"`
	Station     *StationTile     `json:"station,omitempty"`
	Reports     *ReportsTile     `json:"reports,omitempty"`
	Jams        *JamsTile        `json:"jams,omitempty"`
}

// GermanyNowData is the data member of getGermanyNow.
type GermanyNowData struct {
	Topics NowTopics `json:"topics" doc:"Each asked topic's part."`
}

// GermanyNowEnvelope is the enveloped answer of getGermanyNow.
type GermanyNowEnvelope struct {
	Data  GermanyNowData `json:"data"`
	Meta  DataMeta       `json:"meta"`
	Links Links          `json:"links"`
}

// GermanyNowOutput is the response of getGermanyNow.
type GermanyNowOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         GermanyNowEnvelope
}

func registerGermanyNow(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Germany now: the live tiles of the site's home"
	op.Description = "Germany now in one answer, in codes and numbers: per topic regional public-transport punctuality (all sixteen Länder, the three cities with the most observed trips) and the eight main stations' punctuality, over the last 30 minutes of the realtime trip reports; and the ten road reports in force ranked as the site ranks them (closures, accidents, long jams, roadworks, jams, restrictions, warnings, then the longer delay and the newer start; one event published twice once, at most two a road), each with where it is in words and the exit pages of the junctions it names; and the jams reported now within 25 km of the ten largest cities, each city's count and the longest jams, counted only while the nationwide police source is current. Each tile is read on its own: one whose read fails or whose families are withheld says so in its outcome, and the others answer. Needs the scope site."
	featureResponses(api, &op, featureOffDoc)
	huma.Register(api, op, func(ctx context.Context, in *NowInput) (*GermanyNowOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		var topics []now.Topic
		for _, t := range now.Topics {
			if len(in.Needs) == 0 || slices.Contains(in.Needs, string(t)) {
				topics = append(topics, t)
			}
		}
		a, err := s.features.Now(ctx, principalFrom(ctx).Key, topics)
		if errors.Is(err, features.ErrScopeDenied) {
			return nil, newProblem(ctx, SlugScopeDenied, "The key's plan does not include the scope site.", 0)
		}
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		at := a.Meta.At
		var data GermanyNowData
		for _, t := range a.Tiles {
			seen := nowSeen(t.Seen, at)
			cadence := int64(t.Cadence / time.Second)
			nowCacheNotes(ctx, t, at)
			switch t.Topic {
			case now.Punctuality:
				tile := &PunctualityTile{Outcome: string(t.Outcome), CadenceSeconds: cadence, Seen: seen, Sources: t.Sources, MissingSources: t.Missing}
				if t.Outcome == now.OutcomeOK && t.Punctuality != nil {
					tile.Figures = nowPunctuality(*t.Punctuality, at)
				}
				data.Topics.Punctuality = tile
			case now.Station:
				tile := &StationTile{Outcome: string(t.Outcome), CadenceSeconds: cadence, Seen: seen, Sources: t.Sources, MissingSources: t.Missing}
				if t.Outcome == now.OutcomeOK && t.Stations != nil {
					tile.Figures = nowStations(*t.Stations)
				}
				data.Topics.Station = tile
			case now.Reports:
				tile := &ReportsTile{Outcome: string(t.Outcome), CadenceSeconds: cadence, Seen: seen, Sources: t.Sources, MissingSources: t.Missing}
				if t.Outcome == now.OutcomeOK && t.Reports != nil {
					tile.Figures = nowReports(*t.Reports, at)
				}
				data.Topics.Reports = tile
			case now.Jams:
				tile := &JamsTile{Outcome: string(t.Outcome), CadenceSeconds: cadence, Seen: seen, Sources: t.Sources, MissingSources: t.Missing}
				if t.Outcome == now.OutcomeOK && t.Jams != nil {
					tile.Figures = nowJams(*t.Jams)
				}
				data.Topics.Jams = tile
			}
		}
		// The answer is kept no longer than its quickest tile asks again
		// (nowCacheNotes), and not at all with a tile whose read failed.
		return &GermanyNowOutput{CacheControl: noStore, Body: GermanyNowEnvelope{
			Data:  data,
			Meta:  s.answerMeta(ctx, a.Meta),
			Links: s.selfLink(ctx),
		}}, nil
	})
}

// nowCacheNotes bounds the cached answer by tile t: it is served no longer
// than the tile's cadence after at, the interval the site asks it again in,
// and the tile's figure turns stale with the clock alone; a tile whose read
// failed or missed its deadline leaves the answer unstored, as that may
// pass.
func nowCacheNotes(ctx context.Context, t features.NowTile, at time.Time) {
	if t.Cadence > 0 {
		noteBound(ctx, at.Add(t.Cadence))
	}
	if !t.Seen.At.IsZero() && t.Seen.StaleAfter > 0 {
		if staleAt := t.Seen.At.Add(t.Seen.StaleAfter); staleAt.After(at) {
			noteChangesAt(ctx, staleAt)
		}
	}
	if t.Outcome == now.OutcomeUnavailable || t.Outcome == now.OutcomeTimeout {
		noteDegraded(ctx)
	}
}

// nowSeen is a figure's age at the answer's instant.
func nowSeen(seen now.Seen, at time.Time) NowSeen {
	out := NowSeen{StaleAfterS: int64(seen.StaleAfter / time.Second), Stale: seen.Stale(at)}
	if !seen.At.IsZero() {
		t := seen.At.UTC()
		age := int64(at.Sub(t) / time.Second)
		out.At, out.AgeS = &t, &age
	}
	return out
}

func withheldOf(w string) *string {
	if w == "" {
		return nil
	}
	return &w
}

func nowPunctuality(p now.PunctualityFigures, at time.Time) *NowPunctuality {
	area := func(a now.Area) NowArea {
		out := NowArea{Code: a.Code, Name: a.Name, Observed: a.Observed, Late: a.Late, SharePct: a.SharePct, Skipped: a.Skipped,
			TypicalDelayMin: a.TypicalDelayMin, Stops: a.Stops, Untimed: a.Untimed, Withheld: withheldOf(a.Withheld), Slug: a.Slug}
		if a.Seen != nil {
			s := nowSeen(*a.Seen, at)
			out.Seen = &s
		}
		return out
	}
	out := &NowPunctuality{WindowMinutes: now.WindowMinutes, Reporting: p.Reporting, Trips: p.Trips, Stops: p.Stops,
		Lands: make([]NowArea, 0, len(p.Lands)), Cities: make([]NowArea, 0, len(p.Cities))}
	for _, a := range p.Lands {
		out.Lands = append(out.Lands, area(a))
	}
	for _, a := range p.Cities {
		out.Cities = append(out.Cities, area(a))
	}
	return out
}

func nowStations(st now.StationFigures) *NowStations {
	out := &NowStations{WindowMinutes: now.WindowMinutes, Reporting: st.Reporting, Stations: make([]NowMainStation, 0, len(st.Stations))}
	for _, m := range st.Stations {
		out.Stations = append(out.Stations, NowMainStation{Dhid: m.Dhid, Name: m.Name, Observed: m.Observed, Late: m.Late, SharePct: m.SharePct,
			Skipped: m.Skipped, TypicalDelayMin: m.TypicalDelayMin, Untimed: m.Untimed, StopsKnown: m.StopsKnown, Withheld: withheldOf(m.Withheld), Slug: m.Slug})
	}
	return out
}

func nowReports(f now.ReportsFigures, at time.Time) *NowReports {
	out := &NowReports{Items: make([]NowReport, 0, len(f.Items))}
	for _, r := range f.Items {
		item := NowReport{Rank: r.Rank, Kind: r.Kind, What: r.What, WhatTranslation: messageTranslation(r.WhatTranslation), WhereRawTranslation: messageTranslation(r.WhereTranslation), WhatVerbatim: r.WhatVerbatim, Road: r.Road,
			Place:    NowPlace{Kind: r.Place.Kind, Text: r.Place.Text, TextTranslation: messageTranslation(r.Place.TextTranslation), Name: r.Place.Name, Metres: r.Place.Metres, Why: r.Place.Why, ExitSlugs: r.Place.ExitSlugs},
			WhereRaw: r.WhereRaw, Since: utcOf(r.Since), Until: utcOf(r.Until), DelaySeconds: r.DelayS, Seen: nowSeen(r.Seen, at),
			SourceFamily: r.Family, AlsoSourceFamilies: r.Also}
		if r.Direction != nil {
			item.Direction = &NowDirection{From: r.Direction.From, To: r.Direction.To}
		}
		if r.Lat != nil && r.Lon != nil {
			item.Location, item.PositionApproximate = &NowPoint{Lat: *r.Lat, Lon: *r.Lon}, r.ByCode
		}
		out.Items = append(out.Items, item)
	}
	return out
}

func utcOf(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func nowJams(f now.JamsFigures) *NowJams {
	out := &NowJams{Current: f.Current, RadiusKm: now.JamRadiusM / 1000.0, RVWD: f.RVWD,
		Cities: make([]NowJamCity, 0, len(f.Cities)), Longest: make([]NowJam, 0, len(f.Longest))}
	for _, c := range f.Cities {
		out.Cities = append(out.Cities, NowJamCity{Key: c.Key, PlaceID: c.PlaceID, Count: c.Count})
	}
	for _, j := range f.Longest {
		l := j.Line
		origin := "autobahn"
		if l.Police {
			origin = "police"
		}
		also := l.Also
		if also == nil {
			also = []string{}
		}
		out.Longest = append(out.Longest, NowJam{City: j.City, Origin: origin, SourceFamily: l.Family, AlsoSourceFamilies: also, Roads: l.Roads,
			Where: l.Where, Text: l.Text, TextTranslation: messageTranslation(l.TextTranslation), Since: utcOf(l.Since), DistanceM: l.DistanceM, Direction: l.Direction, QueueKm: l.QueueKm,
			DelaySeconds: l.DelayS, JamType: l.JamType})
	}
	return out
}
