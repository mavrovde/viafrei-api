package httpapi

import (
	"context"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
)

// MotorwayRoadInput names one motorway of the road register.
type MotorwayRoadInput struct {
	Road string `path:"road" maxLength:"5" pattern:"^[Aa] ?[0-9]{1,3}$" example:"A3" doc:"The motorway, case-insensitive, with an optional space (A3, a 3), as getMotorwayConditions takes it."`
	road string
}

// Resolve reads the road into its canonical form.
func (in *MotorwayRoadInput) Resolve(huma.Context) []error {
	in.road = roads.Canonical(in.Road)
	return nil
}

const motorwayNotFoundDoc = "The operation is switched off on this instance (feature-disabled), or the road register holds no such motorway (not-found)."

// ------------------------------------------------------------------ timeline

// TimelineJam is a jam an hour of the timeline names.
type TimelineJam struct {
	Kind       string  `json:"kind" enum:"jam" doc:"What it is: the hourly ledger holds the road operator's jams alone."`
	Headline   string  `json:"headline" doc:"The jam's headline as the road operator published it, in German; or, with headlineBy viafrei, ViaFrei's own word."`
	HeadlineBy *string `json:"headlineBy,omitempty" enum:"viafrei" doc:"viafrei: the headline is ViaFrei's own word for a jam, never the road operator's: its headline carried a raw exchange-format code and is left out. Absent for the operator's own."`
	Subtitle   *string `json:"subtitle" nullable:"true" doc:"Its second line as published (the carriageway's direction); null when it has none."`

	HeadlineTranslation *MessageTranslation `json:"headlineTranslation,omitempty" doc:"The operator's headline in the language asked (lang), as descriptionTranslation: done, pending or none; absent when lang is German or not asked, or the source may not be translated."`
	SubtitleTranslation *MessageTranslation `json:"subtitleTranslation,omitempty" doc:"subtitle in the language asked (lang): the connecting words translated, every name as published; absent when it holds names alone too."`
}

// TimelineHour is one hour of today on a motorway.
type TimelineHour struct {
	Hour     int           `json:"hour" minimum:"0" maximum:"23" doc:"The hour's Berlin wall hour; on a day of a clock change one hour is repeated or left out."`
	Start    time.Time     `json:"start" format:"date-time" doc:"When the hour starts (UTC)."`
	Reached  bool          `json:"reached" doc:"Whether the hour has begun."`
	Observed bool          `json:"observed" doc:"Whether the road operator's listing of the road was observed in the hour: false is not observed, never no jam. Always false for an hour not reached."`
	Jams     int           `json:"jams" minimum:"0" doc:"How many jams the road operator listed on the road in the hour; 0 when not observed."`
	Items    []TimelineJam `json:"items" doc:"The jams listed, at most ten, in the ledger's order; jams says how many there were."`
}

// TimelineData is the answer of getMotorwayTimeline.
type TimelineData struct {
	Road  string         `json:"road" doc:"The motorway without spaces."`
	Day   string         `json:"day" format:"date" doc:"Today in Europe/Berlin."`
	Hours []TimelineHour `json:"hours" doc:"Every hour of the day from Berlin midnight, in order."`
}

// TimelineEnvelope is the enveloped answer of getMotorwayTimeline.
type TimelineEnvelope struct {
	Data  TimelineData `json:"data"`
	Meta  DataMeta     `json:"meta"`
	Links Links        `json:"links"`
}

// TimelineOutput is the response of getMotorwayTimeline.
type TimelineOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         TimelineEnvelope
}

func registerMotorwayTimeline(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Today's jams on a motorway, hour by hour"
	op.Description = "Every hour of today (Europe/Berlin) on one motorway, as the platform's motorway page draws its day from its hourly ledger of the road operator's jams: whether the hour has begun, whether the operator's listing was observed in it, and the jams it listed then. An hour not observed is no statement that the road was free. A key that may not read the road operator's events reads no hour. Needs the scope roads."
	featureResponses(api, &op, motorwayNotFoundDoc)
	huma.Register(api, op, func(ctx context.Context, in *MotorwayRoadInput) (*TimelineOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		a, err := s.features.MotorwayTimeline(ctx, principalFrom(ctx).Key, in.road)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		return &TimelineOutput{CacheControl: noStore, Body: TimelineEnvelope{
			Data: TimelineData{Road: a.Road, Day: a.Day, Hours: timelineHours(a.Hours)},
			Meta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Links: s.selfLink(ctx)}}, nil
	})
}

