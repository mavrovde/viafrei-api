package roads

import (
	"cmp"
	"errors"
	"slices"
	"time"
)

// ErrNoSuchHour means the asked hour is not a past full hour of the current
// Berlin day: one still to come, or the hour skipped when the clocks go
// forward.
var ErrNoSuchHour = errors.New("roads: no such hour today")

// MapLine is one motorway's line on the live map: the chains of its
// location-code points (orderedChains), each in the order of the road and
// of at least two points; a chain of one point draws nothing and is left
// out.
type MapLine struct {
	Road   string
	Chains [][]LatLon
}

// MapLinesOf are the lines of every motorway of points, by road reference
// (its length, then as written: the motorways' number order); a road with
// no chain of two points has no line.
func MapLinesOf(points map[string][]LCLPoint) []MapLine {
	out := []MapLine{}
	for road, ps := range points {
		var chains [][]LatLon
		for _, ch := range orderedChains(ps) {
			if len(ch) < 2 {
				continue
			}
			line := make([]LatLon, len(ch))
			for i, p := range ch {
				line[i] = LatLon{Lat: p.Lat, Lon: p.Lon}
			}
			chains = append(chains, line)
		}
		if len(chains) > 0 {
			out = append(out, MapLine{Road: road, Chains: chains})
		}
	}
	slices.SortFunc(out, func(a, b MapLine) int { return CompareRoads(a.Road, b.Road) })
	return out
}

// CompareRoads orders two motorway references by length, then as written:
// the motorways' number order (A1, A2, A10, A100), the catalogue's.
func CompareRoads(a, b string) int {
	return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b))
}

// MapState is a motorway's state on the live map: a closure over a jam over
// roadworks, else free.
type MapState string

// The live map's states.
const (
	MapFree      MapState = "free"
	MapRoadworks MapState = "roadworks"
	MapJam       MapState = "jam"
	MapClosure   MapState = "closure"
)

// MapStateOf is the state of a motorway with the counts c, the platform's
// rule (motorwayStateOf): a closure over a jam over roadworks, else free;
// nil without a current count, which the map draws as a line coloured by
// nothing, never as free.
func MapStateOf(c *SituationCounts) *MapState {
	if c == nil {
		return nil
	}
	s := MapFree
	switch {
	case c.Closures > 0:
		s = MapClosure
	case c.Jams > 0:
		s = MapJam
	case c.Roadworks > 0:
		s = MapRoadworks
	}
	return &s
}

// FrameCountsOf folds one road's rows of the counts statement as the
// motorway summary counts them: the closures, the jams, the warnings that
// are not jams and the roadworks in force; announced entries count nothing.
func FrameCountsOf(rows []MotorwayCountRow) SituationCounts {
	var c SituationCounts
	warnings := 0
	for _, r := range rows {
		switch r.Kind {
		case "warning":
			warnings, c.Jams = r.N, r.Jams
		case "closure":
			c.Closures = r.N
		case "roadworks":
			c.Roadworks = r.N
		}
	}
	c.Warnings = max(0, warnings-c.Jams)
	return c
}

// FrameHour is a past full hour of the current Berlin day that the live
// map's slider offers: the hour on the Berlin clock and its instant.
type FrameHour struct {
	Hour int
	At   time.Time
}

// FrameHours are the past full hours of the Berlin day of now, in order,
// each at its instant as the platform reads a Berlin stamp (a doubled hour
// its later occurrence), as the platform's slider offers them: an hour
// whose instant is not before now is left out, and so is the hour the
// clocks skip.
func FrameHours(now time.Time) []FrameHour {
	w := now.In(berlinZone)
	var out []FrameHour
	for h := 0; h <= w.Hour(); h++ {
		at := stamp{y: w.Year(), mo: int(w.Month()), d: w.Day(), h: h}.instant()
		if !at.Before(now) || at.In(berlinZone).Hour() != h {
			continue
		}
		out = append(out, FrameHour{Hour: h, At: at})
	}
	return out
}

// FrameHourOf is the frame hour h of the Berlin day of now, or
// ErrNoSuchHour when FrameHours does not offer it.
func FrameHourOf(now time.Time, h int) (FrameHour, error) {
	for _, f := range FrameHours(now) {
		if f.Hour == h {
			return f, nil
		}
	}
	return FrameHour{}, ErrNoSuchHour
}
