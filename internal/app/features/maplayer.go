package features

import (
	"context"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/streets"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
)

// MapLayers is the port of the live map's reads.
type MapLayers interface {
	// MotorwayLines returns every motorway's line (roads.MapLinesOf over
	// the location code list's points), by road reference.
	MotorwayLines(ctx context.Context) ([]roads.MapLine, error)
	// PositionFacts returns what a position is judged by: the national
	// boundary's answer and the nearest Gemeinde (places.PositionFacts).
	PositionFacts(ctx context.Context, at geo.Point) (places.PositionFacts, error)
	// GemeindeCentroid returns the point of the open, keyed Gemeinde under
	// ags; nil when none is.
	GemeindeCentroid(ctx context.Context, ags string) (*geo.Point, error)
	// MotorwayCountsNow returns the counts of each motorway the motorway
	// summary counts at now, while it is at most fresh old and its sources
	// are of families; a road without a row is absent.
	MotorwayCountsNow(ctx context.Context, families []string, now time.Time, fresh time.Duration) (map[string]roads.SituationCounts, error)
	// MotorwayFrame returns the counts of each road of refs at the past
	// instant at, from each road's latest Autobahn GmbH sweep within half
	// an hour before it (a road without one counts nothing); nil when no
	// road was swept then.
	MotorwayFrame(ctx context.Context, refs []string, at time.Time) (map[string]roads.SituationCounts, error)
	// MapRailStations returns the open stations of families of category 1
	// to transit.MapStationCategoryMax with a position and a page, by
	// category, then name, then slug.
	MapRailStations(ctx context.Context, families []string) ([]transit.MapStation, error)
	// MapRailDelays returns the stations of MapRailStations of families,
	// in its order, each with what its next hour counts of the realtime
	// families' departures, read chunk stations at a time.
	MapRailDelays(ctx context.Context, families []string, chunk int) (transit.MapDelayBoard, error)
	// MapWeatherDistricts returns the Kreise with a warning of families of
	// level 1 or above in force at now, by key, their levels as read, and
	// when they next change with the clock alone (nil for never).
	MapWeatherDistricts(ctx context.Context, families []string, now time.Time) ([]weather.District, *time.Time, error)
	// MapTowns returns the map's town layer of families as q asks it: the
	// open Gemeinden, largest first.
	MapTowns(ctx context.Context, families []string, q places.MapTownsQuery) ([]places.MapTown, error)
	// MapStreets returns the streets of the frame in its band, per class,
	// as the platform's maps read them (before streets.Drawable).
	MapStreets(ctx context.Context, f streets.Frame) ([]streets.Class, error)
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

// mapStationFamilies are the families the live map's railway stations may
// name: DB's station register.
func mapStationFamilies(reg []access.Terms) []string {
	var out []string
	for _, t := range reg {
		if t.Family == transit.MapStationFamily {
			out = append(out, t.Family)
		}
	}
	return out
}

// MapRailStationsAnswer is the live map's railway stations.
type MapRailStationsAnswer struct {
	Stations []transit.MapStation
	Meta     Answer[struct{}]
}

// MapRailStations answers the live map's railway station layer for key, as
// the platform's map draws it: every open station of DB's register of
// category 1 to transit.MapStationCategoryMax with a position and a page.
// A key that may not read the register is refused
// (access.ErrNonePermitted).
func (s *Service) MapRailStations(ctx context.Context, key access.Record) (MapRailStationsAnswer, error) {
	v, meta, err := listedFrom(ctx, s, key, mapStationFamilies, "", true, func(permitted []string) ([]transit.MapStation, []string, error) {
		st, err := s.repos.MapLayers.MapRailStations(ctx, permitted)
		if err != nil || len(st) == 0 {
			return []transit.MapStation{}, nil, err
		}
		return st, []string{transit.MapStationFamily}, nil
	})
	if err != nil {
		return MapRailStationsAnswer{}, err
	}
	return MapRailStationsAnswer{Stations: v, Meta: meta}, nil
}

// MapWeatherDistrictsAnswer is the live map's weather layer now or at a
// past hour of today.
type MapWeatherDistrictsAnswer struct {
	// At is the frame's instant; nil now.
	At *time.Time
	// Districts are the Kreise with a warning in force, by key; none at a
	// past hour.
	Districts []weather.District
	// ChangesAt is when the answer next changes with the clock alone: a
	// warning starting or ending (nil for none) and, at a past hour, the
	// next full hour, when the hours on offer change.
	ChangesAt *time.Time
	Meta      Answer[struct{}]
}

// MapWeatherDistricts answers the live map's weather layer for key, as the
// platform's map colours its Kreise: now, every Kreis with a warning of
// level 1 or above in force, its highest level (at most
// weather.DistrictLevelMax) and its events, credited to the families whose
// warnings it holds. The platform's map does not replay warnings: at hour,
// a past full hour of the Berlin day (roads.FrameHourOf, else
// roads.ErrNoSuchHour), the layer is empty and credits nothing.
func (s *Service) MapWeatherDistricts(ctx context.Context, key access.Record, hour *int) (MapWeatherDistrictsAnswer, error) {
	now := s.now()
	out := MapWeatherDistrictsAnswer{Districts: []weather.District{}}
	if hour != nil {
		f, err := roads.FrameHourOf(now, *hour)
		if err != nil {
			return MapWeatherDistrictsAnswer{}, err
		}
		next := now.Truncate(time.Hour).Add(time.Hour)
		out.At, out.ChangesAt = &f.At, &next
	}
	_, meta, err := listedOwn(ctx, s, key, "weather", func(permitted []string) (struct{}, []string, error) {
		if out.At != nil {
			return struct{}{}, nil, nil
		}
		v, next, err := s.repos.MapLayers.MapWeatherDistricts(ctx, permitted, now)
		if err != nil {
			return struct{}{}, nil, err
		}
		var contributed []string
		for i, d := range v {
			v[i].Level = weather.DistrictLevelOf(d.Level)
			contributed = append(contributed, d.Families...)
		}
		if len(v) > 0 {
			out.Districts = v
		}
		out.ChangesAt = next
		return struct{}{}, contributed, nil
	})
	if err != nil {
		return MapWeatherDistrictsAnswer{}, err
	}
	out.Meta = meta
	s.translateTexts(ctx, meta.Families, districtTexts(ctx, out.Districts))
	return out, nil
}

// mapTownFamilies are the families the map's town layer may name: the BKG
// gazetteer, whose Gemeinden it draws.
func mapTownFamilies(reg []access.Terms) []string {
	var out []string
	for _, t := range reg {
		if t.Family == places.KreisFamily {
			out = append(out, t.Family)
		}
	}
	return out
}

// MapTownsAnswer is the map's town layer.
type MapTownsAnswer struct {
	Towns []places.MapTown
	Meta  Answer[struct{}]
}

// MapTowns answers the map's town layer for key as q asks it, as the
// platform's maps draw their context: the open Gemeinden of the BKG
// gazetteer, largest first. A key that may not read the gazetteer is
// refused (access.ErrNonePermitted).
func (s *Service) MapTowns(ctx context.Context, key access.Record, q places.MapTownsQuery) (MapTownsAnswer, error) {
	v, meta, err := listedFrom(ctx, s, key, mapTownFamilies, "", true, func(permitted []string) ([]places.MapTown, []string, error) {
		t, err := s.repos.MapLayers.MapTowns(ctx, permitted, q)
		if err != nil || len(t) == 0 {
			return []places.MapTown{}, nil, err
		}
		return t, []string{places.KreisFamily}, nil
	})
	if err != nil {
		return MapTownsAnswer{}, err
	}
	return MapTownsAnswer{Towns: v, Meta: meta}, nil
}
