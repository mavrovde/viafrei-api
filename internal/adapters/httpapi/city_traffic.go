package httpapi

import (
	"cmp"
	"context"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// CityTrafficInput is the input of listCityTraffic.
type CityTrafficInput struct {
	AtPosition
	RadiusM int `query:"radius_m" minimum:"100" maximum:"3000" doc:"How far from the position, in metres, the street segments are counted and listed (100 to 3000). Default roads.city_state_radius_m, 2000. The counting sites have a radius of their own, roads.city_count_radius_m."`
	Limit   int `query:"limit" minimum:"1" maximum:"50" doc:"Most segments that are not flowing listed per source, nearest first (1 to 50). Default roads.city_state_limit, 10. The counts cover every segment in the radius."`
}

// CityTrafficLevel is how many segments of a source's newest listing within
// the radius have one state.
type CityTrafficLevel struct {
	Level string `json:"level" enum:"free,heavy,congested,standstill,unknown" doc:"The state as one of five: free, heavy (dense, not a jam), congested and standstill (a jam), unknown (the publisher says it cannot be measured now). Open enumeration; treat an unknown value as other."`
	Word  string `json:"word" doc:"The publisher's own word for the state, verbatim in German."`
	Count int    `json:"count" minimum:"1"`
}

// CityTrafficSegment is one street segment that is not flowing.
type CityTrafficSegment struct {
	ID              string     `json:"id" doc:"The segment's id, stable while the publisher keeps the segment."`
	Level           string     `json:"level" enum:"heavy,congested,standstill" doc:"Open enumeration; treat an unknown value as other."`
	Word            string     `json:"word" doc:"The publisher's own word for the state, verbatim in German."`
	SpeedKmh        *int       `json:"speed" nullable:"true" doc:"The measured speed in km/h; null where the publisher states none."`
	Since           *time.Time `json:"since" nullable:"true" doc:"Since when the segment has this state without a break, by the readings held; null when not known."`
	Street          *string    `json:"street" nullable:"true" doc:"The street's name; null where the publisher names none: the segment is then placed by streetClass and location alone, never by a name taken from another source."`
	StreetClass     *string    `json:"streetClass" nullable:"true" doc:"The publisher's class of the street, verbatim in German (Hauptverkehrsstraße); null when not published, or when the publisher says it is not known."`
	StreetClassCode *string    `json:"streetClassCode" nullable:"true" enum:"motorway,main_road,connecting_road,residents_road" doc:"streetClass as a code; null when it is null, or a word without a code. Open enumeration."`
	Location        Position   `json:"location" doc:"The segment's point nearest the asked position."`
	DistanceM       int        `json:"distanceM"`
}

// CityTrafficState is one source's measured state around the position.
type CityTrafficState struct {
	SourceFamily string               `json:"sourceFamily" doc:"The source family; its credit is in meta.attribution."`
	MeasuredAt   time.Time            `json:"measuredUtc" doc:"When the publisher measured the state, by its own stamp (UTC)."`
	MeasuredHere string               `json:"measuredLocal" format:"date-time" doc:"measuredUtc in Europe/Berlin."`
	ListsAll     bool                 `json:"listsAll" doc:"True when the source lists every segment it measures. False when it lists only those that are not flowing: a segment it does not list is then flowing or not measured, and no count of free segments is given."`
	Counts       []CityTrafficLevel   `json:"counts" doc:"The segments listed within the radius by state, the most frequent first. Empty when the source measures the streets here and lists none now."`
	NotFlowing   int                  `json:"notFlowing" minimum:"0" doc:"The segments within the radius that are heavy, congested or at a standstill, before the limit."`
	Segments     []CityTrafficSegment `json:"segments" doc:"The nearest of them, at most the limit."`
}

// CityCountDirection is one direction of a cross-section.
type CityCountDirection struct {
	Direction     *string `json:"direction" nullable:"true" doc:"The direction in the publisher's words (Nord nach Süd), verbatim in German; null when not published."`
	DirectionCode *string `json:"directionCode" nullable:"true" enum:"north,northeast,east,southeast,south,southwest,west,northwest" doc:"The compass direction the traffic heads to, read from direction (Nord nach Süd: south); null when direction is null, or in words without a code."`
	Towards       *string `json:"towards" nullable:"true" doc:"Where it leads, in the publisher's words; null when not published."`
	Vehicles      *int    `json:"vehicles" nullable:"true" minimum:"0" doc:"The vehicles counted in the interval; null without a count."`
	Heavy         *int    `json:"heavyVehicles" nullable:"true" minimum:"0" doc:"The lorries and buses among them; null when not counted apart."`
	UsualVehicles *int    `json:"usualVehicles" nullable:"true" minimum:"0" doc:"The usual count of the direction, on the basis usual states; null without one."`
}

// CityCountUsual is the usual count of a cross-section and what it rests on.
type CityCountUsual struct {
	Vehicles *int    `json:"vehicles" nullable:"true" minimum:"0" doc:"The usual count over the whole cross-section; null when only its directions have one."`
	Basis    string  `json:"basis" enum:"recorded_counts,monthly_profile" doc:"recorded_counts: the median of the counts of the same interval on earlier days of the same kind (days, firstDay, lastDay). monthly_profile: the publisher's archive of one month, the median of that hour over the month's days of the same kind (month, days). Open enumeration."`
	DayKind  string  `json:"dayKind" enum:"workday,saturday,sunday_holiday" doc:"The kind of day it is the usual count of: Monday to Friday, Saturday, or a Sunday or public holiday."`
	Holidays string  `json:"holidays" enum:"land,nationwide" doc:"Which public holidays dayKind knows: land = every one of the Land, nationwide = those of all Germany and only some of the Land's own: another holiday of that Land counts as an ordinary day."`
	From     string  `json:"fromTime" example:"07:15" doc:"The interval's start, local time."`
	To       string  `json:"toTime" example:"07:30" doc:"The interval's end, local time."`
	Days     int     `json:"days" minimum:"1" doc:"How many days it is the median of (the fewest of its sites')."`
	Month    *string `json:"month" nullable:"true" example:"2025-06" doc:"With monthly_profile: the month measured; null otherwise."`
	FirstDay *string `json:"firstDay" nullable:"true" format:"date" doc:"With recorded_counts: the earliest day used; null otherwise."`
	LastDay  *string `json:"lastDay" nullable:"true" format:"date" doc:"With recorded_counts: the latest day used; null otherwise."`
}

// CityCount is one cross-section of counting sites.
type CityCount struct {
	ID             string               `json:"id" doc:"The publisher's id of the cross-section."`
	SourceFamilies []string             `json:"sourceFamilies" doc:"The source families it is read from; their credits are in meta.attribution."`
	Name           string               `json:"name" doc:"The site's name as published."`
	Street         *string              `json:"street" nullable:"true" doc:"The street, as the publisher of the site names it; null when it names none."`
	Location       Position             `json:"location"`
	DistanceM      int                  `json:"distanceM" doc:"The distance of its nearest site."`
	CountedFrom    *time.Time           `json:"countedFrom" nullable:"true" doc:"The start of the newest counted interval (UTC); null when nothing is counted now."`
	CountedTo      *time.Time           `json:"countedTo" nullable:"true" doc:"Its end (UTC); null when nothing is counted now."`
	Vehicles       *int                 `json:"vehicles" nullable:"true" minimum:"0" doc:"The vehicles counted over the whole cross-section in that interval; null when it is not known (a direction is missing, or nothing is counted now). A count is no speed and no statement about a jam."`
	Summed         bool                 `json:"summed" doc:"True when the figures over the whole cross-section are the sum of its directions, false when its own site counts it."`
	Heavy          *int                 `json:"heavyVehicles" nullable:"true" minimum:"0" doc:"The lorries and buses among them; null when not counted apart."`
	Directions     []CityCountDirection `json:"directions" doc:"Its directions; never added to vehicles, which holds them."`
	Usual          *CityCountUsual      `json:"usual" doc:"The usual count of the interval; null without one, and usualMissing says why."`
	UsualMissing   *string              `json:"usualMissing" nullable:"true" enum:"too_little_history,too_old,no_value_for_hour" doc:"Why there is no usual count: too few days of the same kind recorded (roads.city_usual_min_days), a monthly profile measured too long ago (roads.city_profile_max_age_months), or none for this hour. Null with a usual count. Open enumeration."`
	PercentOfUsual *int                 `json:"percentOfUsual" nullable:"true" minimum:"0" doc:"vehicles in per cent of usual.vehicles, whole per cent; null without either."`
}

// CityTrafficData is the data of listCityTraffic.
type CityTrafficData struct {
	Location    Position           `json:"location" doc:"The position asked."`
	RadiusM     int                `json:"radiusM" doc:"The radius of states."`
	States      []CityTrafficState `json:"states" doc:"One entry per source that measures a street within the radius and measured it within roads.city_state_max_age; empty where none does, which says nothing about the traffic."`
	Counts      []CityCount        `json:"counts" doc:"The cross-sections of counting sites within roads.city_count_radius_m that are counted now or have a monthly profile, nearest first, at most roads.city_count_sections. Two cross-sections are never added together: one vehicle passes several."`
	CountsTotal int                `json:"countsTotal" minimum:"0" doc:"How many such cross-sections lie in that radius."`
}

// CityTrafficEnvelope is the enveloped answer of listCityTraffic.
type CityTrafficEnvelope struct {
	Data  CityTrafficData `json:"data"`
	Meta  DataMeta        `json:"meta"`
	Links Links           `json:"links"`
}

// CityTrafficOutput is the response of listCityTraffic.
type CityTrafficOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         CityTrafficEnvelope
}

