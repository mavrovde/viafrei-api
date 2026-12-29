package catalogue

import (
	"cmp"
	"slices"
	"time"
)

// RoadTwin is a message of another source that tells a city roadwork too.
type RoadTwin struct{ Family, PublicationID string }

// WithRoadWorks is the readings of a road with the open city roadworks on it
// among them, in the readings' order (open first, then the latest start), and
// the families of the roadworks a listed message tells already at at: those
// are not listed again.
func WithRoadWorks(readings, works []RoadSituationRow, at time.Time) (out []RoadSituationRow, told []string) {
	out = slices.Clone(readings)
	for _, w := range works {
		if slices.ContainsFunc(readings, func(r RoadSituationRow) bool { return r.tells(w, at) }) {
			told = append(told, w.Family)
			continue
		}
		out = append(out, w)
	}
	slices.SortStableFunc(out, func(a, b RoadSituationRow) int {
		return cmp.Or(cmp.Compare(rank(a.ClosedAt != nil), rank(b.ClosedAt != nil)), latestFirst(a.Start, b.Start))
	})
	return out, told
}

// tells reports whether the reader of the message r misses nothing of the
// roadwork w: r is its twin, stands in the group w would, and says the road is
// closed when w does. An ended message, or one of a source not read in time,
// never stands for an open work.
func (r RoadSituationRow) tells(w RoadSituationRow, at time.Time) bool {
	return w.Twin != nil && *w.Twin == RoadTwin{r.Family, r.PublicationID} && r.Group(at) == w.Group(at) && (r.Closes || !w.Closes)
}

func rank(last bool) int {
	if last {
		return 1
	}
	return 0
}

// latestFirst orders two starts, the latest first and none last.
func latestFirst(a, b *time.Time) int {
	if a == nil || b == nil {
		return cmp.Compare(rank(a == nil), rank(b == nil))
	}
	return b.Compare(*a)
}
