package features

import (
	"context"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// Affected is the port of the affected-stations board.
type Affected interface {
	// AffectedStations returns up to limit stations of the given families
	// ranked by what affects them at now, a station with nothing left out,
	// and the realtime families its departure counts read.
	AffectedStations(ctx context.Context, families []string, now time.Time, limit int, state string) (transit.AffectedBoard, error)
}

// AffectedStations answers which stations are most affected now for key (the
// site's station board; with state, a Land's two-digit key, that Land's own
// stations ranked among themselves, as its Land page lists them), from the transit families it may read and, when it
// has the scope accessibility, the lift families; without it the lifts are
// not counted and the answer is partial. It credits the lift families the
// key may read (whether a lift is out or none) and every family that
// contributed: the realtime departures whose cancelled and late counts it
// states (every realtime family the counts read, whether or not a listed
// station is affected, so their freshness is the board's stand), the
// alerts it counts and the stations it names, as the site's station board
// credits the departures, the alerts and the lifts.
func (s *Service) AffectedStations(ctx context.Context, key access.Record, limit int, state string) ([]transit.Affected, Answer[struct{}], error) {
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return nil, Answer[struct{}]{}, err
	}
	permitted, partial, err := gate.Answer(access.Answering(reg, "transit"))
	if err != nil {
		return nil, Answer[struct{}]{}, err
	}
	lifts, liftsPartial, err := gate.Answer(access.Answering(reg, "accessibility"))
	credited := lifts
	if err != nil || !key.Plan.Has("accessibility") {
		lifts, liftsPartial = nil, true
	}
	permitted, partial = append(permitted, lifts...), partial || liftsPartial
	board, err := s.repos.Affected.AffectedStations(ctx, permitted, s.now(), limit, state)
	if err != nil {
		return nil, Answer[struct{}]{}, err
	}
	v := board.Stations
	contributed := slices.Clone(board.Realtime)
	for _, a := range v {
		contributed = append(contributed, a.Families...)
	}
	slices.Sort(contributed)
	contributed = slices.Compact(contributed)
	if err := gate.Check(contributed); err != nil {
		return nil, Answer[struct{}]{}, err
	}
	fams, err := s.provenanceOf(ctx, append(slices.Clone(credited), contributed...), nil)
	if err != nil {
		return nil, Answer[struct{}]{}, err
	}
	// A board from a kept read (#365) is as of its read.
	at := board.ReadAt
	if at.IsZero() {
		at = s.now()
	}
	return v, Answer[struct{}]{Families: fams, Partial: partial, At: at}, nil
}