// cityTrafficSettings reads the bounds of a city traffic answer.
func cityTrafficSettings(c config.Roads) roads.CityTrafficSettings {
	return roads.CityTrafficSettings{StateMaxAge: c.CityStateMaxAge, FutureSlack: c.CityFutureSlack, CountRadiusM: float64(c.CityCountRadiusM),
		Sections: c.CityCountSections, CountMaxAge: c.CityCountMaxAge, HistoryDays: c.CityUsualHistoryDays, MinDays: c.CityUsualMinDays, ProfileMonths: c.CityProfileMaxAgeMonths}
}

func registerCityTraffic(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Measured traffic on the city streets around a position"
	op.Description = "Where a city measures its streets: the published state of the street segments around the position, counted by state with the nearest that are not flowing, and the newest vehicle counts of the counting sites nearby beside the usual count of the same interval, with what \"usual\" rests on. With too little history the answer says so and compares nothing. A state older than roads.city_state_max_age and a count older than roads.city_count_max_age are not answered. Needs the scope roads."
	featureResponses(api, &op, featureOffDoc)
	huma.Register(api, op, func(ctx context.Context, in *CityTrafficInput) (*CityTrafficOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		q := roads.CityTrafficQuery{At: in.point, RadiusM: cmp.Or(in.RadiusM, s.cfg.Roads.CityStateRadiusM), Limit: cmp.Or(in.Limit, s.cfg.Roads.CityStateLimit),
			Set: cityTrafficSettings(s.cfg.Roads)}
		a, err := s.features.CityTraffic(ctx, principalFrom(ctx).Key, q)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		noteBound(ctx, a.ChangesAt)
		data := cityTrafficData(a, q)
		noteContent(ctx, data)
		noteEmpty(ctx, "roads", a.Meta.Families, data)
		return &CityTrafficOutput{CacheControl: noStore, Body: CityTrafficEnvelope{Data: data,
			Meta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Links: s.selfLink(ctx)}}, nil
	})
}

