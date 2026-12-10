package energy

import (
	"slices"
	"time"
)

// MotorwayFuelMax is the most filling stations the platform's motorway fuel
// card lists (MOTORWAY_FUEL_MAX, a platform constant): past it the priced
// stations are spread along the road (SelectMotorwayFuel).
const MotorwayFuelMax = 10

// MotorwayFuelPerAnchor is how many of the nearest stations the card reads
// around each of its anchors (the platform's read takes two).
const MotorwayFuelPerAnchor = 2

// MotorwayFuelRow is one filling station the motorway fuel card read: the
// station with its address, slug and held prices, its distance in metres
// from the anchor it was read at, and that anchor's place on the line
// (Ord), location code (Code) and kind (Service: a service area, else a
// junction). A station near two anchors is read at the first in road order.
type MotorwayFuelRow struct {
	FuelStationPage
	Metres  float64
	Ord     int
	Code    int
	Service bool
}

// MotorwayFuelStation is a station of the card: the row with whether the
// station reported itself closed with a held price (Closed) and whether
// one of its prices is current (Current).
type MotorwayFuelStation struct {
	MotorwayFuelRow
	Closed  bool
	Current bool
}

// Priced reports whether the station has a held price.
func (s MotorwayFuelStation) Priced() bool { return len(s.Prices) > 0 }

// MotorwayFuelStations are the card's stations from the rows read, as the
// platform's fuelStationsOf builds them at now under the cache window:
// each closed when one of its held prices was reported closed, current when
// one was reported inside the window; at most max, chosen by
// SelectMotorwayFuel.
func MotorwayFuelStations(rows []MotorwayFuelRow, now time.Time, window time.Duration, max int) []MotorwayFuelStation {
	all := make([]MotorwayFuelStation, len(rows))
	for i, r := range rows {
		s := MotorwayFuelStation{MotorwayFuelRow: r}
		for _, p := range r.Prices {
			s.Closed = s.Closed || (p.Open != nil && !*p.Open)
			s.Current = s.Current || p.Current(now, window)
		}
		all[i] = s
	}
	return SelectMotorwayFuel(all, max)
}

// SelectMotorwayFuel is the platform's selectFuelStations: in road order,
// the priced stations first; more priced than max are spread evenly along
// the road (the k-th of max at round(k·(n−1)/(max−1))), else the rest are
// filled in road order up to max.
func SelectMotorwayFuel(all []MotorwayFuelStation, max int) []MotorwayFuelStation {
	byRoad := slices.Clone(all)
	slices.SortStableFunc(byRoad, func(a, b MotorwayFuelStation) int { return a.Ord - b.Ord })
	var priced, rest []MotorwayFuelStation
	for _, s := range byRoad {
		if s.Priced() {
			priced = append(priced, s)
		} else {
			rest = append(rest, s)
		}
	}
	if len(priced) > max {
		if max <= 1 {
			return priced[:max]
		}
		picked := map[int]bool{}
		for k := range max {
			picked[roundHalfUp(float64(k*(len(priced)-1))/float64(max-1))] = true
		}
		var out []MotorwayFuelStation
		for i, s := range priced {
			if picked[i] {
				out = append(out, s)
			}
		}
		return out
	}
	out := append(priced, rest[:min(len(rest), max-len(priced))]...)
	slices.SortStableFunc(out, func(a, b MotorwayFuelStation) int { return a.Ord - b.Ord })
	return out
}

// roundHalfUp rounds as JavaScript's Math.round does a non-negative number.
func roundHalfUp(v float64) int { return int(v + 0.5) }
