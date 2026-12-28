package features

import (
	"context"
	"errors"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// ErrUnsure is a known page address whose object is missing while its source
// is stale or not loaded: whether the page has ended cannot be told.
var ErrUnsure = errors.New("features: the source of a known address is not up to date")

// gone tells whether what closed at closed (nil: it is open, or not known to
// the key) has been so for longer than Settings.GoneAfter at now.
func (s *Service) gone(closed *time.Time, now time.Time) bool {
	return closed != nil && now.Sub(*closed) > s.set.GoneAfter
}

// closedStation is why the station numbered no, whose page slug was asked,
// has no page at now: transit.ErrGone when one of families held it and it has
// been closed for long enough (gone), else transit.ErrNotFound. It is asked
// only once the station's record was not found.
func (s *Service) closedStation(ctx context.Context, no string, families []string, now time.Time) error {
	closed, err := s.repos.Transit.StationClosedAt(ctx, no, families)
	if err != nil {
		return err
	}
	if s.gone(closed, now) {
		return transit.ErrGone
	}
	return transit.ErrNotFound
}
