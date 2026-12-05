package features

import (
	"context"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// MapLayers is the port of the live map's reads.
type MapLayers interface {
	// MotorwayLines returns every motorway's line (roads.MapLinesOf over
	// the location code list's points), by road reference.
	MotorwayLines(ctx context.Context) ([]roads.MapLine, error)
	// MotorwayCountsNow returns the counts of each motorway the motorway
	// summary counts at now, while it is at most fresh old and its sources
	// are of families; a road without a row is absent.
	MotorwayCountsNow(ctx context.Context, families []string, now time.Time, fresh time.Duration) (map[string]roads.SituationCounts, error)
	// MotorwayFrame returns the counts of each road of refs at the past
	// instant at, from each road's latest Autobahn GmbH sweep within half
	// an hour before it (a road without one counts nothing); nil when no
	// road was swept then.
	MotorwayFrame(ctx context.Context, refs []string, at time.Time) (map[string]roads.SituationCounts, error)
}

// mapLineFamilies are the families the live map's lines may name: the
// location code list.
func mapLineFamilies(reg []access.Terms) []string {
	var out []string
	for _, t := range reg {
		if t.Family == CorridorFamily {
			out = append(out, t.Family)
		}
	}
	return out
}

// mapStateFamilies are the families the live map's motorway states may
// name: the location code list, whose roads it lists, and Autobahn GmbH,
// whose situations it counts.
func mapStateFamilies(reg []access.Terms) []string {
	var out []string
	for _, t := range reg {
		if t.Family == CorridorFamily || t.Family == roads.MotorwayFamily {
			out = append(out, t.Family)
		}
	}
	return out
}

// MapMotorwaysAnswer is every motorway's line on the live map.
type MapMotorwaysAnswer struct {
	Lines []roads.MapLine
	Meta  Answer[struct{}]
}

// MapMotorways answers the live map's motorway layer for key, as the
// platform's map draws it: every motorway of the location code list with a
// chain of two points, each chain at full resolution. A key that may not
// read the list is refused (access.ErrNonePermitted).
func (s *Service) MapMotorways(ctx context.Context, key access.Record) (MapMotorwaysAnswer, error) {
	v, meta, err := listedFrom(ctx, s, key, mapLineFamilies, "", true, func([]string) ([]roads.MapLine, []string, error) {
		lines, err := s.repos.MapLayers.MotorwayLines(ctx)
		if err != nil || len(lines) == 0 {
			return []roads.MapLine{}, nil, err
		}
		return lines, []string{CorridorFamily}, nil
	})
	if err != nil {
		return MapMotorwaysAnswer{}, err
	}
	return MapMotorwaysAnswer{Lines: v, Meta: meta}, nil
}

// MapMotorwayState is one motorway's state on the live map.
type MapMotorwayState struct {
	Road string
	// State is nil without a current count (roads.MapStateOf).
	State *roads.MapState
	// Works is whether it has roadworks in force.
	Works bool
	// Counts are nil without a current count.
	Counts *roads.SituationCounts
}

// MapMotorwayStatesAnswer is the live map's motorway states now or at a
// past hour of today.
type MapMotorwayStatesAnswer struct {
	// At is the frame's instant; nil now.
	At *time.Time
	// Hours are the past full hours of the Berlin day the slider offers.
	Hours []roads.FrameHour
	// ChangesAt is when the hours on offer change with the clock alone: the
	// next full hour (Berlin's offset from UTC is whole hours).
	ChangesAt time.Time
	Roads     []MapMotorwayState
	Meta      Answer[struct{}]
}

// MapMotorwayStates answers the live map's motorway states for key, as the
// platform's map colours its lines: every road of its motorway layer
// (MapMotorways), in its order, with the state of its counts
// (roads.MapStateOf). Now, the counts are the motorway summary's while it is
// current (a road without a row has none); at hour, a past full hour of the
// Berlin day (roads.FrameHourOf, else roads.ErrNoSuchHour), they are each
// road's latest Autobahn GmbH sweep within half an hour before it, a road
// without one counting nothing, and no road has a count when no road was
// swept then. A key that may not read the location code list lists no
// road; one that may not read Autobahn GmbH's situations counts none.
func (s *Service) MapMotorwayStates(ctx context.Context, key access.Record, hour *int) (MapMotorwayStatesAnswer, error) {
	now := s.now()
	out := MapMotorwayStatesAnswer{Hours: roads.FrameHours(now), ChangesAt: now.Truncate(time.Hour).Add(time.Hour), Roads: []MapMotorwayState{}}
	if hour != nil {
		f, err := roads.FrameHourOf(now, *hour)
		if err != nil {
			return MapMotorwayStatesAnswer{}, err
		}
		out.At = &f.At
	}
	_, meta, err := listedFrom(ctx, s, key, mapStateFamilies, "", true, func(permitted []string) (struct{}, []string, error) {
		if !slices.Contains(permitted, CorridorFamily) {
			return struct{}{}, nil, nil
		}
		lines, err := s.repos.MapLayers.MotorwayLines(ctx)
		if err != nil || len(lines) == 0 {
			return struct{}{}, nil, err
		}
		refs := make([]string, len(lines))
		for i, l := range lines {
			refs[i] = l.Road
		}
		var counts map[string]roads.SituationCounts
		if slices.Contains(permitted, roads.MotorwayFamily) {
			if out.At == nil {
				counts, err = s.repos.MapLayers.MotorwayCountsNow(ctx, permitted, now, s.set.MotorwaySummaryFresh)
			} else {
				counts, err = s.repos.MapLayers.MotorwayFrame(ctx, refs, *out.At)
			}
			if err != nil {
				return struct{}{}, nil, err
			}
		}
		out.Roads = make([]MapMotorwayState, len(refs))
		counted := false
		for i, ref := range refs {
			out.Roads[i] = MapMotorwayState{Road: ref}
			if c, ok := counts[ref]; ok {
				counted = true
				out.Roads[i] = MapMotorwayState{Road: ref, State: roads.MapStateOf(&c), Works: c.Roadworks > 0, Counts: &c}
			}
		}
		contributed := []string{CorridorFamily}
		if counted {
			contributed = append(contributed, roads.MotorwayFamily)
		}
		return struct{}{}, contributed, nil
	})
	if err != nil {
		return MapMotorwayStatesAnswer{}, err
	}
	out.Meta = meta
	return out, nil
}