// timelineHours are a timeline's hours as answered.
func timelineHours(in []roads.TimelineHour) []TimelineHour {
	hours := make([]TimelineHour, len(in))
	for i, h := range in {
		items := make([]TimelineJam, len(h.Items))
		for k, j := range h.Items {
			items[k] = TimelineJam{Kind: string(roads.KindJam), Headline: j.Headline, HeadlineBy: optional(j.HeadlineBy), Subtitle: j.Subtitle,
				HeadlineTranslation: messageTranslation(j.HeadlineTranslation), SubtitleTranslation: messageTranslation(j.SubtitleTranslation)}
		}
		hours[i] = TimelineHour{Hour: h.Hour, Start: h.Start.UTC(), Reached: h.Reached, Observed: h.Observed, Jams: h.Jams, Items: items}
	}
	return hours
}

// StateTimelineData is the answer of getStateTimeline.
type StateTimelineData struct {
	State string         `json:"state" doc:"The Land's code."`
	Day   string         `json:"day" format:"date" doc:"Today in Europe/Berlin."`
	Hours []TimelineHour `json:"hours" doc:"Every hour of the day from Berlin midnight, in order. For a Land, observed is whether the road operator's listing of any motorway was observed in the hour, and the jams are those it listed whose point lies nearest to a Gemeinde centre of the Land."`
}

// StateTimelineEnvelope is the enveloped answer of getStateTimeline.
type StateTimelineEnvelope struct {
	Data  StateTimelineData `json:"data"`
	Meta  DataMeta          `json:"meta"`
	Links Links             `json:"links"`
}

// StateTimelineOutput is the response of getStateTimeline.
type StateTimelineOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         StateTimelineEnvelope
}

func registerStateTimeline(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Today's motorway jams in a Land, hour by hour"
	op.Description = "Every hour of today (Europe/Berlin) in one Land, as the site's Land page draws its day from the platform's hourly ledger of the road operator's motorway jams: whether the hour has begun, whether the operator's listing was observed in it, and the jams it listed then whose point lies nearest (within 20 km) to a Gemeinde centre of the Land (BKG). An hour not observed is no statement that the roads were free. A key that may not read the BKG gazetteer is refused (403 source-not-permitted); one that may not read the road operator's events reads no hour, that family named withheld in meta.warnings. Needs the scope roads."
	featureResponses(api, &op, featureOffDoc)
	huma.Register(api, op, func(ctx context.Context, in *StateInput) (*StateTimelineOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		a, err := s.features.StateTimeline(ctx, principalFrom(ctx).Key, in.State)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		return &StateTimelineOutput{CacheControl: noStore, Body: StateTimelineEnvelope{
			Data: StateTimelineData{State: a.Road, Day: a.Day, Hours: timelineHours(a.Hours)},
			Meta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Links: s.selfLink(ctx)}}, nil
	})
}

// ------------------------------------------------------------------- weather

// MotorwayStretch is the stretch of a motorway a warning covers.
type MotorwayStretch struct {
	From MotorwayJunction `json:"from" doc:"The first junction, in number order, at which a point of the road inside the warning's area lies (its nearest junction within 15 km)."`
	To   MotorwayJunction `json:"to" doc:"The last such junction; the same as from when the area holds the road at one junction."`
}

// MotorwayWarning is an official weather warning on a motorway.
type MotorwayWarning struct {
	Warning  WeatherWarning   `json:"warning" doc:"The warning, as getWeatherRisk states one; inForce is false for one that starts within the setting weather.motorway_lookahead (12 hours by default)."`
	Stretch  *MotorwayStretch `json:"stretch" doc:"The junctions the warning's area covers on the road; null when no point it holds lies within 15 km of a junction, or the key may not read the junctions' register."`
	Location *Position        `json:"location" doc:"The middle point of the road inside the warning's area, by location code, where the platform's page links the warning on its map."`
}

// MotorwayWeatherData is the answer of listMotorwayWeatherWarnings.
type MotorwayWeatherData struct {
	Road     string            `json:"road" doc:"The motorway without spaces."`
	Warnings []MotorwayWarning `json:"warnings" doc:"Worst first, then the earliest start, then id; at most 20."`
}

