package transit

import (
	"cmp"
	"slices"
	"time"
)

// train is what the departures of one train have in common on DB's board.
type train struct {
	planned, expected                              time.Time
	category, platform, changed, destination, part string
	cancelled                                      bool
}

// trainOf is the train of a departure; false when the board states too little
// of it (its name, category, platform or destination) to tell.
func trainOf(d TrainDeparture) (train, bool) {
	if TrainLabel(d) == nil || d.Category == nil || d.Platform == nil || d.Destination == nil {
		return train{}, false
	}
	return train{planned: d.PlannedAt.UTC(), expected: d.ExpectedAt().UTC(), category: *d.Category, platform: *d.Platform,
		changed: deref(d.ChangedPlatform), destination: *d.Destination, part: deref(d.StationPart), cancelled: d.Cancelled}, true
}

// oneTrainOnce is the departures with a train the board lists under several
// numbers told once: DB Timetables lists each group of through coaches of a
// night train, and each of two coupled trains (ICE 843 and ICE 853), as a
// departure of its own. Departures of one category, planned
// and expected at the same time from the same stated platform to the same
// stated destination are one train, for one platform takes one train at a
// time; its shortest name leads and the others are its OtherNames. The order
// is kept, a train standing where its first departure stood.
func oneTrainOnce(ds []TrainDeparture) []TrainDeparture {
	out := make([]TrainDeparture, 0, len(ds))
	at := map[train]int{}
	for _, d := range ds {
		k, stated := trainOf(d)
		if i, seen := at[k]; seen {
			out[i] = joined(out[i], d)
			continue
		}
		if stated {
			at[k] = len(out)
		}
		out = append(out, d)
	}
	return out
}

// joined is the train of two of its departures, the one with the shorter name
// (then the first in order) leading. Two of one line (two S 1) differ by their
// numbers alone, so the second is told by its category and number (S 6947).
func joined(a, b TrainDeparture) TrainDeparture {
	shorter := func(x, y string) int { return cmp.Or(cmp.Compare(len(x), len(y)), cmp.Compare(x, y)) }
	others, second := slices.Clone(a.OtherNames), *TrainLabel(b)
	switch lead := *TrainLabel(a); {
	case shorter(second, lead) < 0:
		others, b.OtherNames, a = append(others, lead), nil, b
	case second == lead && b.Number != nil && deref(a.Number) != *b.Number:
		others = append(others, *b.Category+" "+*b.Number)
	case second != lead:
		others = append(others, second)
	}
	slices.SortFunc(others, shorter)
	a.OtherNames = slices.Compact(others)
	return a
}
