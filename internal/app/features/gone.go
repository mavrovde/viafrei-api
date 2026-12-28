package features

import (
	"context"
	"errors"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// ErrUnsure is a known page address whose object is missing while its source
// is stale or not loaded: whether the page has ended cannot be told.
var ErrUnsure = errors.New("features: the source of a known address is not up to date")

// inWait tells whether what closed at closed is still in the wait of
// Settings.GoneAfter at now, in which its page answers its last facts.
func (s *Service) inWait(closed, now time.Time) bool { return now.Sub(closed) <= s.set.GoneAfter }

// closing says how the word of the source that closed an object is judged
// (ended): retired, it delivers no more; onDemand, it is read only when a
// person asks.
type closing struct{ retired, onDemand bool }

// ended is what a page address answers whose object of family is closed since
// closed and is not shown: gone once the wait is over, and only on the word of
// a source that was read successfully after the closing and is not stale. Until
// then it cannot be told (ErrUnsure). Of a source with no schedule, and of one
// read only when a person asks (onDemand), the age of that read says nothing,
// so it is not asked; that there was one is. A source that delivers no more
// (retired) has no such read to wait for.
func (s *Service) ended(ctx context.Context, family string, by closing, closed, now time.Time, gone error) error {
	if s.inWait(closed, now) {
		return ErrUnsure
	}
	if by.retired {
		return gone
	}
	fams, err := s.repos.Register.Provenance(ctx, []string{family}, s.lang(ctx))
	if err != nil {
		return err
	}
	if len(fams) == 0 {
		return ErrUnsure
	}
	f := fams[0]
	if known := f.KnownCurrent(); known == nil || !known.After(closed) || (!by.onDemand && f.Assess(now).Stale) {
		return ErrUnsure
	}
	return gone
}

// closedStation is the last record of the station numbered no, whose page
// slug was asked and which has no open one, while it is in the wait; else why
// it has no page at now: transit.ErrNotFound when none of families held it.
func (s *Service) closedStation(ctx context.Context, no string, families []string, now time.Time) (transit.StationRecord, error) {
	rec, closed, err := s.repos.Transit.ClosedStation(ctx, no, families)
	switch {
	case err != nil:
		return rec, err
	case closed == nil:
		return rec, transit.ErrNotFound
	case s.inWait(*closed, now):
		return rec, nil
	}
	return rec, s.ended(ctx, rec.Family, closing{}, *closed, now, transit.ErrGone)
}

// closedPlace is the last row of the Gemeinde whose page slug was asked and
// which the gazetteer lists no more, while it is in the wait; else why it has
// no page at now. A slug with no row at all is one the gazetteer is not loaded
// for: a Gemeinde is closed, never deleted.
func (s *Service) closedPlace(ctx context.Context, slug string, now time.Time) (places.Place, error) {
	p, closed, known, err := s.repos.Places.FormerPlace(ctx, slug)
	switch {
	case err != nil:
		return p, err
	case !known:
		return p, places.ErrNotFound
	case p.ID == "" || closed == nil:
		return p, ErrUnsure
	case s.inWait(*closed, now):
		return p, nil
	}
	return p, s.ended(ctx, p.Family, closing{}, *closed, now, places.ErrGone)
}

// formerSite is what slug named or names, of the energy families the key may
// read; a key that may read none is told of none, as of a slug nobody had.
func (s *Service) formerSite(ctx context.Context, reg []access.Terms, gate access.Gate, slug string) (energy.Former, error) {
	permitted, _, err := gate.Answer(access.Answering(reg, "energy"))
	if err != nil {
		return energy.Former{}, nil //nolint:nilerr // not refused: not found
	}
	return s.repos.Charging.FormerChargingSite(ctx, slug, permitted, s.now())
}

// noSite is why the page slug that named past answers no site at now.
func (s *Service) noSite(ctx context.Context, past energy.Former, now time.Time) error {
	switch {
	case past.Family == "":
		return energy.ErrNotFound
	case past.AnswersUntil != nil && !now.Before(*past.AnswersUntil):
		return energy.ErrGone
	case past.ClosedAt == nil && past.ID == "":
		return ErrUnsure // its row is missing, and nothing says it was closed
	case past.ClosedAt == nil:
		return energy.ErrNotFound
	}
	return s.ended(ctx, past.Family, closing{retired: past.AnswersUntil != nil}, *past.ClosedAt, now, energy.ErrGone)
}

// sourceEnded tells whether the charging source family answers no more at now,
// by the source register: the pages of its sites are gone, also of those that
// were open to the last (owner decision 2026-12-28). It is never inferred from
// a source being withheld, which may be shown again.
func (s *Service) sourceEnded(ctx context.Context, family string, now time.Time) (bool, error) {
	if s.repos.ChargingPlaces == nil {
		return false, nil
	}
	reg, err := s.repos.ChargingPlaces.ChargingRegister(ctx, []string{family})
	if err != nil {
		return false, err
	}
	for _, f := range reg.Sites {
		if f.Key == family && f.AnswersUntil != nil && !now.Before(*f.AnswersUntil) {
			return true, nil
		}
	}
	return false, nil
}