// MotorwayWeatherEnvelope is the enveloped answer of listMotorwayWeatherWarnings.
type MotorwayWeatherEnvelope struct {
	Data  MotorwayWeatherData `json:"data"`
	Meta  DataMeta            `json:"meta"`
	Links Links               `json:"links"`
}

// MotorwayWeatherOutput is the response of listMotorwayWeatherWarnings.
type MotorwayWeatherOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         MotorwayWeatherEnvelope
}

func registerMotorwayWeather(api huma.API, s *server, op huma.Operation) {
	op.Summary = "The weather warnings on a motorway"
	op.Description = "The official weather warnings on one motorway, as the platform's motorway page lists them on its weather card: each one in force, or starting within the setting weather.motorway_lookahead (12 hours by default), whose warning area holds a point of the road's location codes, worst first, at most 20, with the stretch of junctions it covers. With no warning the weather families the key may read stand in meta.freshness, so a quiet road is told from an unread one. Needs the scope weather."
	featureResponses(api, &op, motorwayNotFoundDoc)
	huma.Register(api, op, func(ctx context.Context, in *MotorwayRoadInput) (*MotorwayWeatherOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		a, err := s.features.MotorwayWeather(ctx, principalFrom(ctx).Key, in.road)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		plain := make([]weather.Warning, len(a.Warnings))
		for i, w := range a.Warnings {
			plain[i] = w.Warning
		}
		ws := weatherWarnings(plain, a.Meta.At)
		out := make([]MotorwayWarning, len(a.Warnings))
		for i, w := range a.Warnings {
			out[i] = MotorwayWarning{Warning: ws[i]}
			if w.From != nil {
				out[i].Stretch = &MotorwayStretch{From: motorwayJunction(*w.From), To: motorwayJunction(*w.To)}
			}
			if w.At != nil {
				p := position(*w.At)
				out[i].Location = &p
			}
		}
		return &MotorwayWeatherOutput{CacheControl: noStore, Body: MotorwayWeatherEnvelope{
			Data: MotorwayWeatherData{Road: a.Road, Warnings: out},
			Meta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Links: s.selfLink(ctx)}}, nil
	})
}

// motorwayJunction is the answer of one junction of a motorway.
func motorwayJunction(j roads.Junction) MotorwayJunction {
	return MotorwayJunction{ID: j.ID, Number: j.Number, Name: j.Name, Kind: j.Kind, State: j.State, Lat: j.Lat, Lon: j.Lon}
}

// -------------------------------------------------------------- road weather

// MotorwayRoadHour is one forecast hour of a road-weather station along a
// motorway.
type MotorwayRoadHour struct {
	RoadForecastHour
	AirTempC *float64 `json:"airTempC" nullable:"true" doc:"The forecast air temperature in degrees Celsius, as issued; null when not given."`
	RainMm   *float64 `json:"rainMm" nullable:"true" doc:"The forecast liquid precipitation of the hour in kg/m² (millimetres), as issued; null when not given."`
	SnowMm   *float64 `json:"snowMm" nullable:"true" doc:"The forecast snow of the hour in kg/m² (millimetres of water), as issued; null when not given."`
}

// MotorwayRoadStation is a road-weather station along a motorway.
type MotorwayRoadStation struct {
	ID             string             `json:"id" doc:"The issuer's station id."`
	Name           string             `json:"name" doc:"The issuer's station name."`
	SegmentType    *int               `json:"segmentType" nullable:"true" doc:"The issuer's road segment type of the station, as issued; null when not given."`
	PositionSource *string            `json:"positionSource" nullable:"true" doc:"How the issuer took the station's position, as issued; null when not given."`
	Location       Position           `json:"location"`
	DistanceM      int                `json:"distanceM" doc:"Distance from the nearest point of the road's location codes in metres, rounded."`
	Junction       *MotorwayJunction  `json:"junction" doc:"The junction nearest the station within 15 km, where the platform's page places it; null when none is, or the key may not read the junctions' register."`
	Hours          []MotorwayRoadHour `json:"hours" doc:"The forecast hours from an hour before the answer to 24 hours after, earliest first. The first whose validAt is not before the answer's minute is the current one; one is always listed."`
	SourceFamily   string             `json:"sourceFamily" doc:"The source family of the station; its attribution is in meta.attribution."`
	ForecastFamily string             `json:"forecastFamily" doc:"The source family of the forecast hours; its attribution is in meta.attribution."`
}

