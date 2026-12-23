package features

import (
	"context"
	"slices"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// Coaches is the port to the long-distance coach timetable, a share-alike
// database of its own.
type Coaches interface {
	// CoachDepartures returns the departures q asks for, of the given
	// families, the earliest planned first, with the families that predict.
	CoachDepartures(ctx context.Context, q transit.CoachQuery, families []string) (transit.CoachRead, error)
}

// CoachesAnswer are the departures around a position with their provenance.
type CoachesAnswer struct {
	Departures []transit.CoachDeparture
	// Read are the timetable's and the predictions' families the departures
	// rest on, whether or not one is stated: a new version of any may change
	// them.
	Read []string
	Meta Answer[struct{}]
}

// CoachDepartures answers the next long-distance coach and private train
// departures around a position. It is an answer of its own, joined to no
// departure board: the timetable is a share-alike database. Every family of
// the timetable a listed departure is read from is credited, and the
// predictions' when one is used; an answer that lists none credits none.
func (s *Service) CoachDepartures(ctx context.Context, key access.Record, q transit.CoachQuery) (CoachesAnswer, error) {
	q.Now = s.now()
	var read []string
	v, meta, err := listedOwn(ctx, s, key, "transit", func(permitted []string) ([]transit.CoachDeparture, []string, error) {
		v, err := s.repos.Coaches.CoachDepartures(ctx, q, permitted)
		var fams []string
		for _, d := range v.Departures {
			fams = append(append(fams, d.Family), d.Timetable...)
			if d.RealtimeFamily != "" {
				fams = append(fams, d.RealtimeFamily)
			}
		}
		slices.Sort(fams)
		fams = slices.Compact(fams)
		read = slices.Concat(fams, v.Predicting)
		slices.Sort(read)
		read = slices.Compact(read)
		return v.Departures, fams, err
	})
	return CoachesAnswer{Departures: v, Read: read, Meta: meta}, err
}
