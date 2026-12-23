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
	// families, the earliest planned first.
	CoachDepartures(ctx context.Context, q transit.CoachQuery, families []string) ([]transit.CoachDeparture, error)
}

// CoachesAnswer are the departures around a position with their provenance.
type CoachesAnswer struct {
	Departures []transit.CoachDeparture
	Meta       Answer[struct{}]
}

// CoachDepartures answers the next long-distance coach and private train
// departures around a position. It is an answer of its own, joined to no
// departure board: the timetable is a share-alike database. The families of
// the departures it lists are credited, the predictions' when one is used;
// an answer that lists none credits none.
func (s *Service) CoachDepartures(ctx context.Context, key access.Record, q transit.CoachQuery) (CoachesAnswer, error) {
	q.Now = s.now()
	v, meta, err := listedOwn(ctx, s, key, "transit", func(permitted []string) ([]transit.CoachDeparture, []string, error) {
		v, err := s.repos.Coaches.CoachDepartures(ctx, q, permitted)
		var fams []string
		for _, d := range v {
			fams = append(fams, d.Family)
			if d.RealtimeFamily != "" {
				fams = append(fams, d.RealtimeFamily)
			}
		}
		slices.Sort(fams)
		return v, slices.Compact(fams), err
	})
	return CoachesAnswer{Departures: v, Meta: meta}, err
}
