package catalogue

import (
	"cmp"
	"math"
	"slices"
	"time"
)

// RoadTwin is a message of another source that tells a city roadwork too.
type RoadTwin struct{ Family, PublicationID string }

const (
	// roadWorkSpotM is how far apart, in metres, two rows of one source that
	// say the same in every word and date may lie and be one roadwork: a
	// publisher that states each direction of the road apart draws both at one
	// spot.
	roadWorkSpotM = 150
	// metresPerDegree is the length of a degree of latitude.
	metresPerDegree = 111320
)

// WithRoadWorks is the readings of a road with the open city roadworks on it
// among them, in the readings' order (open first, then the latest start), and
// the families of the roadworks a listed message tells already: those are not
// listed again. Rows of a source that repeat each other word for word at one
// spot are listed once.
func WithRoadWorks(readings, works []RoadSituationRow) (out []RoadSituationRow, told []string) {
	var add []RoadSituationRow
	for _, w := range works {
		if w.Twin != nil && slices.ContainsFunc(readings, func(r RoadSituationRow) bool {
			return r.Family == w.Twin.Family && r.PublicationID == w.Twin.PublicationID
		}) {
			told = append(told, w.Family)
			continue
		}
		if !slices.ContainsFunc(add, w.repeats) {
			add = append(add, w)
		}
	}
	out = slices.Concat(readings, add)
	slices.SortStableFunc(out, func(a, b RoadSituationRow) int {
		return cmp.Or(cmp.Compare(rank(a.ClosedAt != nil), rank(b.ClosedAt != nil)), latestFirst(a.Start, b.Start))
	})
	return out, told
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

// repeats reports whether two roadworks of one source say the same at one spot.
func (r RoadSituationRow) repeats(o RoadSituationRow) bool {
	return r.Family == o.Family && r.WorkKind == o.WorkKind && r.Closes == o.Closes &&
		sameWords(r.PlaceText, o.PlaceText) && sameWords(r.DetailText, o.DetailText) &&
		sameInstant(r.Start, o.Start) && sameInstant(r.End, o.End) &&
		r.Lat != nil && r.Lon != nil && o.Lat != nil && o.Lon != nil &&
		math.Hypot(*r.Lat-*o.Lat, (*r.Lon-*o.Lon)*math.Cos(*r.Lat*math.Pi/180))*metresPerDegree <= roadWorkSpotM
}

func sameWords(a, b *string) bool { return a == b || (a != nil && b != nil && *a == *b) }

func sameInstant(a, b *time.Time) bool { return a == b || (a != nil && b != nil && a.Equal(*b)) }