// MotorwayRoadWeatherData is the answer of listMotorwayRoadWeather.
type MotorwayRoadWeatherData struct {
	Road      string                `json:"road" doc:"The motorway without spaces."`
	RunAt     *time.Time            `json:"runAt" format:"date-time" doc:"When the newest forecast run read was made (UTC); null when no station is listed."`
	Stale     bool                  `json:"stale" doc:"True when that run is older than the setting weather.motorway_run_stale (4 hours by default): the platform's page shows it marked not current."`
	Available bool                  `json:"available" doc:"Whether the road-surface forecast is offered for this answer, as getWeatherRisk's roadForecastLoaded tells its two empty answers apart: with stations empty, true means no station along the road answers, false that the forecast is not offered (the key may not read it, its source was not checked within three of its cadences, or its newest run is older than the setting weather.motorway_run_unavailable, a day by default). True whenever a station is listed."`
	Stations  []MotorwayRoadStation `json:"stations" doc:"In the road's junction order, one placed at no junction last, then by name in German order; at most 12."`
}

// MotorwayRoadWeatherEnvelope is the enveloped answer of listMotorwayRoadWeather.
type MotorwayRoadWeatherEnvelope struct {
	Data  MotorwayRoadWeatherData `json:"data"`
	Meta  DataMeta                `json:"meta"`
	Links Links                   `json:"links"`
}

// MotorwayRoadWeatherOutput is the response of listMotorwayRoadWeather.
type MotorwayRoadWeatherOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         MotorwayRoadWeatherEnvelope
}

func registerMotorwayRoadWeather(api huma.API, s *server, op huma.Operation) {
	op.Summary = "The road-surface forecast along a motorway"
	op.Description = "The road-surface forecast at the road-weather stations along one motorway, as the platform's motorway page lists its road weather: the open stations within 1 km of a point of the road's location codes (the 60 lowest station ids), of those the 12 nearest the road, and of those the ones with a forecast hour not over, each with its hours. Nothing is listed when the newest run read is older than the setting weather.motorway_run_unavailable (a day by default), or the forecast has not been checked within three of its cadences; data.available is then false, and true when the forecast is offered and no station along the road answers. An empty list credits no family, as the page states nothing. Needs the scope weather."
	featureResponses(api, &op, motorwayNotFoundDoc)
	huma.Register(api, op, func(ctx context.Context, in *MotorwayRoadInput) (*MotorwayRoadWeatherOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		a, err := s.features.MotorwayRoadWeather(ctx, principalFrom(ctx).Key, in.road)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		out := make([]MotorwayRoadStation, len(a.Stations))
		for i, st := range a.Stations {
			hs := make([]MotorwayRoadHour, len(st.Hours))
			for j, h := range st.Hours {
				hs[j] = MotorwayRoadHour{RoadForecastHour: RoadForecastHour{ValidAt: h.ValidAt.UTC(), ValidAtLocal: local(h.ValidAt), RunAt: h.RunAt.UTC(),
					RoadCondition: h.Class, SurfaceTempC: h.SurfaceTempC}, AirTempC: h.AirTempC, RainMm: h.RainMm, SnowMm: h.SnowMm}
			}
			out[i] = MotorwayRoadStation{ID: st.ID, Name: st.Name, SegmentType: st.Segment, PositionSource: st.PositionSource,
				Location: position(st.Location), DistanceM: st.DistanceM, Hours: hs, SourceFamily: st.Family, ForecastFamily: st.ForecastFamily}
			if st.Junction != nil {
				j := motorwayJunction(*st.Junction)
				out[i].Junction = &j
			}
		}
		return &MotorwayRoadWeatherOutput{CacheControl: noStore, Body: MotorwayRoadWeatherEnvelope{
			Data: MotorwayRoadWeatherData{Road: a.Road, RunAt: utc(a.RunAt), Stale: a.Stale, Available: a.Available, Stations: out},
			Meta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Links: s.selfLink(ctx)}}, nil
	})
}

// ----------------------------------------------------------------- crossings

