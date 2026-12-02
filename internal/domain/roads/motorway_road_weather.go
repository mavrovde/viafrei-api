package roads

import (
	"slices"
	"time"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/mavrovde/viafrei-api/internal/domain/weather"
)

// The road-weather card of a motorway page, as the platform's page reads
// it: the road-weather stations within RoadWeatherRadiusM of a point of
// the road, the RoadWeatherStations lowest station ids, with their hours;
// of those, the RoadWeatherShown nearest the road, and of those the ones
// with a forecast hour not over, in the road's junction order.
const (
	RoadWeatherRadiusM  = 1_000
	RoadWeatherStations = 60
	RoadWeatherShown    = 12
)

// RoadWeatherRuns are the ages of the newest forecast run the card judges:
// past Stale the run is shown marked not current; past Unavailable it is
// not shown.
type RoadWeatherRuns struct {
	Stale, Unavailable time.Duration
}

// RoadWeatherRead are the stations along a road with their hours, by
// station id, and the road's junctions in number order.
type RoadWeatherRead struct {
	Stations []weather.RoadStation
	Exits    []Junction
	// Checked is whether the forecast is offered: its family read, its
	// source checked within three of its cadences, and the newest run of
	// the stations along the road not past the unavailable age; true when a
	// station is read, which is read only then.
	Checked bool
}

// PlacedStation is a road-weather station of the card with the junction it
// is placed at, nil when none is within JunctionReachM.
type PlacedStation struct {
	weather.RoadStation
	Junction *Junction
}

// RoadWeather is the road-weather card: the newest run of the stations
// read and whether it is past the stale age, and the stations shown; no
// station and no run when nothing is shown. Available tells the two empty
// cards apart: false when the forecast is not offered (not read, not
// checked within three cadences, or its newest run past the unavailable
// age), true when it is and no station along the road answers.
type RoadWeather struct {
	RunAt     *time.Time
	Stale     bool
	Available bool
	Stations  []PlacedStation
}

// SlotNotOver is whether a forecast hour valid at v may be shown as the
// current or an upcoming one at now: not before now's minute.
func SlotNotOver(v, now time.Time) bool {
	return !v.Before(now.Truncate(time.Minute))
}

// RoadWeatherOf picks the card's stations from what was read at now: none
// when no hour was read or the newest run is past runs.Unavailable; else
// the max nearest (the earlier read on a tie), then those with an hour not
// over, ordered by the junction each is placed at (one at none last), then
// by name in German order.
func RoadWeatherOf(r RoadWeatherRead, now time.Time, runs RoadWeatherRuns, max int) RoadWeather {
	var run *time.Time
	for _, st := range r.Stations {
		for _, h := range st.Hours {
			if run == nil || h.RunAt.After(*run) {
				v := h.RunAt
				run = &v
			}
		}
	}
	if run == nil {
		return RoadWeather{Available: r.Checked, Stations: []PlacedStation{}}
	}
	if now.Sub(*run) > runs.Unavailable {
		return RoadWeather{Stations: []PlacedStation{}}
	}
	near := slices.Clone(r.Stations)
	slices.SortStableFunc(near, func(a, b weather.RoadStation) int { return a.DistanceM - b.DistanceM })
	near = near[:min(max, len(near))]
	type placed struct {
		PlacedStation
		j int
	}
	var kept []placed
	for _, st := range near {
		if !slices.ContainsFunc(st.Hours, func(h weather.RoadHour) bool { return SlotNotOver(h.ValidAt, now) }) {
			continue
		}
		p := placed{PlacedStation: PlacedStation{RoadStation: st}, j: NearestJunction(r.Exits, st.Location)}
		if p.j >= 0 {
			j := r.Exits[p.j]
			p.Junction = &j
		} else {
			p.j = len(r.Exits)
		}
		kept = append(kept, p)
	}
	if len(kept) == 0 {
		return RoadWeather{Available: true, Stations: []PlacedStation{}}
	}
	german := collate.New(language.German)
	slices.SortStableFunc(kept, func(a, b placed) int {
		if a.j != b.j {
			return a.j - b.j
		}
		return german.CompareString(a.Name, b.Name)
	})
	out := RoadWeather{RunAt: run, Stale: now.Sub(*run) > runs.Stale, Available: true, Stations: make([]PlacedStation, len(kept))}
	for i, p := range kept {
		out.Stations[i] = p.PlacedStation
	}
	return out
}
