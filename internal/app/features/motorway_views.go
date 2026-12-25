package features

import (
	"context"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// Motorways is the port to the motorway page's own reads beside its
// conditions.
type Motorways interface {
	// Timeline returns the road's hours of the road operator's hourly jam
	// ledger from from to until, earliest first.
	Timeline(ctx context.Context, road string, from, until time.Time) ([]roads.TimelineRow, error)
	// LandJamHours returns today's hours of the hourly jam ledger to until,
	// each jam placed in its Land within reach metres of a Gemeinde centre.
	LandJamHours(ctx context.Context, until time.Time, reach float64) (roads.LandJamHours, error)
	// MotorwayWarnings returns the warnings of families on the road in
	// force at now or starting by until, worst first, then the earliest
	// start, then id, at most limit, each with the road's points its area
	// holds, and the road's junctions in number order.
	MotorwayRoadWeather(ctx context.Context, road string, families []string, now, from, until, oldest time.Time) (roads.RoadWeatherRead, error)
	MotorwayWarnings(ctx context.Context, road string, families []string, now, until time.Time, limit int) (roads.RoadWarnings, error)
	// MotorwayCrossings returns the road's crossings in road order and the
	// lamp page of every other motorway's named point of them, of the
	// families fams at now.
	MotorwayCrossings(ctx context.Context, road string, fams roads.Families, now time.Time) (roads.CrossingsRead, error)
	// PlaceNeighbours returns the towns of q around the place at, nearest
	// first; with along, the motorways each is along at its nearest
	// junction and the lamp page of each such junction of the families fams
	// at now.
	PlaceNeighbours(ctx context.Context, at places.Place, q roads.NeighboursQuery, along bool, fams roads.Families, now time.Time) (roads.NeighboursRead, error)
	// MotorwayPlaces returns the towns along the road in road order, each
	// with the motorways it is along and the lamp page of each such
	// junction of the families fams at now.
	MotorwayPlaces(ctx context.Context, road string, fams roads.Families, now time.Time) (roads.AlongRead, error)
	// MotorwayPlans returns the road's strategies' and plans' rows of the
	// current sources among families at now, the sources not current, and,
	// with place, the road's register.
	MotorwayPlans(ctx context.Context, road string, families []string, now time.Time, place bool) (roads.MotorwayPlansRead, error)
	// MotorwayWebcams returns the traffic-view cameras along the road, the
	// camera ledger's newest check and the road's junctions.
	MotorwayWebcams(ctx context.Context, road string, families []string) (roads.WebcamsRead, error)
	// MotorwayMessages returns the events of the message sources families
	// along the road in force at now, the municipalities the relay rule
	// asks for, the police sources' newest checks, the road's Länder in its
	// order and its junctions.
	MotorwayMessages(ctx context.Context, road string, families []string, now time.Time) (roads.MessagesRead, error)
	// MotorwayContext returns the road context rows of the families along
	// the road (its border crossings and signed motorway detours) at now,
	// the road's Länder in its order and its junctions.
	MotorwayContext(ctx context.Context, road string, families []string, now time.Time) (roads.ContextRead, error)
	// MotorwayLorry returns the two ODbL lorry networks' rows of the
	// families along the road, one read per network (a failed one carries
	// its error, and both failing answer unavailable), its register and its
	// junctions; an error only when the line or the junctions fail.
	MotorwayLorry(ctx context.Context, road string, families []string) (roads.LorryRead, error)
	// MotorwayExit returns the road's register with its junctions' towns
	// and, with live, the road operator's live half of its page at now
	// (the summary row's lists while it is at most fresh old, else the
	// tools' sweep of the last half hour).
	MotorwayExit(ctx context.Context, road string, now time.Time, fresh time.Duration, live bool) (roads.ExitRead, error)
	// MotorwayInterchange returns the points of the interchange the point
	// code of road is, as the national interchange read joins them, the
	// point itself among them.
	MotorwayInterchange(ctx context.Context, road string, code int) ([]roads.InterchangePoint, error)
}

// TimelineAnswer is today on a motorway, hour by hour, with its provenance.
type TimelineAnswer struct {
	roads.Timeline
	Meta Answer[struct{}]
}

// MotorwayTimeline answers today's jams on a motorway hour by hour, as the
// platform's motorway page draws its day from the road operator's hourly
// jam ledger: a key that may not read the operator's events reads no hour,
// so every hour it has reached stands as not observed. A road the register
// does not hold is roads.ErrUnknownRoad.
func (s *Service) MotorwayTimeline(ctx context.Context, key access.Record, road string) (TimelineAnswer, error) {
	r, err := s.repos.Roads.Road(ctx, road)
	if err != nil {
		return TimelineAnswer{}, err
	}
	now := s.now()
	v, meta, err := listedOwn(ctx, s, key, "roads", func(permitted []string) (roads.Timeline, []string, error) {
		if !slices.Contains(permitted, roads.MotorwayFamily) {
			return roads.TimelineOf(r.Ref, nil, now), nil, nil
		}
		from, _ := roads.TimelineBounds(now)
		rows, err := s.repos.Motorways.Timeline(ctx, r.Ref, from, now)
		return roads.TimelineOf(r.Ref, rows, now), []string{roads.MotorwayFamily}, err
	})
	s.timelineWithoutCodes(&v)
	s.translateTexts(ctx, meta.Families, timelineTexts(&v))
	return TimelineAnswer{Timeline: v, Meta: meta}, err
}

// StateTimeline answers today's jams in a Land hour by hour, as the
// platform's Land page draws its day from the road operator's hourly jam
// ledger: an hour any road was swept is observed, with the jams whose point
// lies nearest (within LandTownReachM) to a Gemeinde centre of the Land. A
// key that may not read the gazetteer that places the jams is refused
// (access.ErrNonePermitted), as StateFacts is; one that may not read the
// operator's events reads no hour, the family named withheld in the
// answer's warnings. A key of no Land is ErrUnknownLand.
func (s *Service) StateTimeline(ctx context.Context, key access.Record, state string) (TimelineAnswer, error) {
	if _, ok := places.FactsOf(state); !ok {
		return TimelineAnswer{}, ErrUnknownLand
	}
	_, gate, err := s.gate(ctx, key)
	if err != nil {
		return TimelineAnswer{}, err
	}
	if !gate.Permits(places.KreisFamily) {
		return TimelineAnswer{}, access.ErrNonePermitted
	}
	now := s.now()
	v, meta, err := listedOwn(ctx, s, key, "roads", func(permitted []string) (roads.Timeline, []string, error) {
		if !slices.Contains(permitted, roads.MotorwayFamily) {
			return roads.LandTimelineOf(state, roads.LandJamHours{}, now), nil, nil
		}
		read, err := s.repos.Motorways.LandJamHours(ctx, now, LandTownReachM)
		return roads.LandTimelineOf(state, read, now), []string{roads.MotorwayFamily, places.KreisFamily}, err
	})
	s.timelineWithoutCodes(&v)
	s.translateTexts(ctx, meta.Families, timelineTexts(&v))
	return TimelineAnswer{Timeline: v, Meta: meta}, err
}

// MotorwayWeatherAnswer is the weather card of a motorway with its
// provenance.
type MotorwayWeatherAnswer struct {
	Road     string
	Warnings []roads.PlacedWarning
	Meta     Answer[struct{}]
}

// MotorwayWeather answers the official weather warnings on a motorway, as
// the platform's motorway page lists them on its weather card: those in
// force, or starting within the look-ahead (weather.motorway_lookahead), whose area
// holds a point of the road, worst first, at most
// roads.MotorwayWarningsMax, each with the stretch of junctions it covers.
// With no warning, the weather families the key may read stand in the
// answer's provenance, so their freshness tells a quiet road from an
// unread one. A road the register does not hold is roads.ErrUnknownRoad.
func (s *Service) MotorwayWeather(ctx context.Context, key access.Record, road string) (MotorwayWeatherAnswer, error) {
	r, err := s.repos.Roads.Road(ctx, road)
	if err != nil {
		return MotorwayWeatherAnswer{}, err
	}
	_, gate, err := s.gate(ctx, key)
	if err != nil {
		return MotorwayWeatherAnswer{}, err
	}
	now := s.now()
	v, meta, err := listedCredits(ctx, s, key, "weather", provenance.DatasetWarnings, false, func(permitted []string) ([]roads.PlacedWarning, []string, error) {
		rw, err := s.repos.Motorways.MotorwayWarnings(ctx, r.Ref, permitted, now, now.Add(s.set.MotorwayLookAhead), roads.MotorwayWarningsMax)
		if err != nil {
			return nil, nil, err
		}
		var contributed []string
		for _, w := range rw.Warnings {
			contributed = append(contributed, w.Family)
			if w.English != nil {
				contributed = append(contributed, w.English.Family)
			}
		}
		// The stretch is named by the location-code points' junctions,
		// credited where a warning is placed; a key that may not read them
		// reads no stretch.
		if !gate.Permits(CorridorFamily) {
			rw.Exits = nil
		}
		placed := roads.PlaceWarnings(rw)
		if slices.ContainsFunc(placed, func(w roads.PlacedWarning) bool { return w.From != nil }) {
			contributed = append(contributed, CorridorFamily)
		}
		return placed, contributed, nil
	})
	var texts []freeText
	for i := range v {
		texts = append(texts, warningTexts(ctx, &v[i].Warning)...)
	}
	s.translateTexts(ctx, meta.Families, texts)
	return MotorwayWeatherAnswer{Road: r.Ref, Warnings: v, Meta: meta}, err
}

// MotorwayRoadWeatherAnswer is the road-weather card of a motorway.
type MotorwayRoadWeatherAnswer struct {
	Road string
	roads.RoadWeather
	Meta Answer[struct{}]
}

// MotorwayRoadWeather answers "how is the road surface along this motorway"
// for key, as the platform's motorway page lists its road weather: the
// stations along the road with a forecast hour not over, nearest junction
// order, each with its hours from the reach's Current before now to its
// LookAhead after. Credited are the families of the stations and hours
// listed and, when one is placed at a junction, the junctions' register; an
// empty card credits none, as the page states nothing.
func (s *Service) MotorwayRoadWeather(ctx context.Context, key access.Record, road string) (MotorwayRoadWeatherAnswer, error) {
	r, err := s.repos.Roads.Road(ctx, road)
	if err != nil {
		return MotorwayRoadWeatherAnswer{}, err
	}
	_, gate, err := s.gate(ctx, key)
	if err != nil {
		return MotorwayRoadWeatherAnswer{}, err
	}
	now := s.now()
	v, meta, err := listedOwn(ctx, s, key, "weather", func(permitted []string) (roads.RoadWeather, []string, error) {
		read, err := s.repos.Motorways.MotorwayRoadWeather(ctx, r.Ref, permitted, now, now.Add(-s.set.Road.Current), now.Add(s.set.Road.LookAhead), now.Add(-s.set.MotorwayRuns.Unavailable))
		if err != nil {
			return roads.RoadWeather{}, nil, err
		}
		if !gate.Permits(CorridorFamily) {
			read.Exits = nil
		}
		card := roads.RoadWeatherOf(read, now, s.set.MotorwayRuns, roads.RoadWeatherShown)
		var contributed []string
		for _, st := range card.Stations {
			contributed = append(contributed, st.Family, st.ForecastFamily)
			if st.Junction != nil && !slices.Contains(contributed, CorridorFamily) {
				contributed = append(contributed, CorridorFamily)
			}
		}
		return card, contributed, nil
	})
	return MotorwayRoadWeatherAnswer{Road: r.Ref, RoadWeather: v, Meta: meta}, err
}
