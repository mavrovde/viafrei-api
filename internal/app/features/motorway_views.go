package features

import (
	"context"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// Motorways is the port to the motorway page's own reads beside its
// conditions.
type Motorways interface {
	// Timeline returns the road's hours of the road operator's hourly jam
	// ledger from from to until, earliest first.
	Timeline(ctx context.Context, road string, from, until time.Time) ([]roads.TimelineRow, error)
	// MotorwayWarnings returns the warnings of families on the road in
	// force at now or starting by until, worst first, then the earliest
	// start, then id, at most limit, each with the road's points its area
	// holds, and the road's junctions in number order.
	MotorwayWarnings(ctx context.Context, road string, families []string, now, until time.Time, limit int) (roads.RoadWarnings, error)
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
	return MotorwayWeatherAnswer{Road: r.Ref, Warnings: v, Meta: meta}, err
}