func cityTrafficData(a features.CityTrafficAnswer, q roads.CityTrafficQuery) CityTrafficData {
	data := CityTrafficData{Location: position(q.At), RadiusM: q.RadiusM, States: make([]CityTrafficState, len(a.States)),
		Counts: make([]CityCount, len(a.Counts)), CountsTotal: a.SectionsTotal}
	for i, st := range a.States {
		v := CityTrafficState{SourceFamily: st.Family, MeasuredAt: st.MeasuredAt.UTC(), MeasuredHere: local(st.MeasuredAt), ListsAll: st.ListsAll,
			Counts: make([]CityTrafficLevel, len(st.Levels)), NotFlowing: st.NotFlowing, Segments: make([]CityTrafficSegment, len(st.Items))}
		for j, c := range st.Levels {
			v.Counts[j] = CityTrafficLevel{Level: c.Level, Word: c.Word, Count: c.Count}
		}
		for j, g := range st.Items {
			v.Segments[j] = CityTrafficSegment{ID: strconv.FormatInt(g.ID, 10), Level: g.Level, Word: g.Word, SpeedKmh: g.SpeedKmh, Since: utc(g.Since),
				Street: g.Street, Location: position(g.At), DistanceM: g.DistanceM}
			v.Segments[j].StreetClassCode, v.Segments[j].StreetClass = roads.StreetClassOf(g.RoadClass)
		}
		data.States[i] = v
	}
	for i, c := range a.Counts {
		data.Counts[i] = cityCount(c)
	}
	return data
}

func cityCount(c roads.CountSection) CityCount {
	out := CityCount{ID: c.ID, SourceFamilies: c.Families, Name: c.Name, Street: c.Street, Location: position(c.At), DistanceM: c.DistanceM,
		CountedFrom: utc(c.Start), CountedTo: utc(c.End), Vehicles: c.Vehicles, Summed: c.Summed, Heavy: c.Heavy,
		Directions: make([]CityCountDirection, len(c.Directions)), PercentOfUsual: c.Percent}
	for i, d := range c.Directions {
		out.Directions[i] = CityCountDirection{Direction: d.Direction, DirectionCode: roads.HeadingOf(d.Direction), Towards: d.Towards, Vehicles: d.Vehicles, Heavy: d.Heavy, UsualVehicles: d.Usual}
	}
	if c.UsualWhy != "" {
		out.UsualMissing = &c.UsualWhy
	}
	if u := c.Usual; u != nil {
		out.Usual = &CityCountUsual{Vehicles: u.Vehicles, Basis: u.Basis, DayKind: u.DayKind, Holidays: "nationwide", From: u.From, To: u.To,
			Days: u.Days, Month: u.Month, FirstDay: u.FirstDay, LastDay: u.LastDay}
		if u.HolidaysKnown {
			out.Usual.Holidays = "land"
		}
	}
	return out
}
