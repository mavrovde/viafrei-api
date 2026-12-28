package transit

import (
	"cmp"
	"slices"
	"time"
)

// oneTrainOnce is the departures with a train the board lists under several
// numbers told once: DB Timetables lists each group of through coaches of a
// night train as a departure of its own. Departures of one category, planned
// and expected at the same time from the same stated platform to the same
// stated destination are one train, for one platform takes one train at a
// time; its shortest name leads and the others are its OtherNames. The order
// is kept, a train standing where its first departure stood.
func oneTrainOnce(ds []TrainDeparture) []TrainDeparture {
	type train struct {
		planned, expected                              time.Time
		category, platform, changed, destination, part string
		cancelled                                      bool
	}
	out := make([]TrainDeparture, 0, len(ds))
	at := map[train]int{}
	for _, d := range ds {
		if TrainLabel(d) == nil || d.Category == nil || d.Platform == nil || d.Destination == nil {
			out = append(out, d)
			continue
		}
		k := train{planned: d.PlannedAt.UTC(), expected: d.ExpectedAt().UTC(), category: *d.Category, platform: *d.Platform,
			changed: deref(d.ChangedPlatform), destination: *d.Destination, part: deref(d.StationPart), cancelled: d.Cancelled}
		i, seen := at[k]
		if !seen {
			at[k] = len(out)
			out = append(out, d)
			continue
		}
		out[i] = joined(out[i], d)
	}
	return out
}

// joined is the train of two of its departures, the one with the shorter name
// (then the first in order) leading.
func joined(a, b TrainDeparture) TrainDeparture {
	shorter := func(x, y string) int { return cmp.Or(cmp.Compare(len(x), len(y)), cmp.Compare(x, y)) }
	names := append(slices.Clone(a.OtherNames), *TrainLabel(a), *TrainLabel(b))
	slices.SortFunc(names, shorter)
	names = slices.Compact(names)
	if *TrainLabel(b) == names[0] {
		a = b
	}
	a.OtherNames = names[1:]
	return a
}