// MotorwayCrossingRoad is one motorway an interchange meets.
type MotorwayCrossingRoad struct {
	Road     string           `json:"road" doc:"The motorway that meets the road here, without spaces."`
	Junction MotorwayJunction `json:"junction" doc:"That motorway's own point of the interchange, as the location code list holds it: its id, number and name (empty when the list names it not) and its kind."`
	Lamp     *string          `json:"lamp" nullable:"true" enum:"green,amber,red" doc:"That motorway's lamp at its point now, as the platform's page of that motorway states it for that one junction: by the rules of listRoadConditions, over its situations whose position lies nearest that junction (within 15 km) and the official weather warnings whose area holds a point of that motorway placed at it, with the sight of the families read in that junction's Land. Null when its point is no named junction of that motorway, as the platform's card shows no lamp there."`
}

// MotorwayCrossing is one interchange or triangle of a motorway.
type MotorwayCrossing struct {
	Junction MotorwayJunction       `json:"junction" doc:"The interchange (Autobahnkreuz) or triangle (Autobahndreieck) of the road."`
	Km       *float64               `json:"km" nullable:"true" doc:"Its kilometre from the road's start, as the platform's motorway page measures it: along the location code list's points in road order, a gap between two pieces of the road not counted, a spur's junctions at the point it branches from; one decimal. Null when it lies on no piece of the road's line."`
	Roads    []MotorwayCrossingRoad `json:"roads" doc:"The motorways that meet it, by road."`
}

// MotorwayCrossingsMeta is the meta member of listMotorwayCrossings: a
// card's, and the motorways related to the road.
type MotorwayCrossingsMeta struct {
	CardMeta
	Related []AroundRelated `json:"related" doc:"The motorways related to the road that it does not cross (a spur, the road it branches off or begins on, a bridge across an interruption), as the platform's motorway page lists them after its crossings, by the rule and in the shape of getMotorwayAround's data.related: one per other motorway, by kind, then road, each with this road's junction there, the other's junction and its lamp. On every page, whatever the cursor; empty when none is."`
}

// MotorwayCrossingsEnvelope is the enveloped answer of listMotorwayCrossings.
type MotorwayCrossingsEnvelope struct {
	Data  []MotorwayCrossing    `json:"data" doc:"In road order."`
	Meta  MotorwayCrossingsMeta `json:"meta"`
	Links Links                 `json:"links"`
}

// MotorwayCrossingsOutput is the response of listMotorwayCrossings.
type MotorwayCrossingsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         MotorwayCrossingsEnvelope
}

func registerMotorwayCrossings(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Where a motorway meets other motorways"
	op.Description = "The interchanges and triangles of one motorway, as the platform's motorway page lists them on its crossings card: in road order with each one's kilometre, each with the motorways that meet it there (an interchange or triangle point of another motorway of the same name within 3 km, or any within 200 m), each at its own point of the interchange with its lamp there now. The card is read from the location code list (BASt): a key that may not read it is refused (source-not-permitted). Credited are the list when an interchange is listed and, when a lamp is judged, the roads and weather families the lamps read. meta.related lists the motorways related to the road that it does not cross (the road a spur begins on among them), as getMotorwayAround's data.related does, on every page. Needs the scope roads."
	featureResponses(api, &op, motorwayNotFoundDoc)
	cardResponses(api, &op)
	huma.Register(api, op, func(ctx context.Context, in *MotorwayCardInput) (*MotorwayCrossingsOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		a, err := s.features.MotorwayCrossings(ctx, principalFrom(ctx).Key, in.road)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		from, to, page, err := pageCard(ctx, len(a.Crossings), a.Meta.Families, in.CardPageQuery)
		if err != nil {
			return nil, err
		}
		out := make([]MotorwayCrossing, to-from)
		for i, c := range a.Crossings[from:to] {
			out[i] = MotorwayCrossing{Junction: motorwayJunction(c.Junction), Km: c.Km, Roads: make([]MotorwayCrossingRoad, len(c.Roads))}
			for k, o := range c.Roads {
				out[i].Roads[k] = MotorwayCrossingRoad{Road: o.Road, Junction: motorwayJunction(o.At)}
				if o.Lamp != nil {
					l := string(*o.Lamp)
					out[i].Roads[k].Lamp = &l
				}
			}
		}
		return &MotorwayCrossingsOutput{CacheControl: noStore, Body: MotorwayCrossingsEnvelope{Data: out,
			Meta: MotorwayCrossingsMeta{CardMeta: CardMeta{DataMeta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Page: page},
				Related: aroundRelated(a.Related)}, Links: s.selfLink(ctx)}}, nil
	})
}
